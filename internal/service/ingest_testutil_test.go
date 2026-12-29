package service

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gitlab.com/pml/network-digital-twin/internal/alert"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

// 本文件是“告警落库与 Kafka 接入”用例共用的测试替身。

// errStorage 是仓储故障的哨兵错误，供 errors.Is 判定“返回的就是这次落库失败”。
var errStorage = errors.New("storage is unavailable")

// deadlineLog 记下每次调用时上下文离超时还有多久；上下文没有时限时什么都不记。
type deadlineLog struct {
	ttls chan time.Duration
}

func newDeadlineLog() deadlineLog { return deadlineLog{ttls: make(chan time.Duration, 64)} }

func (l deadlineLog) record(ctx context.Context) {
	deadline, timed := ctx.Deadline()
	if !timed {
		return
	}
	select {
	case l.ttls <- time.Until(deadline):
	default:
	}
}

// drainTtls 取走目前记下的剩余时限。
func (l deadlineLog) drainTtls() []time.Duration {
	var ttls []time.Duration
	for {
		select {
		case ttl := <-l.ttls:
			ttls = append(ttls, ttl)
		default:
			return ttls
		}
	}
}

// stubAlertRepo 是可编排的告警仓储：按需让批量落库失败或卡住，并记下每次落库拿到的上下文。
// 内存仓储不看上下文，而真实数据库会拒绝已取消或超时的写入，这里补上这一层。
type stubAlertRepo struct {
	repository.AlertRepository
	writeLog
	deadlineLog
	failAlerts     atomic.Bool  // 告警落库一律失败
	failIncidents  atomic.Bool  // 事件落库一律失败
	blockAlerts    atomic.Bool  // 告警落库卡到上下文结束，模拟数据库卡住
	alertSaves     atomic.Int32 // 告警落库的尝试次数，成败都计
	savedAlerts    atomic.Int32 // 落库成功的告警条数
	savedIncidents atomic.Int32 // 落库成功的事件条数
}

func newStubAlertRepo() *stubAlertRepo {
	return &stubAlertRepo{
		AlertRepository: repository.NewMemAlertRepository(),
		writeLog:        newWriteLog(),
		deadlineLog:     newDeadlineLog(),
	}
}

func (r *stubAlertRepo) SaveAlertsBatch(ctx context.Context, list []*alert.NormalizedAlert) error {
	r.alertSaves.Add(1)
	if r.failAlerts.Load() {
		return errStorage
	}
	if r.blockAlerts.Load() {
		<-ctx.Done()
		return ctx.Err()
	}
	if err := r.admit(ctx, "SaveAlertsBatch"); err != nil {
		return err
	}
	r.record(ctx)
	if err := r.AlertRepository.SaveAlertsBatch(ctx, list); err != nil {
		return err
	}
	r.savedAlerts.Add(int32(len(list)))
	return nil
}

func (r *stubAlertRepo) SaveIncidentsBatch(ctx context.Context, list []*alert.Incident) error {
	if r.failIncidents.Load() {
		return errStorage
	}
	if err := r.admit(ctx, "SaveIncidentsBatch"); err != nil {
		return err
	}
	r.record(ctx)
	if err := r.AlertRepository.SaveIncidentsBatch(ctx, list); err != nil {
		return err
	}
	r.savedIncidents.Add(int32(len(list)))
	return nil
}

// ctxAwareGraph 是带上下文检查的图：与真实驱动一样，拒绝已取消或超时上下文上的删除。
type ctxAwareGraph struct {
	graph.GraphDB
	writeLog
	deadlineLog
}

func (g ctxAwareGraph) DeleteByURIs(ctx context.Context, db string, uris []string) error {
	if err := g.admit(ctx, "DeleteByURIs"); err != nil {
		return err
	}
	g.record(ctx)
	return g.GraphDB.DeleteByURIs(ctx, db, uris)
}

// hookCounter 统计事件回调被调用的次数。
type hookCounter struct{ calls atomic.Int32 }

func (h *hookCounter) install(s *AlertService) {
	s.SetIncidentHook(func(context.Context, *alert.Incident) { h.calls.Add(1) })
}

// syncBuffer 是可并发写的日志缓冲区。
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// captureLogs 把默认日志切换到缓冲区，测试结束后恢复。
func captureLogs(t *testing.T) *syncBuffer {
	t.Helper()
	buf := &syncBuffer{}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return buf
}
