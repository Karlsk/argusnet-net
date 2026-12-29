package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/IBM/sarama"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/alert"
	"gitlab.com/pml/network-digital-twin/internal/config"
	"gitlab.com/pml/network-digital-twin/internal/provider"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/sop"
)

// 本文件钉住“脱离请求生命周期的后台写入”的三条约束：
//  1. 写入不随发起请求的取消或超时而失败——改动前后都必须成立；
//  2. 写入上下文继承发起请求的取值（如链路追踪标识）；
//  3. 写入上下文自带超时，不会无限占着数据库连接。

type ctxTraceKey struct{}

// ctxWrite 是一次调用拿到的上下文快照。
type ctxWrite struct {
	method string
	trace  string // 继承到的链路标识，未继承时为空
	err    error  // 快照时上下文已有的取消或超时错误
	timed  bool   // 是否带超时
}

func snapshotCtx(ctx context.Context, method string) ctxWrite {
	trace, _ := ctx.Value(ctxTraceKey{}).(string)
	_, timed := ctx.Deadline()
	return ctxWrite{method: method, trace: trace, err: ctx.Err(), timed: timed}
}

// traceCtx 返回带链路标识 trace 的派生上下文。
func traceCtx(ctx context.Context, trace string) context.Context {
	return context.WithValue(ctx, ctxTraceKey{}, trace)
}

// writeLog 记录后台写入拿到的上下文快照，并模拟真实数据库仓储的行为：
// 上下文已取消或超时的写入直接失败。内存仓储不看上下文，没有这一层，
// “把已取消的上下文传给写入”的回归发现不了。
type writeLog struct {
	writes chan ctxWrite
}

func newWriteLog() writeLog {
	return writeLog{writes: make(chan ctxWrite, 64)}
}

func (l writeLog) admit(ctx context.Context, method string) error {
	select {
	case l.writes <- snapshotCtx(ctx, method):
	default:
	}
	return ctx.Err()
}

// drainWrites 取走目前为止记录到的写入快照。
func drainWrites(l writeLog) []ctxWrite {
	var writes []ctxWrite
	for {
		select {
		case w := <-l.writes:
			writes = append(writes, w)
		default:
			return writes
		}
	}
}

// requireLiveWrites 断言每次写入拿到的上下文都没有被取消或超时。
func requireLiveWrites(t *testing.T, writes []ctxWrite) {
	t.Helper()
	require.NotEmpty(t, writes, "no repository write was observed")
	for _, w := range writes {
		require.NoError(t, w.err, "%s was given a context that is already done", w.method)
	}
}

// requireInheritedWrites 断言每次写入的上下文都继承了 trace 并带超时。
func requireInheritedWrites(t *testing.T, writes []ctxWrite, trace string) {
	t.Helper()
	require.NotEmpty(t, writes, "no repository write was observed")
	for _, w := range writes {
		require.Equal(t, trace, w.trace, "%s did not inherit the values of the originating context", w.method)
		require.True(t, w.timed, "%s was given a context without a deadline", w.method)
	}
}

// ctxAwareRCARepo 是带上下文检查的内存 RCA 仓储。
type ctxAwareRCARepo struct {
	repository.RCARepository
	writeLog
}

func (r ctxAwareRCARepo) CreateReport(ctx context.Context, report *repository.RCAReportRecord) (*repository.RCAReportRecord, error) {
	if err := r.admit(ctx, "CreateReport"); err != nil {
		return nil, err
	}
	return r.RCARepository.CreateReport(ctx, report)
}

func (r ctxAwareRCARepo) UpdateReport(ctx context.Context, report *repository.RCAReportRecord) error {
	if err := r.admit(ctx, "UpdateReport"); err != nil {
		return err
	}
	return r.RCARepository.UpdateReport(ctx, report)
}

func (r ctxAwareRCARepo) SaveStep(ctx context.Context, step *repository.RCAStepRecord) error {
	if err := r.admit(ctx, "SaveStep"); err != nil {
		return err
	}
	return r.RCARepository.SaveStep(ctx, step)
}

// ctxAwareProviderRepo 是带上下文检查的内存数据源仓储。
type ctxAwareProviderRepo struct {
	repository.ProviderRepository
	writeLog
}

func (r ctxAwareProviderRepo) UpdateStatus(ctx context.Context, id, status string, lastSyncAt *time.Time, lastError string) error {
	if err := r.admit(ctx, "UpdateStatus"); err != nil {
		return err
	}
	return r.ProviderRepository.UpdateStatus(ctx, id, status, lastSyncAt, lastError)
}

// failingRCARepo 让步骤与报告写入一律失败，用来覆盖“写入失败只记日志、不打断排障”的分支。
type failingRCARepo struct {
	repository.RCARepository
}

func (failingRCARepo) UpdateReport(context.Context, *repository.RCAReportRecord) error {
	return errors.New("database is unavailable")
}

func (failingRCARepo) SaveStep(context.Context, *repository.RCAStepRecord) error {
	return errors.New("database is unavailable")
}

// gateSOP 是节奏可控的排障客户端，并把排障流、取消请求各自拿到的上下文交出来。
// gate 关闭后才开始发事件；hang 为 true 时不发事件，等到排障上下文结束并返回其错误；
// running 不为 nil 时先发出“任务已提交、第一个节点执行中”两个事件并关闭 running，
// 然后一直执行到排障上下文结束，用来覆盖“排障进行中被人工中止”。
type gateSOP struct {
	sop.Client
	gate    chan struct{}
	hang    bool
	running chan struct{}
	stream  chan context.Context // ExecuteAnalyzeStream 入口处的上下文
	cancels chan ctxWrite        // CancelTask 拿到的上下文快照
}

func (s *gateSOP) ExecuteAnalyzeStream(ctx context.Context, _ sop.SOPAnalyzeRequest, emit func(sop.SOPStreamEvent)) error {
	s.stream <- ctx
	if s.running != nil {
		emit(sop.SOPStreamEvent{Type: sop.EventTaskSubmitted, TaskID: "sop-task"})
		emit(sop.SOPStreamEvent{Type: sop.EventNodeComplete, Node: &sop.RCASOPNode{ID: "check", Status: sop.NodeStatusRunning}})
		close(s.running)
		<-ctx.Done()
		return ctx.Err()
	}
	if s.hang {
		<-ctx.Done()
		return ctx.Err()
	}
	<-s.gate
	emit(sop.SOPStreamEvent{Type: sop.EventTaskSubmitted, TaskID: "sop-task"})
	emit(sop.SOPStreamEvent{Type: sop.EventNodeComplete, Node: &sop.RCASOPNode{ID: "check", Status: sop.NodeStatusCompleted}})
	emit(sop.SOPStreamEvent{Type: sop.EventRCAFinished, Result: &sop.RCAResult{Description: "link down"}})
	return nil
}

func (s *gateSOP) CancelTask(ctx context.Context, _ string) error {
	s.cancels <- snapshotCtx(ctx, "CancelTask")
	return nil
}

// waitReportStatus 等指定事件最新一份报告进入 want 状态并返回它。
func waitReportStatus(t *testing.T, repo repository.RCARepository, incidentID, want string) *repository.RCAReportRecord {
	t.Helper()
	var report *repository.RCAReportRecord
	require.Eventually(t, func() bool {
		latest, _, err := repo.GetLatestReport(t.Context(), incidentID)
		if err != nil || latest == nil {
			return false
		}
		report = latest
		return report.Status == want
	}, 10*time.Second, 10*time.Millisecond, "latest report of %s must become %q", incidentID, want)
	return report
}

func criticalAlert() alert.RawAlert {
	return alert.RawAlert{
		Name: "LinkDown", Source: "controller", StartedAt: time.Now(),
		Severity: alert.SeverityCritical, EntityName: "pe1", Labels: map[string]string{"device": "pe1"},
	}
}

// TestIngestAlerts_IncidentHookInheritsRequestContext 钉住事件回调的上下文：
// 回调异步执行、不随接入请求结束而取消，但要继承接入请求的取值。
func TestIngestAlerts_IncidentHookInheritsRequestContext(t *testing.T) {
	hooks := make(chan context.Context, 1)
	s := NewAlertService(nil, repository.NewMemAlertRepository())
	s.SetIncidentHook(func(ctx context.Context, _ *alert.Incident) { hooks <- ctx })

	reqCtx, cancelReq := context.WithCancel(traceCtx(t.Context(), "trace-hook"))
	incidents, err := s.IngestAlerts(reqCtx, []alert.RawAlert{criticalAlert()})
	require.NoError(t, err)
	require.Len(t, incidents, 1)
	cancelReq() // 接入请求结束

	var hookCtx context.Context
	select {
	case hookCtx = <-hooks:
	case <-time.After(5 * time.Second):
		t.Fatal("incident hook was not invoked")
	}
	snap := snapshotCtx(hookCtx, "onIncidentHook")
	require.NoError(t, snap.err, "the hook context must not be canceled with the ingest request")
	require.Equal(t, "trace-hook", snap.trace, "the hook context must inherit the values of the ingest request")
}

// TestRCABackgroundTask_OutlivesRequestContext 钉住 RCA 后台任务不受发起请求生命周期的约束：
// 用户发起排查后断开，后台排障照常完成并落库；排障流与各次写入继承发起请求的取值。
func TestRCABackgroundTask_OutlivesRequestContext(t *testing.T) {
	alertRepo := repository.NewMemAlertRepository()
	rcaRepo := ctxAwareRCARepo{RCARepository: repository.NewMemRCARepository(), writeLog: newWriteLog()}
	inc := &alert.Incident{ID: "inc-outlive", PrimaryURI: "device:x"}
	require.NoError(t, alertRepo.SaveIncident(t.Context(), inc))
	sopClient := &gateSOP{gate: make(chan struct{}), stream: make(chan context.Context, 1)}
	s := NewRCAService(alertRepo, rcaRepo, sopClient)

	// 发起请求带链路标识，并在排障进行中就结束（客户端断开）
	reqCtx, cancelReq := context.WithCancel(traceCtx(t.Context(), "trace-rca"))
	streamDone := make(chan error, 1)
	go func() {
		streamDone <- s.AnalyzeIncidentStream(reqCtx, inc.ID, false, func(sop.SOPStreamEvent) {})
	}()
	streamCtx := <-sopClient.stream
	entry := snapshotCtx(streamCtx, "ExecuteAnalyzeStream")
	cancelReq()
	// 排障流此刻仍被 gate 挡着、尚在进行：发起请求的取消不能波及它
	require.NoError(t, streamCtx.Err(), "the analysis stream must not be canceled with the request that started it")
	close(sopClient.gate)
	require.NoError(t, <-streamDone)

	report := waitReportStatus(t, rcaRepo, inc.ID, "completed")
	_, steps, err := rcaRepo.GetReportByID(t.Context(), report.ID)
	require.NoError(t, err)
	require.Len(t, steps, 1)

	writes := drainWrites(rcaRepo.writeLog)
	require.Len(t, writes, 3, "create report, save step and update report")
	requireLiveWrites(t, writes)
	requireInheritedWrites(t, writes, "trace-rca")
	require.Equal(t, ctxWrite{method: "ExecuteAnalyzeStream", trace: "trace-rca", timed: true}, entry)
}

// TestRCABackgroundTask_PersistsFailureAfterTimeout 钉住排障超时后的收尾写入：
// 排障流因超时而结束时，报告状态仍要写库并收敛为 failed，不能停留在 running。
func TestRCABackgroundTask_PersistsFailureAfterTimeout(t *testing.T) {
	alertRepo := repository.NewMemAlertRepository()
	rcaRepo := ctxAwareRCARepo{RCARepository: repository.NewMemRCARepository(), writeLog: newWriteLog()}
	inc := &alert.Incident{ID: "inc-timeout", PrimaryURI: "device:x"}
	require.NoError(t, alertRepo.SaveIncident(t.Context(), inc))
	sopClient := &gateSOP{hang: true, stream: make(chan context.Context, 1)}
	s := NewRCAService(alertRepo, rcaRepo, sopClient)
	cm := NewConfigManager(repository.NewMemConfigRepository(), nil, nil, "", config.Config{})
	cm.current.RCATimeoutSeconds = 1
	s.SetConfigManager(cm)

	reqCtx, cancelReq := context.WithCancel(traceCtx(t.Context(), "trace-timeout"))
	defer cancelReq()
	go func() { _ = s.StartAutoAnalysis(reqCtx, inc) }()
	entry := snapshotCtx(<-sopClient.stream, "ExecuteAnalyzeStream")

	report := waitReportStatus(t, rcaRepo, inc.ID, "failed")
	require.Contains(t, report.Conclusion, context.DeadlineExceeded.Error())

	writes := drainWrites(rcaRepo.writeLog)
	require.Len(t, writes, 2, "create report and update report")
	requireLiveWrites(t, writes)
	requireInheritedWrites(t, writes, "trace-timeout")
	require.Equal(t, ctxWrite{method: "ExecuteAnalyzeStream", trace: "trace-timeout", timed: true}, entry)
}

// TestCancelIncidentAnalysis_PersistsAfterRequestGone 钉住人工中止的落库不依赖请求上下文：
// 客户端在请求发出后断开，中止结果仍要落库；通知 SOP 平台取消的请求仍要发出，并带超时。
func TestCancelIncidentAnalysis_PersistsAfterRequestGone(t *testing.T) {
	alertRepo := repository.NewMemAlertRepository()
	rcaRepo := ctxAwareRCARepo{RCARepository: repository.NewMemRCARepository(), writeLog: newWriteLog()}
	sopClient := &gateSOP{cancels: make(chan ctxWrite, 1)}
	s := NewRCAService(alertRepo, rcaRepo, sopClient)
	inc := &alert.Incident{ID: "inc-cancel", Title: "link"}
	require.NoError(t, alertRepo.SaveIncident(t.Context(), inc))
	report, err := rcaRepo.CreateReport(t.Context(), &repository.RCAReportRecord{IncidentID: inc.ID, Status: "running"})
	require.NoError(t, err)
	drainWrites(rcaRepo.writeLog) // 之后只统计中止流程自己的写入

	child, cancelChild := context.WithCancel(t.Context())
	defer cancelChild()
	task := &rcaActiveTask{
		reportID: report.ID,
		taskID:   "sop-task",
		cancel:   cancelChild,
		nodes:    []*sop.RCASOPNode{{ID: "step", Status: sop.NodeStatusRunning}},
	}
	s.tasks[inc.ID] = task

	reqCtx, cancelReq := context.WithCancel(traceCtx(t.Context(), "trace-cancel"))
	cancelReq() // 请求已经断开
	require.NoError(t, s.CancelIncidentAnalysis(reqCtx, inc.ID))
	require.ErrorIs(t, child.Err(), context.Canceled)

	saved, steps, err := rcaRepo.GetReportByID(t.Context(), report.ID)
	require.NoError(t, err)
	require.Equal(t, "failed", saved.Status)
	require.Equal(t, "ManualCancelled", saved.RootCauseType)
	require.Len(t, steps, 1)

	writes := drainWrites(rcaRepo.writeLog)
	require.Len(t, writes, 2, "save the aborted step and update the report")
	requireLiveWrites(t, writes)
	requireInheritedWrites(t, writes, "trace-cancel")

	var cancelWrite ctxWrite
	select {
	case cancelWrite = <-sopClient.cancels:
	case <-time.After(5 * time.Second):
		t.Fatal("the SOP platform was not asked to cancel the task")
	}
	require.Equal(t, ctxWrite{method: "CancelTask", trace: "trace-cancel", timed: true}, cancelWrite)
}

// TestProviderWorker_StatusWritesOutliveWorkerContext 钉住数据源 Worker 的状态写入：
// Worker 因配置错误退出时，即使它的上下文已经结束（例如服务正在停机），退出原因也要写进状态。
func TestProviderWorker_StatusWritesOutliveWorkerContext(t *testing.T) {
	cases := []struct {
		name   string
		config string
	}{
		{name: "invalid_json", config: "{"},
		{name: "empty_brokers", config: "{}"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := ctxAwareProviderRepo{ProviderRepository: repository.NewMemProviderRepository(), writeLog: newWriteLog()}
			p := provider.DataProvider{ID: "worker", ProviderType: provider.ProviderTypeKafka, Config: []byte(tc.config)}
			require.NoError(t, repo.Create(t.Context(), &p))

			workerCtx, cancel := context.WithCancel(traceCtx(t.Context(), "trace-worker"))
			cancel()
			NewProviderManager(repo, nil, nil).runKafkaWorker(workerCtx, p)

			saved, err := repo.GetByID(t.Context(), p.ID)
			require.NoError(t, err)
			require.Equal(t, "ERROR", saved.Status)
			require.NotEmpty(t, saved.LastError)
			writes := drainWrites(repo.writeLog)
			require.Len(t, writes, 1)
			requireLiveWrites(t, writes)
			requireInheritedWrites(t, writes, "trace-worker")
		})
	}
}

// ctxSession 是上下文可指定的 ConsumerGroupSession。
type ctxSession struct {
	sarama.ConsumerGroupSession
	ctx context.Context
}

func (s *ctxSession) Context() context.Context                    { return s.ctx }
func (s *ctxSession) MarkMessage(*sarama.ConsumerMessage, string) {}

// singleMessageClaim 只投递一条消息的 ConsumerGroupClaim。
type singleMessageClaim struct {
	sarama.ConsumerGroupClaim
	payload string
}

func (c singleMessageClaim) Messages() <-chan *sarama.ConsumerMessage {
	ch := make(chan *sarama.ConsumerMessage, 1)
	ch <- &sarama.ConsumerMessage{Value: []byte(c.payload)}
	close(ch)
	return ch
}

// TestProviderConsumeClaim_StatusWritesOutliveSessionContext 钉住消费回调里的状态写入：
// 消费会话在处理消息途中结束（例如消费组再均衡），之后的状态写入仍要成功。
// 本用例只覆盖数据源状态写入这一处。告警落库与位移提交见 provider_kafka_offsets_test.go：
// TestProviderConsumeClaim_ProcessingOutlivesSessionContext。
func TestProviderConsumeClaim_StatusWritesOutliveSessionContext(t *testing.T) {
	repo := ctxAwareProviderRepo{ProviderRepository: repository.NewMemProviderRepository(), writeLog: newWriteLog()}
	p := provider.DataProvider{ID: "claim", ProviderType: provider.ProviderTypeKafka, Category: provider.CategoryAlert}
	require.NoError(t, repo.Create(t.Context(), &p))
	m := NewProviderManager(repo, NewAlertService(nil, repository.NewMemAlertRepository()), nil)
	h := &providerKafkaHandler{manager: m, provider: p}

	sessionCtx, cancel := context.WithCancel(traceCtx(t.Context(), "trace-session"))
	cancel()
	msg := `[{"source":"controller","name":"LinkDown","entity_name":"PE","severity":"critical"}]`
	require.NoError(t, h.ConsumeClaim(&ctxSession{ctx: sessionCtx}, singleMessageClaim{payload: msg}))

	saved, err := repo.GetByID(t.Context(), p.ID)
	require.NoError(t, err)
	require.Equal(t, "HEALTHY", saved.Status)
	require.Empty(t, saved.LastError)
	writes := drainWrites(repo.writeLog)
	require.Len(t, writes, 1)
	requireLiveWrites(t, writes)
	requireInheritedWrites(t, writes, "trace-session")
}
