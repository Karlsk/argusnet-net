package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/IBM/sarama"

	"gitlab.com/pml/network-digital-twin/internal/alert"
	"gitlab.com/pml/network-digital-twin/internal/events"
	"gitlab.com/pml/network-digital-twin/internal/provider"
)

// Kafka 数据源的消费循环与消息处理。
//
// 位移规则：消息处理成功，或者确认重投多少次结果都一样（解析不了、动作不认识），才提交位移。
// 落库或写图失败、处理超时的消息不提交——处理器记下失败并立即结束本轮处理，Sarama 随即结束消费会话，
// 消息从上次提交的位移重新投递。Sarama 不把 ConsumeClaim 返回的错误交给 Consume，
// 所以消费循环在 Consume 返回后还要向处理器核对有没有记下的失败。

const (
	// kafkaMessageTimeout 是单条消息的处理时限：数据库卡住时，一条消息不会无限期占着处理。
	kafkaMessageTimeout = 30 * time.Second

	// defaultKafkaRetryDelay 是消费出错后、重新加入消费组之前的等待时长。
	defaultKafkaRetryDelay = 3 * time.Second
)

// errKafkaServiceMissing 表示数据源消息要交给的服务没有接线，消息无处可去。
var errKafkaServiceMissing = errors.New("provider service is not wired")

// kafkaConsumerGroup 是消费循环需要的 Sarama ConsumerGroup 能力。
type kafkaConsumerGroup interface {
	Consume(ctx context.Context, topics []string, handler sarama.ConsumerGroupHandler) error
}

// providerKafkaHandler Sarama ConsumerGroupHandler 实现。
// 消息处理失败时记下原因并结束本轮处理，不提交这条消息的位移；记下的失败由消费循环取走。
type providerKafkaHandler struct {
	provider      provider.DataProvider
	manager       *ProviderManager
	resetToLatest bool // Setup 时把位移重置到最新，只做一次

	messageTimeout time.Duration // 单条消息的处理时限；零值表示 kafkaMessageTimeout
	mu             sync.Mutex
	failure        error // 本轮处理记下的第一处失败，没有失败时为 nil
}

func (h *providerKafkaHandler) Setup(session sarama.ConsumerGroupSession) error {
	if h.resetToLatest {
		for topic, partitions := range session.Claims() {
			for _, partition := range partitions {
				session.ResetOffset(topic, partition, sarama.OffsetNewest, "")
			}
		}
		h.resetToLatest = false
		slog.Info("kafka consumer group initial offset reset to latest",
			"provider_id", h.provider.ID,
			"provider_name", h.provider.Name,
		)
	}
	return nil
}
func (h *providerKafkaHandler) Cleanup(_ sarama.ConsumerGroupSession) error { return nil }

// ConsumeClaim 逐条处理消息：处理成功才提交位移，遇到失败立即返回。
// 返回值只给直接调用方看：Sarama 不把它交给 Consume，失败同时由 recordFailure 记下，消费循环另行取走。
func (h *providerKafkaHandler) ConsumeClaim(
	session sarama.ConsumerGroupSession,
	claim sarama.ConsumerGroupClaim,
) error {
	for msg := range claim.Messages() {
		if err := h.processMessage(session, msg); err != nil {
			h.recordFailure(err)
			return err
		}
		session.MarkMessage(msg, "")
	}
	return nil
}

// recordFailure 记下本轮处理的第一处失败。
func (h *providerKafkaHandler) recordFailure(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.failure == nil {
		h.failure = err
	}
}

// takeFailure 取走并清空本轮处理记下的失败；没有失败时返回 nil。
func (h *providerKafkaHandler) takeFailure() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	err := h.failure
	h.failure = nil
	return err
}

// processMessage 处理一条消息。日志只记位置和字节数，不记正文。
func (h *providerKafkaHandler) processMessage(session sarama.ConsumerGroupSession, msg *sarama.ConsumerMessage) error {
	// 处理不随消费会话结束（例如消费组再均衡）而中断，但带时限。
	ctx, cancel := detachedTimeoutCtx(session.Context(), h.timeout())
	defer cancel()

	slog.Info("kafka message received by provider",
		"provider_id", h.provider.ID,
		"provider_name", h.provider.Name,
		"category", h.provider.Category,
		"topic", msg.Topic,
		"partition", msg.Partition,
		"offset", msg.Offset,
		"bytes", len(msg.Value),
	)

	switch h.provider.Category {
	case provider.CategoryAlert:
		return h.ingestAlerts(ctx, msg)
	case provider.CategoryTopology:
		return h.syncTopology(ctx, msg)
	}
	return nil
}

// timeout 返回单条消息的处理时限。
func (h *providerKafkaHandler) timeout() time.Duration {
	if h.messageTimeout > 0 {
		return h.messageTimeout
	}
	return kafkaMessageTimeout
}

// ingestAlerts 把一条告警消息交给告警治理。解析不了或没有告警的消息跳过：重投多少次结果都一样。
// 落库失败时返回错误，由调用方不提交位移、等重新投递。
func (h *providerKafkaHandler) ingestAlerts(ctx context.Context, msg *sarama.ConsumerMessage) error {
	alerts, err := alert.ParseKafkaAlertMessage(msg.Value)
	if err != nil {
		// 正文里有设备名和告警描述，日志只留错误原因
		slog.Warn("parse kafka alert message failed",
			"provider_id", h.provider.ID,
			"topic", msg.Topic,
			"partition", msg.Partition,
			"offset", msg.Offset,
			"error", err,
		)
		now := time.Now()
		h.manager.updateStatusDetached(ctx, h.provider.ID, "HEALTHY", &now, "parse error: "+err.Error())
		return nil
	}
	if len(alerts) == 0 {
		slog.Debug("empty alerts after parsing kafka message", "provider_id", h.provider.ID)
		return nil
	}

	for i := range alerts {
		alerts[i].ProviderID = h.provider.ID
		alerts[i].ProviderName = h.provider.Name
	}
	slog.Info("kafka alert message parsed successfully",
		"provider_id", h.provider.ID,
		"alerts_count", len(alerts),
		"name", alerts[0].Name,
		"severity", alerts[0].Severity,
		"entity", alerts[0].EntityName,
	)
	if h.manager.alertSvc == nil {
		return errKafkaServiceMissing
	}

	incidents, err := h.manager.alertSvc.IngestAlerts(ctx, alerts)
	if err != nil {
		return fmt.Errorf("ingest alerts from kafka: %w", err)
	}
	slog.Info("alerts ingested and processed into incidents",
		"provider_id", h.provider.ID,
		"incidents_created_or_updated", len(incidents),
	)

	now := time.Now()
	h.manager.updateStatusDetached(ctx, h.provider.ID, "HEALTHY", &now, "")
	return nil
}

// syncTopology 把一条拓扑事件交给增量同步。解析不了或动作不认识的消息跳过：重投多少次结果都一样。
// 写图失败时返回错误，由调用方不提交位移、等重新投递。
func (h *providerKafkaHandler) syncTopology(ctx context.Context, msg *sarama.ConsumerMessage) error {
	// 线格式与 Webhook、事件总线共用同一个结构。不直接解到 service.SyncEvent 上：
	// 它没有 JSON 标签，线上的 entity_type 落不到字段里，update 消息的资源会因类型为空被整批跳过。
	var wire events.SyncEvent
	if err := json.Unmarshal(msg.Value, &wire); err != nil {
		// 正文里有台账字段，日志只留错误原因
		slog.Warn("parse kafka topology event failed",
			"provider_id", h.provider.ID,
			"topic", msg.Topic,
			"partition", msg.Partition,
			"offset", msg.Offset,
			"error", err,
		)
		return nil
	}
	if wire.Action == "" {
		slog.Warn("kafka topology event has no action, skipped",
			"provider_id", h.provider.ID,
			"topic", msg.Topic,
			"partition", msg.Partition,
			"offset", msg.Offset,
		)
		return nil
	}
	if h.manager.syncSvc == nil {
		return errKafkaServiceMissing
	}
	event := h.manager.syncSvc.toServiceEvent(wire)

	slog.Info("kafka topology event received",
		"provider_id", h.provider.ID,
		"action", event.Action,
		"entity_type", event.EntityType,
	)
	result, err := h.manager.syncSvc.IncrementalSync(ctx, event)
	if err != nil {
		if errors.Is(err, ErrUnknownSyncAction) {
			slog.Warn("kafka topology event has an unsupported action, skipped",
				"provider_id", h.provider.ID,
				"action", event.Action,
			)
			return nil
		}
		return fmt.Errorf("sync topology event: %w", err)
	}

	// 数据质量告警不阻止位移提交，避免反复重放同一条无效消息。
	var message string
	if result.NodesSkipped > 0 {
		message = fmt.Sprintf("%d of %d resources skipped by normalizer", result.NodesSkipped, len(event.Data))
		slog.Warn("kafka topology resources skipped", "provider_id", h.provider.ID, "offset", msg.Offset, "detail", message)
	}
	now := time.Now()
	h.manager.updateStatusDetached(ctx, h.provider.ID, "HEALTHY", &now, message)
	return nil
}

// consumeLoop 是 Kafka 数据源的主循环：加入消费组、处理消息，会话结束后重新加入。
// 消费组再均衡时 Sarama 也让 Consume 正常返回，并且不交出处理器的错误，
// 所以每轮结束后都要向处理器核对：处理失败与 Consume 自己报错同样对待——
// 数据源状态记为 ERROR，等待一段再重新加入消费组。重新投递成功后，状态由消息处理写回 HEALTHY。
// ctx 结束时退出，不再写状态。
func (m *ProviderManager) consumeLoop(ctx context.Context, p provider.DataProvider, cg kafkaConsumerGroup, topic string, h *providerKafkaHandler) {
	for {
		err := cg.Consume(ctx, []string{topic}, h)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			err = h.takeFailure()
		}
		if err != nil {
			slog.Error("kafka provider consume error", "provider_id", p.ID, "error", err)
			m.updateStatusDetached(ctx, p.ID, "ERROR", nil, err.Error())
			sleepCtx(ctx, m.retryDelay)
		}
	}
}

// sleepCtx 等待 d 时长或 ctx 结束，先到为准。
func sleepCtx(ctx context.Context, d time.Duration) {
	if d <= 0 {
		return
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

// splitBrokers 把逗号分隔的 broker 地址拆成列表，去掉空白项。
func splitBrokers(s string) []string {
	parts := strings.Split(s, ",")
	var result []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			result = append(result, p)
		}
	}
	return result
}
