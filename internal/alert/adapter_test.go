package alert_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/alert"
)

func TestParseKafkaAlertMessage_RealWorldSample(t *testing.T) {
	// 用户提供的真实 Kafka 告警 JSON
	rawJSON := `{
		"msg": "TCP连接MD5认证失败[LocalAddress=192.168.169.1,LocalPort=179,RemoteAddress=192.168.169.2,RemotePort=52339,TcpProtocol=BGP,TcpVrfName=PUBLIC(0)]",
		"recoveryTime": null,
		"recoveryTimeDuration": null,
		"traceId": "collector/terra-snmp-collector/873760289",
		"originTime": "2026-08-20T08:40:15.614516249Z",
		"accountName": "",
		"autoRecovery": 1,
		"level": "WARNING",
		"log": "terra-snmp-collector  NJ-SCT-R01  192.168.169.1",
		"module": "device",
		"channel": "",
		"source": "NJ-SCT-R01",
		"trigger": 1,
		"serialNo": "DEV530415",
		"subId": "DEV530415",
		"blockedTenant": "",
		"component": "192.168.169.1",
		"comment": null,
		"time": "2026-08-20 16:40:15",
		"id": "78ab8351-3c41-413a-8b72-9d0f2ef37b83",
		"category": "TCP连接MD5认证失败",
		"tenant": ",test_4005,csc_fenzu11,"
	}`

	alerts, err := alert.ParseKafkaAlertMessage([]byte(rawJSON))
	require.NoError(t, err)
	require.Len(t, alerts, 1)

	a := alerts[0]
	assert.Equal(t, "TCP连接MD5认证失败", a.Name)
	assert.Equal(t, alert.SeverityWarning, a.Severity)
	assert.Equal(t, "NJ-SCT-R01", a.EntityName)
	assert.Equal(t, "kafka", a.Source)
	assert.Equal(t, "NJ-SCT-R01", a.Labels["device"])
	assert.Equal(t, "192.168.169.1", a.Labels["component"])
	assert.Equal(t, "DEV530415", a.Labels["serial_number"])

	// 验证从 msg 中正则解析出来的键值对
	assert.Equal(t, "192.168.169.1", a.Labels["localaddress"])
	assert.Equal(t, "179", a.Labels["localport"])
	assert.Equal(t, "192.168.169.2", a.Labels["remoteaddress"])
	assert.Equal(t, "BGP", a.Labels["tcpprotocol"])
	assert.Equal(t, "PUBLIC(0)", a.Labels["tcpvrfname"])

	// 验证时间解析
	assert.False(t, a.StartedAt.IsZero())
	assert.Equal(t, "2026-08-20T08:40:15.614516249Z", a.Labels["origin_time"])
}

func TestParseKafkaAlertMessage_ArrayAndStandard(t *testing.T) {
	// 测试数组格式
	arrayJSON := `[
		{
			"name": "LinkDown",
			"severity": "CRITICAL",
			"entity_name": "pe-01",
			"source": "prometheus"
		},
		{
			"name": "BGPFlap",
			"severity": "WARNING",
			"entity_name": "pe-01",
			"source": "syslog"
		}
	]`

	alerts, err := alert.ParseKafkaAlertMessage([]byte(arrayJSON))
	require.NoError(t, err)
	require.Len(t, alerts, 2)
	assert.Equal(t, "LinkDown", alerts[0].Name)
	assert.Equal(t, alert.SeverityCritical, alerts[0].Severity)
	assert.Equal(t, "BGPFlap", alerts[1].Name)
	assert.Equal(t, alert.SeverityWarning, alerts[1].Severity)
}

func TestParseKafkaAlertMessage_InterfaceAlert(t *testing.T) {
	// 仿造第三方网管的接口告警 JSON
	rawJSON := `{
		"msg": "接口Down [NJ-SCT-R01, Interface=GigabitEthernet0/0/1]",
		"recoveryTime": null,
		"recoveryTimeDuration": null,
		"traceId": "collector/terra-snmp-collector/869895907",
		"originTime": "2026-08-10T08:00:49.599986872Z",
		"accountName": "",
		"autoRecovery": 1,
		"level": "CRITICAL",
		"log": "terra-snmp-collector  NJ-SCT-R01  GigabitEthernet0/0/1",
		"module": "interface",
		"channel": "",
		"source": "NJ-SCT-R01",
		"trigger": 1,
		"serialNo": "DEV516602",
		"subId": "DEV516602",
		"blockedTenant": "",
		"component": "GigabitEthernet0/0/1",
		"comment": null,
		"time": "2026-08-10 16:00:49",
		"id": "6782a045-07d7-4f87-b3e3-afa00f209c22",
		"category": "接口Down",
		"tenant": ",csc_fenzu11,test,"
	}`

	alerts, err := alert.ParseKafkaAlertMessage([]byte(rawJSON))
	require.NoError(t, err)
	require.Len(t, alerts, 1)

	a := alerts[0]
	assert.Equal(t, "接口Down", a.Name)
	assert.Equal(t, alert.SeverityCritical, a.Severity)
	assert.Equal(t, "NJ-SCT-R01", a.EntityName)
	assert.Equal(t, "NJ-SCT-R01", a.Labels["device"])
	assert.Equal(t, "GigabitEthernet0/0/1", a.Labels["interface"])

	// 验证经过带 Schema 的 Normalizer 归一化后的实体类型和 URI
	reg := loadTestRegistry(t)
	norm := alert.NewAlertNormalizerWithSchema(reg, nil)
	normalized := norm.Normalize(a)

	assert.Equal(t, "Interface", normalized.EntityType)
	assert.Equal(t, "iface:NJ-SCT-R01_GigabitEthernet0/0/1", normalized.EntityURI)
}
