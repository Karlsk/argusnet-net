package alert_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/alert"
)

func TestCalculateFingerprint(t *testing.T) {
	fp1 := alert.CalculateFingerprint("prometheus", "LinkDown", "interface:pe-01:ge-0-0-1", map[string]string{
		"region": "bj",
		"env":    "prod",
	})

	// 标签顺序颠倒，指纹应保持一致
	fp2 := alert.CalculateFingerprint("prometheus", "LinkDown", "interface:pe-01:ge-0-0-1", map[string]string{
		"env":    "prod",
		"region": "bj",
	})

	assert.NotEmpty(t, fp1)
	assert.Equal(t, fp1, fp2)

	// 改变实体 URI，指纹不同
	fp3 := alert.CalculateFingerprint("prometheus", "LinkDown", "interface:pe-02:ge-0-0-1", map[string]string{
		"region": "bj",
		"env":    "prod",
	})
	assert.NotEqual(t, fp1, fp3)
}

func TestAlertNormalizer(t *testing.T) {
	norm := alert.NewAlertNormalizer()

	// 1. 测试从 interface + device labels 推导 URI
	raw1 := alert.RawAlert{
		Source:   "prometheus",
		Name:     "HighDropRate",
		Severity: alert.SeverityCritical,
		Labels: map[string]string{
			"device":    "core-router-01",
			"interface": "GigabitEthernet0/0/1",
		},
	}
	n1 := norm.Normalize(raw1)
	assert.Equal(t, "Interface", n1.EntityType)
	assert.Equal(t, "interface:core-router-01:GigabitEthernet0/0/1", n1.EntityURI)
	assert.Equal(t, alert.SeverityCritical, n1.Severity)
	assert.NotEmpty(t, n1.Fingerprint)

	// 2. 测试从 hostname 推导 Device URI
	raw2 := alert.RawAlert{
		Source:   "zabbix",
		Name:     "HighCPUUsage",
		Severity: alert.SeverityMajor,
		Labels: map[string]string{
			"hostname": "pe-02",
		},
	}
	n2 := norm.Normalize(raw2)
	assert.Equal(t, "Device", n2.EntityType)
	assert.Equal(t, "device:pe-02", n2.EntityURI)

	// 3. 测试显式 uri label
	raw3 := alert.RawAlert{
		Source: "controller",
		Name:   "SliceDegraded",
		Labels: map[string]string{
			"uri": "network_slice:slice-1001",
		},
	}
	n3 := norm.Normalize(raw3)
	assert.Equal(t, "network_slice:slice-1001", n3.EntityURI)
}

func TestAlertAggregator_DeduplicationAndGrouping(t *testing.T) {
	cfg := alert.AggregatorConfig{
		DedupWindowMinutes: 2,
		GroupWindowMinutes: 5,
		MaxAlerts:          100,
	}
	agg := alert.NewAlertAggregator(cfg)

	now := time.Now()

	// 1. 发送第一条告警 (PE-01 端口 Down)
	raw1 := alert.RawAlert{
		Source:     "prometheus",
		Name:       "LinkDown",
		Severity:   alert.SeverityCritical,
		StartedAt:  now,
		EntityName: "pe-01",
		Labels: map[string]string{
			"device":    "pe-01",
			"interface": "ge-0-0-1",
		},
	}
	normList, incidents, err := agg.Ingest([]alert.RawAlert{raw1})
	require.NoError(t, err)
	assert.Len(t, normList, 1)
	assert.Equal(t, 1, normList[0].Count)
	assert.Len(t, incidents, 1)
	assert.Equal(t, "interface:pe-01:ge-0-0-1", incidents[0].PrimaryURI)
	assert.Equal(t, alert.SeverityCritical, incidents[0].Severity)

	// 2. 1分钟后重复收到相同告警 -> 触发去重与计数累加
	raw1Repeat := raw1
	raw1Repeat.StartedAt = now.Add(1 * time.Minute)
	normList2, incidents2, err := agg.Ingest([]alert.RawAlert{raw1Repeat})
	require.NoError(t, err)
	assert.Len(t, normList2, 1)
	assert.Equal(t, 2, normList2[0].Count) // count 累加为 2
	assert.Len(t, incidents2, 1)
	assert.Equal(t, incidents[0].ID, incidents2[0].ID) // 依然归属同一事件

	// 3. 2分钟后收到同一设备的衍生告警 (BGP 邻居中断) -> 自动聚合到同一 Incident
	raw2 := alert.RawAlert{
		Source:     "controller",
		Name:       "BGPNeighborLoss",
		Severity:   alert.SeverityMajor,
		StartedAt:  now.Add(2 * time.Minute),
		EntityName: "pe-01",
		Labels: map[string]string{
			"device": "pe-01",
		},
	}
	_, incidents3, err := agg.Ingest([]alert.RawAlert{raw2})
	require.NoError(t, err)
	assert.Len(t, incidents3, 1)
	assert.Equal(t, incidents[0].ID, incidents3[0].ID)
	assert.Len(t, incidents3[0].Alerts, 2) // 聚合包含 2 条不同告警
	assert.Contains(t, incidents3[0].AffectedURIs, "device:pe-01")

	// 4. 查询 Incidents 列表
	list := agg.ListIncidents(10, "")
	assert.Len(t, list, 1)

	// 5. 解决 Incident
	err = agg.ResolveIncident(incidents[0].ID)
	require.NoError(t, err)

	inc, err := agg.GetIncident(incidents[0].ID)
	require.NoError(t, err)
	assert.Equal(t, alert.IncidentStatusResolved, inc.Status)
}

func TestAlertAggregator_CorrelationRules(t *testing.T) {
	// 配置切片维度聚合规则
	cfg := alert.DefaultAggregatorConfig()
	agg := alert.NewAlertAggregator(cfg)

	now := time.Now()

	// 1. 同一切片下的两条告警
	raw1 := alert.RawAlert{
		Source:     "telemetry",
		Name:       "SliceBandwidthViolation",
		Severity:   alert.SeverityWarning,
		StartedAt:  now,
		EntityName: "slice-1001",
		Labels: map[string]string{
			"slice_id": "slice-1001",
			"uri":      "network_slice:slice-1001",
		},
	}
	raw2 := alert.RawAlert{
		Source:     "telemetry",
		Name:       "SliceLatencyViolation",
		Severity:   alert.SeverityCritical,
		StartedAt:  now.Add(30 * time.Second),
		EntityName: "slice-1001",
		Labels: map[string]string{
			"slice_id": "slice-1001",
			"uri":      "network_slice:slice-1001",
		},
	}

	_, incidents, err := agg.Ingest([]alert.RawAlert{raw1, raw2})
	require.NoError(t, err)
	assert.Len(t, incidents, 1)
	assert.Equal(t, "network_slice:slice-1001", incidents[0].PrimaryURI)
	assert.Equal(t, alert.SeverityCritical, incidents[0].Severity)
	assert.Len(t, incidents[0].Alerts, 2)
}

func TestAlertAggregator_FilterRules(t *testing.T) {
	cfg := alert.DefaultAggregatorConfig()
	agg := alert.NewAlertAggregator(cfg)

	now := time.Now()

	// 1. 发送一条命中 env=test 规则的告警 -> 应被前置丢弃
	rawTest := alert.RawAlert{
		Source:     "prometheus",
		Name:       "HighDropRate",
		Severity:   alert.SeverityCritical,
		StartedAt:  now,
		EntityName: "test-pe-01",
		Labels: map[string]string{
			"env":    "test",
			"device": "test-pe-01",
		},
	}

	// 2. 发送一条命中 severity=info 规则的告警 -> 应被前置丢弃
	rawInfo := alert.RawAlert{
		Source:     "controller",
		Name:       "HeartbeatNotification",
		Severity:   alert.SeverityInfo,
		StartedAt:  now,
		EntityName: "pe-01",
	}

	// 3. 发送一条正常生产告警 -> 应正常通过并生成 Incident
	rawProd := alert.RawAlert{
		Source:     "prometheus",
		Name:       "LinkDown",
		Severity:   alert.SeverityCritical,
		StartedAt:  now,
		EntityName: "pe-01",
		Labels: map[string]string{
			"env":       "prod",
			"device":    "pe-01",
			"interface": "ge-0-0-1",
		},
	}

	normList, incidents, err := agg.Ingest([]alert.RawAlert{rawTest, rawInfo, rawProd})
	require.NoError(t, err)
	assert.Len(t, normList, 1) // 仅 rawProd 通过
	assert.Equal(t, "LinkDown", normList[0].Name)
	assert.Len(t, incidents, 1)
	assert.Equal(t, "interface:pe-01:ge-0-0-1", incidents[0].PrimaryURI)
}

func TestAlertAggregator_WildcardMatching(t *testing.T) {
	cfg := alert.DefaultAggregatorConfig()
	// 配置通配符过滤规则与收敛规则
	cfg.FilterRules = []alert.FilterRule{
		{
			ID:         "filter-drop-all",
			Name:       "过滤所有丢包类告警",
			Enabled:    true,
			AlertNames: []string{"*Drop*"},
			Action:     "drop",
		},
	}
	cfg.Rules = []alert.CorrelationRule{
		{
			ID:         "rule-link-all",
			Name:       "链路类告警收敛",
			Enabled:    true,
			AlertNames: []string{"Link*"},
			GroupBy:    "device",
		},
	}

	agg := alert.NewAlertAggregator(cfg)
	now := time.Now()

	// 1. HighDropRatePacket 应该被通配符 *Drop* 过滤丢弃
	rawDrop := alert.RawAlert{
		Source:     "telemetry",
		Name:       "HighDropRatePacket",
		Severity:   alert.SeverityCritical,
		StartedAt:  now,
		EntityName: "pe-01",
	}

	// 2. LinkFlapFast 与 LinkDownPort 应该命中通配符 Link* 规则被聚合到同一个 Incident
	rawLink1 := alert.RawAlert{
		Source:     "syslog",
		Name:       "LinkFlapFast",
		Severity:   alert.SeverityMajor,
		StartedAt:  now,
		EntityName: "pe-01",
		Labels: map[string]string{
			"device":    "pe-01",
			"interface": "ge-0-0-2",
		},
	}
	rawLink2 := alert.RawAlert{
		Source:     "syslog",
		Name:       "LinkDownPort",
		Severity:   alert.SeverityCritical,
		StartedAt:  now.Add(5 * time.Second),
		EntityName: "pe-01",
		Labels: map[string]string{
			"device":    "pe-01",
			"interface": "ge-0-0-3",
		},
	}

	normList, incidents, err := agg.Ingest([]alert.RawAlert{rawDrop, rawLink1, rawLink2})
	require.NoError(t, err)
	assert.Len(t, normList, 2) // rawDrop 丢弃，rawLink1 与 rawLink2 通过
	assert.Equal(t, "LinkFlapFast", normList[0].Name)
	assert.Equal(t, "LinkDownPort", normList[1].Name)
	assert.Len(t, incidents, 1) // 两条命中 Link* 且同一设备的告警自动收敛为 1 个 Incident
	assert.Len(t, incidents[0].Alerts, 2)
	assert.Equal(t, alert.SeverityCritical, incidents[0].Severity)
}



