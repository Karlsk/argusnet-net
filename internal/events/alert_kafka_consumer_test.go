package events

import (
	"context"
	"testing"

	"github.com/IBM/sarama"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/alert"
)

type mockAlertIngester struct {
	ingested []alert.RawAlert
}

func (m *mockAlertIngester) IngestAlerts(_ context.Context, alerts []alert.RawAlert) ([]*alert.Incident, error) {
	m.ingested = append(m.ingested, alerts...)
	return nil, nil
}

func TestAlertConsumerHandler_ConsumeClaim(t *testing.T) {
	ctx := context.Background()
	session := &mockConsumerGroupSession{ctx: ctx}
	claim := &mockConsumerGroupClaim{
		messages: make(chan *sarama.ConsumerMessage, 2),
	}

	ingester := &mockAlertIngester{}
	handler := &alertConsumerHandler{ingester: ingester}

	// 构造一条真实格式的 Kafka 告警消息
	realJSON := `{
		"category": "TCP连接MD5认证失败",
		"msg": "TCP连接MD5认证失败[LocalAddress=192.168.169.1,LocalPort=179,RemoteAddress=192.168.169.2,RemotePort=52339,TcpProtocol=BGP]",
		"level": "WARNING",
		"source": "NJ-SCT-R01",
		"component": "192.168.169.1",
		"serialNo": "DEV530415",
		"originTime": "2026-08-20T08:40:15.614Z"
	}`

	claim.messages <- &sarama.ConsumerMessage{
		Offset: 101,
		Value:  []byte(realJSON),
	}
	close(claim.messages)

	err := handler.ConsumeClaim(session, claim)
	require.NoError(t, err)

	// 验证已成功投递给 Ingester
	require.Len(t, ingester.ingested, 1)
	a := ingester.ingested[0]
	assert.Equal(t, "TCP连接MD5认证失败", a.Name)
	assert.Equal(t, "NJ-SCT-R01", a.EntityName)
	assert.Equal(t, alert.SeverityWarning, a.Severity)
	assert.Equal(t, "BGP", a.Labels["tcpprotocol"])

	// 验证 MarkMessage
	assert.Contains(t, session.markedMsgIDs, int64(101))
}
