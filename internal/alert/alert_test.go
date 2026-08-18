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
