// Package events 提供基于 Kafka Consumer Group 的 Alert 消费者实现。
package events

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/IBM/sarama"

	"gitlab.com/pml/network-digital-twin/internal/alert"
)

// AlertIngester 告警接入接口（由 service.AlertService 实现，避免循环导入）。
type AlertIngester interface {
	IngestAlerts(ctx context.Context, alerts []alert.RawAlert) ([]*alert.Incident, error)
}

// AlertKafkaConsumer 从外部 Kafka Topic 消费监控告警消息并注入告警治理流水线。
type AlertKafkaConsumer struct {
	client  consumerGroup
	topic   string
	groupID string
}

// NewAlertKafkaConsumer 创建 AlertKafkaConsumer 实例。
func NewAlertKafkaConsumer(brokers []string, topic, groupID string, config *sarama.Config) (*AlertKafkaConsumer, error) {
	client, err := sarama.NewConsumerGroup(brokers, groupID, config)
	if err != nil {
		return nil, fmt.Errorf("create alert kafka consumer group: %w", err)
	}
	return &AlertKafkaConsumer{
		client:  client,
		topic:   topic,
		groupID: groupID,
	}, nil
}

// Start 启动消费循环，阻塞直到 ctx 取消。
func (c *AlertKafkaConsumer) Start(ctx context.Context, ingester AlertIngester) error {
	slog.Info("alert kafka consumer started",
		"topic", c.topic,
		"group_id", c.groupID,
	)

	// 后台处理 consumer group errors
	go func() {
		for err := range c.client.Errors() {
			slog.Error("alert kafka consumer group error", "error", err)
		}
	}()

	h := &alertConsumerHandler{ingester: ingester}

	for {
		if err := c.client.Consume(ctx, []string{c.topic}, h); err != nil {
			return fmt.Errorf("alert kafka consume: %w", err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

// Close 关闭 Kafka 消费者组。
func (c *AlertKafkaConsumer) Close() error {
	return c.client.Close()
}

// alertConsumerHandler 处理单个 partition 的告警消息。
type alertConsumerHandler struct {
	ingester AlertIngester
}

func (h *alertConsumerHandler) Setup(_ sarama.ConsumerGroupSession) error   { return nil }
func (h *alertConsumerHandler) Cleanup(_ sarama.ConsumerGroupSession) error { return nil }

func (h *alertConsumerHandler) ConsumeClaim(
	session sarama.ConsumerGroupSession,
	claim sarama.ConsumerGroupClaim,
) error {
	for msg := range claim.Messages() {
		alerts, err := alert.ParseKafkaAlertMessage(msg.Value)
		if err != nil {
			slog.Error("failed to parse kafka alert message",
				"error", err,
				"offset", msg.Offset,
				"partition", msg.Partition,
				"payload", string(msg.Value),
			)
			session.MarkMessage(msg, "")
			continue
		}

		if len(alerts) == 0 {
			session.MarkMessage(msg, "")
			continue
		}

		slog.Info("kafka alert message parsed",
			"count", len(alerts),
			"first_alert_name", alerts[0].Name,
			"first_alert_entity", alerts[0].EntityName,
			"offset", msg.Offset,
		)

		if h.ingester != nil {
			if _, err := h.ingester.IngestAlerts(session.Context(), alerts); err != nil {
				slog.Error("ingest kafka alerts to service failed",
					"error", err,
					"offset", msg.Offset,
				)
			}
		}

		session.MarkMessage(msg, "")
	}
	return nil
}
