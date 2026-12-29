package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/IBM/sarama"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/alert"
	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/connector"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/normalizer"
	"gitlab.com/pml/network-digital-twin/internal/provider"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
)

// 本文件钉住 Kafka 数据源消息的位移处理：
//  1. 告警落库或拓扑写图失败时不提交位移，处理函数立即返回，等重新投递；重新投递成功后才提交；
//  2. 无法处理的消息（解析不了、动作不认识）重投多少次都一样：跳过并提交，不卡住分区；
//  3. 拓扑事件在图锁内写图；处理用的上下文不随消费会话结束，但带时限；
//  4. 日志不输出消息正文。
//
// Sarama 不把 ConsumeClaim 返回的错误交给 Consume，所以这里除了看返回值，还看处理器记下的失败。

// wantMessageTimeout 是约定的单条消息处理时限。
const wantMessageTimeout = 30 * time.Second

// kafkaAlertPayload 是一条能触发事件的单告警消息。
const kafkaAlertPayload = `[{"source":"controller","name":"LinkDown","entity_name":"PE","severity":"critical"}]`

// kafkaTopoDeletePayload 是一条删除设备的拓扑事件。
const kafkaTopoDeletePayload = `{"action":"delete","uris":["device:SN001"]}`

// logSecret 是只出现在消息正文里的标记，用来检查日志有没有输出正文。
const logSecret = "PAYLOAD-MUST-STAY-OUT-OF-LOGS"

// kafkaFixture 是一个 Kafka 数据源处理器的测试组装：告警落到可编排的仓储，拓扑事件写到给定的图。
type kafkaFixture struct {
	handler  *providerKafkaHandler
	provider provider.DataProvider
	alerts   *stubAlertRepo
	lock     *snapshot.GraphLock
}

// newKafkaSyncService 用测试本体建一个把事件写到 gdb 的同步服务。
func newKafkaSyncService(t *testing.T, gdb graph.GraphDB, lock *snapshot.GraphLock) *SyncService {
	t.Helper()
	reg := loadTestOntology(t)
	return NewSyncService(connector.NewConnectorRegistry(), normalizer.NewNormalizer(reg), assembler.NewGraphAssembler(reg), gdb, lock, nopEventBus{}, nopEventBus{})
}

func newKafkaFixture(t *testing.T, category provider.ProviderCategory, gdb graph.GraphDB) kafkaFixture {
	t.Helper()
	providers := repository.NewMemProviderRepository()
	p := provider.DataProvider{ID: "kafka-src", Name: "kafka source", ProviderType: provider.ProviderTypeKafka, Category: category}
	require.NoError(t, providers.Create(t.Context(), &p))
	alerts := newStubAlertRepo()
	lock := snapshot.NewGraphLock()
	m := NewProviderManager(providers, NewAlertService(nil, alerts), newKafkaSyncService(t, gdb, lock))
	return kafkaFixture{handler: &providerKafkaHandler{manager: m, provider: p}, provider: p, alerts: alerts, lock: lock}
}

// deliver 把消息投给处理器，返回记下提交位移的会话和 ConsumeClaim 的返回值。
func (f kafkaFixture) deliver(t *testing.T, ctx context.Context, msgs ...*sarama.ConsumerMessage) (*offsetSession, error) {
	t.Helper()
	session := &offsetSession{ctx: ctx}
	err := f.handler.ConsumeClaim(session, offsetClaim{msgs: msgs}) //nolint:contextcheck // ctx 装在会话里，处理器经 session.Context() 取到的是它
	return session, err
}

// offsetSession 是上下文可指定、记下被标记提交位移的 ConsumerGroupSession。
type offsetSession struct {
	sarama.ConsumerGroupSession
	ctx    context.Context
	marked []int64
}

func (s *offsetSession) Context() context.Context { return s.ctx }

func (s *offsetSession) MarkMessage(msg *sarama.ConsumerMessage, _ string) {
	s.marked = append(s.marked, msg.Offset)
}

// offsetClaim 投递给定的消息。
type offsetClaim struct {
	sarama.ConsumerGroupClaim
	msgs []*sarama.ConsumerMessage
}

func (c offsetClaim) Messages() <-chan *sarama.ConsumerMessage {
	ch := make(chan *sarama.ConsumerMessage, len(c.msgs))
	for _, msg := range c.msgs {
		ch <- msg
	}
	close(ch)
	return ch
}

func kafkaMessage(offset int64, payload string) *sarama.ConsumerMessage {
	return &sarama.ConsumerMessage{Topic: "twin", Partition: 0, Offset: offset, Key: []byte("key"), Value: []byte(payload)}
}

// TestProviderConsumeClaim_FailedIngestKeepsOffsetUntilRedelivered 验证告警落库失败的消息不提交位移，
// 存储恢复后重新投递能落库，这时才提交。此前落库失败照样提交位移，告警直接丢失。
func TestProviderConsumeClaim_FailedIngestKeepsOffsetUntilRedelivered(t *testing.T) {
	f := newKafkaFixture(t, provider.CategoryAlert, nil)
	msg := kafkaMessage(7, kafkaAlertPayload)
	f.alerts.failAlerts.Store(true)

	session, err := f.deliver(t, t.Context(), msg)
	require.ErrorIs(t, err, errStorage)
	require.Empty(t, session.marked, "a message whose alerts were not persisted must not be committed")

	f.alerts.failAlerts.Store(false) // 存储恢复，消息重新投递
	session, err = f.deliver(t, t.Context(), msg)
	require.NoError(t, err)
	require.Equal(t, []int64{7}, session.marked)
	require.Equal(t, int32(1), f.alerts.savedAlerts.Load())
	stored, err := f.alerts.ListAlertsPaged(t.Context(), alert.AlertQueryParams{Page: 1, PageSize: 10})
	require.NoError(t, err)
	require.Len(t, stored.Items, 1)
	require.Equal(t, f.provider.ID, stored.Items[0].ProviderID)
	require.Equal(t, f.provider.Name, stored.Items[0].ProviderName)
}

// TestProviderConsumeClaim_StopsAtFirstFailedMessage 验证遇到失败消息就结束本轮处理：
// 后面的消息不在失败消息之前被处理，等重新投递时按顺序重来。
func TestProviderConsumeClaim_StopsAtFirstFailedMessage(t *testing.T) {
	f := newKafkaFixture(t, provider.CategoryAlert, nil)
	f.alerts.failAlerts.Store(true)

	session, err := f.deliver(t, t.Context(), kafkaMessage(7, kafkaAlertPayload), kafkaMessage(8, kafkaAlertPayload))

	require.ErrorIs(t, err, errStorage)
	require.Empty(t, session.marked)
	require.Equal(t, int32(1), f.alerts.alertSaves.Load(), "messages after the failed one must wait for the redelivery")
}

// TestProviderConsumeClaim_FailedSyncKeepsOffset 验证三种拓扑事件写图失败时都不提交位移，恢复后重新投递才提交。
func TestProviderConsumeClaim_FailedSyncKeepsOffset(t *testing.T) {
	cases := []struct {
		name    string
		payload string
		gdb     *mockGraphDB
		recover func(g *mockGraphDB)
	}{
		{
			name:    "update",
			payload: kafkaTopoUpdatePayload,
			gdb:     &mockGraphDB{upsertErr: errStorage},
			recover: func(g *mockGraphDB) { g.upsertErr = nil },
		},
		{
			name:    "delete",
			payload: kafkaTopoDeletePayload,
			gdb:     &mockGraphDB{deleteByURIsErr: errStorage},
			recover: func(g *mockGraphDB) { g.deleteByURIsErr = nil },
		},
		{
			name:    "delete_relation",
			payload: `{"action":"delete_relation","relations":[{"type":"HAS_INTERFACE","from":"device:SN001","to":"iface:GE1"}]}`,
			gdb:     &mockGraphDB{deleteRelationsErr: errStorage},
			recover: func(g *mockGraphDB) { g.deleteRelationsErr = nil },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newKafkaFixture(t, provider.CategoryTopology, tc.gdb)
			msg := kafkaMessage(3, tc.payload)

			session, err := f.deliver(t, t.Context(), msg)
			require.ErrorIs(t, err, errStorage)
			require.Empty(t, session.marked, "a topology event that failed to reach the graph must not be committed")
			// 模拟图在失败的那次也会记下收到的写请求，这里记下水位，重投后只认新增的一次
			writesBefore := len(tc.gdb.upsertNodes) + len(tc.gdb.deleteByURIsCalls) + len(tc.gdb.deleteRelationsCalls)

			tc.recover(tc.gdb) // 存储恢复，消息重新投递
			session, err = f.deliver(t, t.Context(), msg)
			require.NoError(t, err)
			require.Equal(t, []int64{3}, session.marked)
			writesAfter := len(tc.gdb.upsertNodes) + len(tc.gdb.deleteByURIsCalls) + len(tc.gdb.deleteRelationsCalls)
			require.Equal(t, writesBefore+1, writesAfter, "the redelivered event must reach the graph")
		})
	}
}

// TestProviderConsumeClaim_UnprocessableMessagesAreSkipped 验证无法处理的消息跳过并提交：
// 这类消息重投多少次结果都一样，不提交只会让分区卡死。
func TestProviderConsumeClaim_UnprocessableMessagesAreSkipped(t *testing.T) {
	cases := []struct {
		name     string
		category provider.ProviderCategory
		payload  string
	}{
		{name: "alert_unparseable", category: provider.CategoryAlert, payload: "{"},
		{name: "alert_without_name", category: provider.CategoryAlert, payload: `{"action":"update"}`},
		{name: "topology_unparseable", category: provider.CategoryTopology, payload: "{"},
		{name: "topology_without_action", category: provider.CategoryTopology, payload: `{"entity_type":"Device","data":[{"serial_number":"SN001"}]}`},
		{name: "topology_unknown_action", category: provider.CategoryTopology, payload: `{"action":"teleport","uris":["device:SN001"]}`},
		{name: "unknown_category", category: provider.ProviderCategory("metrics"), payload: kafkaAlertPayload},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			logs := captureLogs(t)
			gdb := &mockGraphDB{}
			f := newKafkaFixture(t, tc.category, gdb)

			session, err := f.deliver(t, t.Context(), kafkaMessage(5, tc.payload))

			require.NoError(t, err)
			require.Equal(t, []int64{5}, session.marked, "an unprocessable message must be skipped and committed")
			require.Empty(t, gdb.upsertNodes)
			require.Empty(t, gdb.deleteByURIsCalls)
			require.Empty(t, gdb.deleteRelationsCalls)
			require.Zero(t, f.alerts.savedAlerts.Load())
			if tc.name == "topology_without_action" {
				// 没有动作的事件不能当拓扑事件处理，否则同步侧会多出虚假的失败记录
				require.NotContains(t, logs.String(), "kafka topology event received")
			}
		})
	}
}

// TestProviderConsumeClaim_SyncHoldsGraphLock 验证拓扑事件在 GraphLock 写锁内写图。
func TestProviderConsumeClaim_SyncHoldsGraphLock(t *testing.T) {
	gdb := &lockProbeGraph{}
	f := newKafkaFixture(t, provider.CategoryTopology, gdb)
	gdb.lock = f.lock

	session, err := f.deliver(t, t.Context(), kafkaMessage(1, kafkaTopoDeletePayload))

	require.NoError(t, err)
	require.Equal(t, []int64{1}, session.marked)
	require.Equal(t, []string{"DeleteByURIs"}, gdb.probed, "the event did not reach the expected graph write")
	require.Empty(t, gdb.unlocked, "the graph was written while the graph lock was not held")
	requireGraphLockFree(t, f.lock)
}

// TestProviderConsumeClaim_ProcessingOutlivesSessionContext 验证消息处理用的上下文不随消费会话结束：
// 会话在处理消息途中结束（例如消费组再均衡），落库与写图照常完成；上下文继承会话的取值，
// 并带 30 秒时限——数据库卡住时单条消息不会无限期占着处理。
func TestProviderConsumeClaim_ProcessingOutlivesSessionContext(t *testing.T) {
	cases := []struct {
		name     string
		category provider.ProviderCategory
		payload  string
		persist  string // 期望看到的那一次落库
	}{
		{name: "alert_persisted", category: provider.CategoryAlert, payload: kafkaAlertPayload, persist: "SaveAlertsBatch"},
		{name: "topology_synced", category: provider.CategoryTopology, payload: kafkaTopoDeletePayload, persist: "DeleteByURIs"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := ctxAwareGraph{GraphDB: &mockGraphDB{}, writeLog: newWriteLog(), deadlineLog: newDeadlineLog()}
			var gdb graph.GraphDB = &mockGraphDB{}
			if tc.category == provider.CategoryTopology {
				gdb = g
			}
			f := newKafkaFixture(t, tc.category, gdb)

			sessionCtx, cancel := context.WithCancel(traceCtx(t.Context(), "trace-session"))
			cancel() // 消费会话已经结束
			session, err := f.deliver(t, sessionCtx, kafkaMessage(1, tc.payload))

			require.NoError(t, err)
			require.Equal(t, []int64{1}, session.marked)
			var writes []ctxWrite
			var ttls []time.Duration
			if tc.category == provider.CategoryTopology {
				writes, ttls = drainWrites(g.writeLog), g.drainTtls()
			} else {
				writes, ttls = drainWrites(f.alerts.writeLog), f.alerts.drainTtls()
			}
			var persisted []ctxWrite
			for _, w := range writes {
				if w.method == tc.persist {
					persisted = append(persisted, w)
				}
			}
			require.Len(t, persisted, 1, "the message must still be processed after the session ended")
			requireLiveWrites(t, writes)
			requireInheritedWrites(t, writes, "trace-session")
			require.NotEmpty(t, writes, "no persistence write was observed")
			require.Len(t, ttls, len(writes), "every persistence write must be given a context with a deadline")
			for _, ttl := range ttls {
				require.Greater(t, ttl, 25*time.Second, "the processing context must carry the agreed timeout")
				require.LessOrEqual(t, ttl, wantMessageTimeout, "the processing context must carry the agreed timeout")
			}
		})
	}
}

// TestProviderConsumeClaim_ProcessingTimesOut 验证单条消息的处理有时限：数据库卡住时，
// 处理按超时失败返回、不提交位移，等重新投递，而不是无限期占着这一条消息。
func TestProviderConsumeClaim_ProcessingTimesOut(t *testing.T) {
	cases := []struct {
		name     string
		category provider.ProviderCategory
		payload  string
		gdb      graph.GraphDB
	}{
		{name: "alert_persist_hangs", category: provider.CategoryAlert, payload: kafkaAlertPayload},
		{name: "graph_write_hangs", category: provider.CategoryTopology, payload: kafkaTopoDeletePayload, gdb: &hangingGraph{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gdb graph.GraphDB
			if tc.gdb != nil {
				gdb = tc.gdb
			}
			f := newKafkaFixture(t, tc.category, gdb)
			f.alerts.blockAlerts.Store(true)
			f.handler.messageTimeout = 80 * time.Millisecond

			started := time.Now()
			session, err := f.deliver(t, t.Context(), kafkaMessage(9, tc.payload))

			require.ErrorIs(t, err, context.DeadlineExceeded)
			require.Empty(t, session.marked, "a message whose processing timed out must not be committed")
			require.ErrorIs(t, f.handler.takeFailure(), context.DeadlineExceeded, "the failure must be left for the consume loop")
			require.Less(t, time.Since(started), 5*time.Second, "a hanging write must not block the message for long")
			require.NoError(t, f.handler.takeFailure(), "a taken failure must not be reported twice")
		})
	}
}

// hangingGraph 的删除一直卡到上下文结束，模拟写图时数据库卡住。
type hangingGraph struct{ mockGraphDB }

func (g *hangingGraph) DeleteByURIs(ctx context.Context, _ string, _ []string) error {
	<-ctx.Done()
	return ctx.Err()
}

// TestProviderConsumeClaim_MissingServiceIsAFailure 验证消息要交给的服务没有接线时按失败处理：
// 消息无处可去，提交位移等于把它悄悄丢掉；不提交则留在主题里，等服务接好后重新投递。
func TestProviderConsumeClaim_MissingServiceIsAFailure(t *testing.T) {
	cases := []struct {
		name     string
		category provider.ProviderCategory
		payload  string
	}{
		{name: "alert", category: provider.CategoryAlert, payload: kafkaAlertPayload},
		{name: "topology", category: provider.CategoryTopology, payload: kafkaTopoDeletePayload},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			providers := repository.NewMemProviderRepository()
			p := provider.DataProvider{ID: "unwired", ProviderType: provider.ProviderTypeKafka, Category: tc.category}
			require.NoError(t, providers.Create(t.Context(), &p))
			m := NewProviderManager(providers, nil, nil)

			session := &offsetSession{ctx: t.Context()}
			err := (&providerKafkaHandler{manager: m, provider: p}).ConsumeClaim(
				session, offsetClaim{msgs: []*sarama.ConsumerMessage{kafkaMessage(4, tc.payload)}})

			require.ErrorIs(t, err, errKafkaServiceMissing)
			require.Empty(t, session.marked)
		})
	}
}

// TestProviderConsumeClaim_PayloadNotLogged 验证任何一条消息的正文都不进日志——成功、跳过还是失败都一样。
// 告警正文里有设备名和告警描述，拓扑正文里有台账字段，日志会被持久化、长期留存。
func TestProviderConsumeClaim_PayloadNotLogged(t *testing.T) {
	cases := []struct {
		name     string
		category provider.ProviderCategory
		payload  string
		gdb      *mockGraphDB
	}{
		{
			// 第一条告警的名称、级别和对象会进日志摘要，所以标记放在摘要不输出的字段和第二条告警里
			name:     "alert_ingested",
			category: provider.CategoryAlert,
			payload: `[{"source":"controller","name":"LinkDown","entity_name":"PE","severity":"critical","description":"` + logSecret + `"},` +
				`{"source":"controller","name":"` + logSecret + `","entity_name":"` + logSecret + `","severity":"major"}]`,
		},
		{name: "alert_unparseable", category: provider.CategoryAlert, payload: `{"name":"` + logSecret},
		{
			name:     "topology_synced",
			category: provider.CategoryTopology,
			payload:  `{"action":"update","entity_type":"Device","data":[{"serial_number":"` + logSecret + `","hostname":"router-01","vendor":"Huawei","model":"NE40E","status":"Up"}]}`,
			gdb:      &mockGraphDB{},
		},
		{name: "topology_unparseable", category: provider.CategoryTopology, payload: `{"action":"` + logSecret},
		{
			name:     "topology_sync_failed",
			category: provider.CategoryTopology,
			payload:  `{"action":"delete","uris":["device:` + logSecret + `"]}`,
			gdb:      &mockGraphDB{deleteByURIsErr: errors.New("database is unavailable")},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			logs := captureLogs(t)
			gdb := tc.gdb
			if gdb == nil {
				gdb = &mockGraphDB{}
			}
			f := newKafkaFixture(t, tc.category, gdb)

			_, _ = f.deliver(t, t.Context(), kafkaMessage(1, tc.payload)) // 成败都行：本用例只看日志

			require.NotEmpty(t, logs.String(), "nothing was logged, so the check below would be vacuous")
			require.NotContains(t, logs.String(), logSecret)
		})
	}
}
