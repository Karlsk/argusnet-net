package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/IBM/sarama"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/provider"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
)

// 本文件钉住 Kafka 数据源消费循环在出错后的行为：
//  1. 消息处理失败（哪怕 Consume 正常返回）和数据源连接出错同样对待：状态记为 ERROR，退避一段再重新加入消费组；
//  2. 处理成功的一轮之后不退避；
//  3. 退避等待可以被取消，停机时不拖住 Worker；
//  4. 重新投递成功后状态写回 HEALTHY。
//
// Sarama 在消费组再均衡时也让 Consume 正常返回，并且不把 ConsumeClaim 返回的错误交出来，
// 所以下面的脚本化消费组照此行事：只按脚本返回，不转交处理器的错误。

// consumeRound 是消费循环一轮的脚本：投给处理器的消息，以及 Consume 自己返回的错误。
type consumeRound struct {
	msgs []*sarama.ConsumerMessage
	err  error
}

// scriptedConsumerGroup 模拟 Sarama 的消费循环：每轮按脚本把消息投给处理器，
// 处理器返回的错误不转交给 Consume。脚本用完后像空闲的消费组一样等到 ctx 结束。
// round 记到消费组上：消费循环每轮单独调一次 Consume，计数不能每次从 1 重来。
type scriptedConsumerGroup struct {
	rounds  chan consumeRound
	onRound func(round int) // 每轮开始时回调，round 从 1 起
	round   int             // 已开始的轮数；只被消费循环串行访问
}

func (g *scriptedConsumerGroup) Consume(ctx context.Context, _ []string, handler sarama.ConsumerGroupHandler) error {
	select {
	case r := <-g.rounds:
		g.round++
		if g.onRound != nil {
			g.onRound(g.round)
		}
		// 显式忽略返回值：Sarama 只把处理器的错误写进自己的日志，Consume 的返回值与它无关
		_ = handler.ConsumeClaim(&offsetSession{ctx: ctx}, offsetClaim{msgs: r.msgs})
		return r.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// statusWrite 是一次数据源状态写入。
type statusWrite struct {
	status  string
	message string
	at      time.Time
}

// statusHistoryRepo 记下每次数据源状态写入的状态、原因和时刻。
type statusHistoryRepo struct {
	repository.ProviderRepository
	mu      sync.Mutex
	history []statusWrite
}

func (r *statusHistoryRepo) UpdateStatus(ctx context.Context, id, status string, lastSyncAt *time.Time, lastError string) error {
	r.mu.Lock()
	r.history = append(r.history, statusWrite{status: status, message: lastError, at: time.Now()})
	r.mu.Unlock()
	return r.ProviderRepository.UpdateStatus(ctx, id, status, lastSyncAt, lastError)
}

// snapshot 返回目前为止记下的状态写入。
func (r *statusHistoryRepo) snapshot() []statusWrite {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]statusWrite(nil), r.history...)
}

// loopFixture 是一个 Kafka 数据源的消费循环测试组装：告警落到可编排的仓储，拓扑事件写到给定的图。
type loopFixture struct {
	handler  *providerKafkaHandler
	alerts   *stubAlertRepo
	statuses *statusHistoryRepo
	cg       *scriptedConsumerGroup
	cancel   context.CancelFunc
	done     chan struct{}
}

func newLoopFixture(t *testing.T, category provider.ProviderCategory, gdb graph.GraphDB) *loopFixture {
	t.Helper()
	providers := repository.NewMemProviderRepository()
	p := provider.DataProvider{ID: "loop-src", Name: "loop source", ProviderType: provider.ProviderTypeKafka, Category: category}
	require.NoError(t, providers.Create(t.Context(), &p))
	alerts := newStubAlertRepo()
	statuses := &statusHistoryRepo{ProviderRepository: providers}
	m := NewProviderManager(statuses, NewAlertService(nil, alerts), newKafkaSyncService(t, gdb, snapshot.NewGraphLock()))
	return &loopFixture{
		handler:  &providerKafkaHandler{manager: m, provider: p},
		alerts:   alerts,
		statuses: statuses,
		cg:       &scriptedConsumerGroup{rounds: make(chan consumeRound, 8)},
	}
}

// run 让消费循环在后台跑起来：消费组按 rounds 逐轮执行，onRound 在每轮开始时回调，
// retryDelay 是出错后的退避时长。测试结束时停掉循环。
func (f *loopFixture) run(t *testing.T, retryDelay time.Duration, onRound func(round int), rounds ...consumeRound) {
	t.Helper()
	f.handler.manager.retryDelay = retryDelay
	f.cg.onRound = onRound
	for _, r := range rounds {
		f.cg.rounds <- r
	}

	ctx, cancel := context.WithCancel(t.Context())
	f.cancel = cancel
	f.done = make(chan struct{})
	go func() {
		defer close(f.done)
		f.handler.manager.consumeLoop(ctx, f.handler.provider, f.cg, "twin", f.handler)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-f.done:
		case <-time.After(lockWait):
			t.Error("the consume loop did not stop after its context ended")
		}
	})
}

// waitStatuses 等到至少 n 次状态写入，返回记下的写入。
func (f *loopFixture) waitStatuses(t *testing.T, n int) []statusWrite {
	t.Helper()
	require.Eventually(t, func() bool { return len(f.statuses.snapshot()) >= n },
		lockWait, 5*time.Millisecond, "the consume loop must write %d provider statuses", n)
	return f.statuses.snapshot()
}

// statusNames 返回状态写入里的状态序列。
func statusNames(writes []statusWrite) []string {
	names := make([]string, 0, len(writes))
	for _, w := range writes {
		names = append(names, w.status)
	}
	return names
}

// stopNow 停掉消费循环，并断言它在 limit 内退出。
func (f *loopFixture) stopNow(t *testing.T, limit time.Duration) {
	t.Helper()
	f.cancel()
	select {
	case <-f.done:
	case <-time.After(limit):
		t.Fatal("the consume loop did not stop in time after its context ended")
	}
}

// TestProviderConsumeLoop_HandlerFailureMarksErrorAndBacksOff 验证消息处理失败时，即使 Consume 正常返回，
// 消费循环也把数据源记为 ERROR、退避后再重新加入消费组；重新投递成功后状态写回 HEALTHY。
// 此前处理器的错误没人看：状态停在 HEALTHY，重新加入消费组也没有间隔。
func TestProviderConsumeLoop_HandlerFailureMarksErrorAndBacksOff(t *testing.T) {
	const retryDelay = 300 * time.Millisecond
	msg := kafkaMessage(7, kafkaAlertPayload)
	f := newLoopFixture(t, provider.CategoryAlert, nil)
	f.alerts.failAlerts.Store(true)

	f.run(t, retryDelay,
		func(round int) {
			if round == 2 {
				f.alerts.failAlerts.Store(false) // 退避期间存储恢复，消息重新投递
			}
		},
		consumeRound{msgs: []*sarama.ConsumerMessage{msg}},
		consumeRound{msgs: []*sarama.ConsumerMessage{msg}},
	)

	writes := f.waitStatuses(t, 2)

	require.Equal(t, []string{"ERROR", "HEALTHY"}, statusNames(writes))
	require.Contains(t, writes[0].message, errStorage.Error(), "the ERROR status must carry the cause")
	require.GreaterOrEqual(t, writes[1].at.Sub(writes[0].at), retryDelay*3/4, "the loop must back off before rejoining the group")
	require.Equal(t, int32(1), f.alerts.savedAlerts.Load(), "the redelivered message must be persisted exactly once")
}

// TestProviderConsumeLoop_ConsumeErrorMarksErrorAndBacksOff 验证 Consume 自己报错时的退避时长跟随配置，
// 而不是写死的 3 秒；重新加入后处理成功，状态写回 HEALTHY。
func TestProviderConsumeLoop_ConsumeErrorMarksErrorAndBacksOff(t *testing.T) {
	const retryDelay = 50 * time.Millisecond
	f := newLoopFixture(t, provider.CategoryAlert, nil)

	f.run(t, retryDelay, nil,
		consumeRound{err: errors.New("broker unavailable")},
		consumeRound{msgs: []*sarama.ConsumerMessage{kafkaMessage(1, kafkaAlertPayload)}},
	)

	writes := f.waitStatuses(t, 2)

	require.Equal(t, []string{"ERROR", "HEALTHY"}, statusNames(writes))
	require.Contains(t, writes[0].message, "broker unavailable")
	gap := writes[1].at.Sub(writes[0].at)
	require.GreaterOrEqual(t, gap, retryDelay*3/4, "the loop must back off before rejoining the group")
	require.Less(t, gap, retryDelay+time.Second, "the backoff must follow the configured delay")
}

// TestProviderConsumeLoop_SuccessIsNotFollowedByBackoff 验证处理成功的一轮之后立刻开始下一轮，不退避。
func TestProviderConsumeLoop_SuccessIsNotFollowedByBackoff(t *testing.T) {
	started := make(chan int, 8)
	f := newLoopFixture(t, provider.CategoryAlert, nil)

	f.run(t, time.Hour,
		func(round int) { started <- round },
		consumeRound{msgs: []*sarama.ConsumerMessage{kafkaMessage(1, kafkaAlertPayload)}},
		consumeRound{},
	)

	select {
	case <-started: // 第一轮的通知
	case <-time.After(lockWait):
		t.Fatal("the first round did not start")
	}
	f.waitStatuses(t, 1)
	select {
	case round := <-started:
		require.Equal(t, 2, round)
	case <-time.After(lockWait):
		t.Fatal("the next round did not start after a successful one")
	}
}

// TestProviderConsumeLoop_BackoffWaitIsCancelable 验证退避等待期间 Worker 的上下文结束，消费循环随即退出。
func TestProviderConsumeLoop_BackoffWaitIsCancelable(t *testing.T) {
	f := newLoopFixture(t, provider.CategoryAlert, nil)

	f.run(t, time.Hour, nil, consumeRound{err: errors.New("broker unavailable")})

	f.waitStatuses(t, 1)
	f.stopNow(t, 2*time.Second)
	require.Equal(t, []string{"ERROR"}, statusNames(f.statuses.snapshot()))
}

// TestProviderConsumeLoop_StopsQuietlyWhenCanceled 验证上下文结束时 Consume 报出的取消不算消费出错：
// 循环直接退出，不写 ERROR 状态。此前只有 Consume 返回错误时才检查上下文，上下文结束当轮若无报错还会再转一圈。
func TestProviderConsumeLoop_StopsQuietlyWhenCanceled(t *testing.T) {
	f := newLoopFixture(t, provider.CategoryAlert, nil)

	f.run(t, 0, nil) // 没有脚本：消费组像空闲时一样等到上下文结束，再返回取消错误

	f.stopNow(t, 2*time.Second)
	require.Empty(t, f.statuses.snapshot(), "a canceled worker is a shutdown, not a provider failure")
}
