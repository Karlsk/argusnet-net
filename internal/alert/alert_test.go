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

	// 1. 测试从 interface + device labels 推导 URI（无 Schema，使用旧格式回退）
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

	// 2. 测试从 hostname 推导 Device URI（无 Schema 回退）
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

	// 3. 测试显式 uri label（最高优先级，无论是否有 Schema 都直接透传）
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

// TestAlertNormalizerWithSchema 验证注入 SchemaRegistry 后，URI 生成严格遵循 uriTemplate。
// 核心断言：Network_Slice 使用 "slice:" 前缀（来自 ontology/network_slice.yaml），
// VPN 使用 "vpn:" 前缀，Device 使用 "device:" 前缀。
func TestAlertNormalizerWithSchema(t *testing.T) {
	reg := loadTestRegistry(t)
	norm := alert.NewAlertNormalizerWithSchema(reg, nil)

	// 1. Network_Slice: Schema 驱动格式为 "slice:{slice_id}"，而旧回退格式为 "network_slice:{slice_id}"
	rawSlice := alert.RawAlert{
		Source: "controller",
		Name:   "SliceBandwidthViolation",
		Labels: map[string]string{
			"slice_id": "slice-2001",
		},
	}
	nSlice := norm.Normalize(rawSlice)
	assert.Equal(t, "Network_Slice", nSlice.EntityType)
	// ontology/network_slice.yaml: uriTemplate: "slice:{slice_id}"
	assert.Equal(t, "slice:slice-2001", nSlice.EntityURI, "Network_Slice URI 应使用 ontology uriTemplate 中的 slice: 前缀")

	// 2. VPN: uriTemplate "vpn:{vpn_id}" — 与旧格式一致，但走 Schema 路径
	rawVPN := alert.RawAlert{
		Source: "controller",
		Name:   "VPNDown",
		Labels: map[string]string{
			"vpn_id": "vpn-1001",
		},
	}
	nVPN := norm.Normalize(rawVPN)
	assert.Equal(t, "VPN", nVPN.EntityType)
	assert.Equal(t, "vpn:vpn-1001", nVPN.EntityURI)

	// 3. Device: uriTemplate "device:{serial_number}"，stableKey 名为 serial_number
	// keyMapper 为 nil 时，candidateProps["serial_number"] = device label 原始值
	rawDevice := alert.RawAlert{
		Source: "prometheus",
		Name:   "HighCPU",
		Labels: map[string]string{
			"device": "pe-core-01",
		},
	}
	nDevice := norm.Normalize(rawDevice)
	assert.Equal(t, "Device", nDevice.EntityType)
	assert.Equal(t, "device:pe-core-01", nDevice.EntityURI)

	// 4. Interface: uriTemplate "iface:{device_serial}_{if_name}"
	rawIface := alert.RawAlert{
		Source: "prometheus",
		Name:   "InterfaceDown",
		Labels: map[string]string{
			"device":    "pe-core-01",
			"interface": "GigabitEthernet0/0/1",
		},
	}
	nIface := norm.Normalize(rawIface)
	assert.Equal(t, "Interface", nIface.EntityType)
	assert.Equal(t, "iface:pe-core-01_GigabitEthernet0/0/1", nIface.EntityURI, "Interface URI 应使用 ontology uriTemplate iface:{device_serial}_{if_name}")

	// 5. 验证 AlertKeyMapper (hostname -> serial_number) 转换
	mapper := func(entityType, stableKey string, labels map[string]string) string {
		if entityType == "Interface" && stableKey == "device_serial" {
			if labels["device_serial"] == "pe-core-01" {
				return "SN-998877"
			}
		}
		return ""
	}
	normWithMapper := alert.NewAlertNormalizerWithSchema(reg, mapper)
	nIfaceMapped := normWithMapper.Normalize(rawIface)
	assert.Equal(t, "iface:SN-998877_GigabitEthernet0/0/1", nIfaceMapped.EntityURI, "应通过 KeyMapper 将 hostname 转换为 serial_number")

	// 6. 验证显式 uri label 仍优先于 Schema（最高优先级不变）
	rawExplicit := alert.RawAlert{
		Source: "zabbix",
		Name:   "CustomAlert",
		Labels: map[string]string{
			"uri":      "custom:explicit-uri",
			"slice_id": "slice-9999", // 即使有 slice_id 也应被忽略
		},
	}
	nExplicit := norm.Normalize(rawExplicit)
	assert.Equal(t, "custom:explicit-uri", nExplicit.EntityURI, "显式 uri label 应始终优先于 Schema 推导")
}

// TestAlertAggregatorWithSchema_DeviceGrouping 验证带 Schema 的聚合器能够基于 iface URI 正确聚合到设备维度
func TestAlertAggregatorWithSchema_DeviceGrouping(t *testing.T) {
	reg := loadTestRegistry(t)
	cfg := alert.AggregatorConfig{}
	agg := alert.NewAlertAggregatorWithSchema(cfg, reg, nil)

	// 1. 推送第一个接口告警
	raw1 := alert.RawAlert{
		Source:   "prometheus",
		Name:     "HighDropRate",
		Severity: alert.SeverityCritical,
		Labels: map[string]string{
			"device":    "router-pe-01",
			"interface": "GigabitEthernet0/0/1",
		},
	}
	_, incidents1, err := agg.Ingest([]alert.RawAlert{raw1})
	require.NoError(t, err)
	require.Len(t, incidents1, 1)
	assert.Equal(t, "iface:router-pe-01_GigabitEthernet0/0/1", incidents1[0].PrimaryURI)

	// 2. 推送同一设备另一个接口的告警 -> 应自动通过 extractDeviceRootURI 聚合到同一 Incident
	raw2 := alert.RawAlert{
		Source:   "prometheus",
		Name:     "InterfaceDown",
		Severity: alert.SeverityMajor,
		Labels: map[string]string{
			"device":    "router-pe-01",
			"interface": "GigabitEthernet0/0/2",
		},
	}
	_, incidents2, err := agg.Ingest([]alert.RawAlert{raw2})
	require.NoError(t, err)
	require.Len(t, incidents2, 1)
	assert.Equal(t, incidents1[0].ID, incidents2[0].ID, "同一设备的两个不同接口告警应聚合到同一个 Incident")
	assert.Contains(t, incidents2[0].AffectedURIs, "iface:router-pe-01_GigabitEthernet0/0/1")
	assert.Contains(t, incidents2[0].AffectedURIs, "iface:router-pe-01_GigabitEthernet0/0/2")
	assert.Contains(t, incidents2[0].AffectedURIs, "device:router-pe-01")
}

// loadTestRegistry 加载项目 ontology 目录返回 SchemaRegistry，供测试复用。
func loadTestRegistry(t *testing.T) *schemaRegistryForTest {
	t.Helper()
	reg := newSchemaRegistryForTest(t, "../../ontology")
	return reg
}


func TestAlertAggregator_DeduplicationAndGrouping(t *testing.T) {
	cfg := alert.AggregatorConfig{}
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

func TestAlertAggregator_ProviderBindingRules(t *testing.T) {
	cfg := alert.DefaultAggregatorConfig()
	// 1. 设置一条仅针对 prov-dc-a 生效的过滤规则
	cfg.FilterRules = []alert.FilterRule{
		{
			ID:          "filter-dc-a-only",
			Name:        "仅过滤数据中心A的警告",
			Enabled:     true,
			ProviderIDs: []string{"prov-dc-a"},
			AlertNames:  []string{"StorageWarning"},
			Action:      "drop",
		},
	}
	// 2. 设置一条仅针对 prov-dc-a 生效的关联收敛规则
	cfg.Rules = []alert.CorrelationRule{
		{
			ID:          "rule-dc-a-device",
			Name:        "数据中心A专用设备聚合",
			Enabled:     true,
			ProviderIDs: []string{"prov-dc-a"},
			AlertNames:  []string{"BGPSessionDown", "ISISDown"},
			GroupBy:     "device",
		},
	}

	agg := alert.NewAlertAggregator(cfg)
	now := time.Now()

	// 来自 prov-dc-a 的 StorageWarning 告警 -> 命中特定 Provider 规则，被丢弃
	raw1 := alert.RawAlert{
		ProviderID: "prov-dc-a",
		Name:       "StorageWarning",
		Severity:   alert.SeverityWarning,
		EntityName: "Router-1",
		StartedAt:  now,
	}

	// 来自 prov-dc-b 的 StorageWarning 告警 -> 未命中 prov-dc-a 的规则，正常通过
	raw2 := alert.RawAlert{
		ProviderID: "prov-dc-b",
		Name:       "StorageWarning",
		Severity:   alert.SeverityWarning,
		EntityName: "Router-2",
		StartedAt:  now,
	}

	normList, incidents, err := agg.Ingest([]alert.RawAlert{raw1, raw2})
	require.NoError(t, err)
	assert.Len(t, normList, 1)
	assert.Equal(t, "prov-dc-b", normList[0].ProviderID)
	assert.Len(t, incidents, 1)
}

func TestAlertAggregator_ProviderDedupRuleOverride(t *testing.T) {
	cfg := alert.DefaultAggregatorConfig()

	// 为 prov-snmp 配置 10 分钟专属去重窗口与专属字段
	cfg.ProviderDedupRules = []alert.ProviderDedupRule{
		{
			ID:                 "pdedup-snmp",
			ProviderID:         "prov-snmp",
			Enabled:            true,
			DedupWindowMinutes: 10,
			FingerprintFields:  []string{"source", "name", "component"},
		},
	}

	agg := alert.NewAlertAggregator(cfg)
	now := time.Now()

	// 1. prov-snmp 告警 1
	rawSnmp1 := alert.RawAlert{
		ProviderID: "prov-snmp",
		Source:     "snmp",
		Name:       "FanFailure",
		Severity:   alert.SeverityWarning,
		EntityName: "Switch-01",
		Labels: map[string]string{
			"component": "FAN-0",
		},
		StartedAt: now,
	}

	// 2. 5分钟后收到同组件告警 (超出全局3分钟，但在该源10分钟窗口内) -> 应该被去重压制
	rawSnmp2 := alert.RawAlert{
		ProviderID: "prov-snmp",
		Source:     "snmp",
		Name:       "FanFailure",
		Severity:   alert.SeverityWarning,
		EntityName: "Switch-01",
		Labels: map[string]string{
			"component": "FAN-0",
		},
		StartedAt: now.Add(5 * time.Minute),
	}

	_, _, err := agg.Ingest([]alert.RawAlert{rawSnmp1})
	require.NoError(t, err)

	normList2, _, err := agg.Ingest([]alert.RawAlert{rawSnmp2})
	require.NoError(t, err)
	assert.Len(t, normList2, 1)
	assert.Equal(t, 2, normList2[0].Count) // 成功命中专属 10 分钟窗口累加 Count 为 2
}

func TestAlertAggregator_FilterSilenceAction(t *testing.T) {
	cfg := alert.DefaultAggregatorConfig()
	cfg.FilterRules = []alert.FilterRule{
		{
			ID:         "filter-silence-bgp",
			Name:       "静默所有BGP振荡告警",
			Enabled:    true,
			AlertNames: []string{"*BGP*"},
			Action:     "silence",
		},
	}
	agg := alert.NewAlertAggregator(cfg)

	raw := alert.RawAlert{
		Source:     "kafka",
		Name:       "BGPFlap",
		Severity:   alert.SeverityWarning,
		EntityName: "pe-01",
	}

	normList, incidents, err := agg.Ingest([]alert.RawAlert{raw})
	require.NoError(t, err)
	assert.Len(t, normList, 1, "silenced alert should be recorded in normalized feed")
	assert.Equal(t, "true", normList[0].Labels["silenced"])
	assert.Equal(t, "静默所有BGP振荡告警", normList[0].Labels["silence_rule"])
	assert.Empty(t, incidents, "silenced alert should not generate incident")
}

func TestAlertAggregator_StrictFingerprintFieldsDeduplication(t *testing.T) {
	cfg := alert.DefaultAggregatorConfig()
	// 配置仅按 source + name 进行指纹计算
	cfg.ProviderDedupRules = []alert.ProviderDedupRule{
		{
			ID:                 "pdedup-custom",
			ProviderID:         "prov-kafka-alert",
			Enabled:            true,
			DedupWindowMinutes: 3,
			FingerprintFields:  []string{"source", "name"},
		},
	}
	agg := alert.NewAlertAggregator(cfg)
	now := time.Now()

	// 告警1: 携带 trace_id 1, sub_id 1, port 2343
	raw1 := alert.RawAlert{
		ProviderID: "prov-kafka-alert",
		Source:     "NJ-SCT-R02",
		Name:       "PE端口Down",
		Severity:   alert.SeverityCritical,
		StartedAt:  now,
		Labels: map[string]string{
			"trace_id":  "5870622",
			"serial_no": "DEV540320",
			"component": "GigabitEthernet0/9/1.2343",
		},
	}

	// 告警2: 5秒后到来，携带不同的 trace_id 2, sub_id 2, port 2345，但 source 和 name 相同
	raw2 := alert.RawAlert{
		ProviderID: "prov-kafka-alert",
		Source:     "NJ-SCT-R02",
		Name:       "PE端口Down",
		Severity:   alert.SeverityCritical,
		StartedAt:  now.Add(5 * time.Second),
		Labels: map[string]string{
			"trace_id":  "5870626",
			"serial_no": "DEV540321",
			"component": "GigabitEthernet0/9/1.2345",
		},
	}

	norm1, _, err := agg.Ingest([]alert.RawAlert{raw1})
	require.NoError(t, err)
	assert.Len(t, norm1, 1)
	assert.Equal(t, 1, norm1[0].Count)

	norm2, _, err := agg.Ingest([]alert.RawAlert{raw2})
	require.NoError(t, err)
	assert.Len(t, norm2, 1)
	assert.Equal(t, 2, norm2[0].Count, "应命中 source+name 白名单指纹去重，Count 累加为 2")
	assert.Equal(t, norm1[0].Fingerprint, norm2[0].Fingerprint, "两条告警指纹应完全相同")
}

func TestAlertAggregator_DynamicLabelGrouping(t *testing.T) {
	cfg := alert.DefaultAggregatorConfig()
	// 配置自定义动态标签收敛规则：按 datacenter 和 rack 多维度聚合
	cfg.Rules = []alert.CorrelationRule{
		{
			ID:            "rule-dc-rack-storm",
			Name:          "数据中心与机架环境告警聚合",
			Enabled:       true,
			AlertNames:    []string{"HighTemp*", "PowerFault*", "FanAbnormal"},
			GroupBy:       "label:datacenter, label:rack",
			WindowMinutes: 5,
		},
	}
	agg := alert.NewAlertAggregator(cfg)
	now := time.Now()

	// 告警1: 北京DC机架R-101上的高温告警 (设备 sw-01)
	raw1 := alert.RawAlert{
		Source:     "monitor",
		Name:       "HighTempWarning",
		Severity:   alert.SeverityWarning,
		StartedAt:  now,
		EntityName: "sw-01",
		Labels: map[string]string{
			"datacenter": "BJ-DC-01",
			"rack":       "R-101",
			"device":     "sw-01",
		},
	}

	// 告警2: 1分钟后，同一机架 R-101 上的电源故障告警 (不同设备 sw-02)
	raw2 := alert.RawAlert{
		Source:     "monitor",
		Name:       "PowerFaultCritical",
		Severity:   alert.SeverityCritical,
		StartedAt:  now.Add(1 * time.Minute),
		EntityName: "sw-02",
		Labels: map[string]string{
			"datacenter": "BJ-DC-01",
			"rack":       "R-101",
			"device":     "sw-02",
		},
	}

	// 告警3: 另一机房上海DC的高温告警
	raw3 := alert.RawAlert{
		Source:     "monitor",
		Name:       "HighTempWarning",
		Severity:   alert.SeverityWarning,
		StartedAt:  now.Add(2 * time.Minute),
		EntityName: "sw-03",
		Labels: map[string]string{
			"datacenter": "SH-DC-02",
			"rack":       "R-101",
			"device":     "sw-03",
		},
	}

	_, incidents, err := agg.Ingest([]alert.RawAlert{raw1, raw2, raw3})
	require.NoError(t, err)

	// raw1 和 raw2 同属 BJ-DC-01/R-101 应聚合成 1 个 Incident；raw3 在 SH-DC-02 属于另一个 Incident
	assert.Len(t, incidents, 2, "应生成 2 个独立的事件")

	// 查找 BJ-DC-01 相关的事件
	var bjInc *alert.Incident
	for _, inc := range incidents {
		if len(inc.Alerts) == 2 {
			bjInc = inc
		}
	}
	require.NotNil(t, bjInc, "应存在包含 2 条告警的聚合事件")
	assert.Equal(t, alert.SeverityCritical, bjInc.Severity, "Incident 级别应提升为 Critical")
}

func TestAlertAggregator_TemplatePipelineGrouping(t *testing.T) {
	cfg := alert.DefaultAggregatorConfig()
	// 使用模板与管道过滤器：将告警按根设备 URI + 环境标签进行动态拼接
	cfg.Rules = []alert.CorrelationRule{
		{
			ID:            "rule-tpl-device-env",
			Name:          "模板表达式收敛规则",
			Enabled:       true,
			AlertNames:    []string{"*Down", "*Loss"},
			GroupBy:       "{{ entity_uri | root_device }}__{{ labels.env | lower }}",
			WindowMinutes: 5,
		},
	}
	agg := alert.NewAlertAggregator(cfg)
	now := time.Now()

	// 告警1: pe-01 上 ge-0/0/1 端口 Down (生产环境)
	raw1 := alert.RawAlert{
		Source:     "snmp",
		Name:       "PortDown",
		Severity:   alert.SeverityCritical,
		StartedAt:  now,
		EntityName: "pe-01",
		Labels: map[string]string{
			"env":       "PROD",
			"uri":       "interface:pe-01:ge-0-0-1",
		},
	}

	// 告警2: 30秒后，同一台 pe-01 上 ISIS 邻居 Loss (同样是生产环境 PROD)
	raw2 := alert.RawAlert{
		Source:     "controller",
		Name:       "ISISLoss",
		Severity:   alert.SeverityCritical,
		StartedAt:  now.Add(30 * time.Second),
		EntityName: "pe-01",
		Labels: map[string]string{
			"env":       "prod",
			"uri":       "isis:pe-01",
		},
	}

	// 告警3: 另一台设备 pe-02 的端口 Down
	raw3 := alert.RawAlert{
		Source:     "snmp",
		Name:       "PortDown",
		Severity:   alert.SeverityCritical,
		StartedAt:  now.Add(40 * time.Second),
		EntityName: "pe-02",
		Labels: map[string]string{
			"env":       "prod",
			"uri":       "interface:pe-02:ge-0-0-1",
		},
	}

	_, incidents, err := agg.Ingest([]alert.RawAlert{raw1, raw2, raw3})
	require.NoError(t, err)

	assert.Len(t, incidents, 2, "raw1与raw2计算出相同的 GroupKey 应合并，raw3应独立")

	// 检查 pe-01 事件的 GroupKey 和聚合告警条数
	var pe01Inc *alert.Incident
	for _, inc := range incidents {
		if len(inc.Alerts) == 2 {
			pe01Inc = inc
		}
	}
	require.NotNil(t, pe01Inc)
	assert.Equal(t, "device:pe-01__prod", pe01Inc.GroupKey)
}

func TestAlertAggregator_IncidentPrefix(t *testing.T) {
	cfg := alert.DefaultAggregatorConfig()
	// 配置带有事件前缀的收敛规则
	cfg.Rules = []alert.CorrelationRule{
		{
			ID:             "rule-custom-prefix",
			Name:           "骨干链路中断风暴聚合",
			Enabled:        true,
			AlertNames:     []string{"LinkDown*"},
			IncidentPrefix: "[骨干风暴]",
			GroupBy:        "device",
			WindowMinutes:  5,
		},
	}
	agg := alert.NewAlertAggregator(cfg)
	now := time.Now()

	raw := alert.RawAlert{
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

	_, incidents, err := agg.Ingest([]alert.RawAlert{raw})
	require.NoError(t, err)
	require.Len(t, incidents, 1)

	// 标题应包含 [骨干风暴] 前缀
	assert.Equal(t, "[骨干风暴] [interface:pe-01:ge-0-0-1] LinkDown", incidents[0].Title)
}

func TestAlertAggregator_UnmatchedAlertStrategy(t *testing.T) {
	now := time.Now()
	rawUnmatched := alert.RawAlert{
		Source:     "kafka",
		Name:       "UnknownRandomAlarm",
		Severity:   alert.SeverityWarning,
		StartedAt:  now,
		EntityName: "sw-edge-01",
		Labels: map[string]string{
			"device": "sw-edge-01",
		},
	}

	// 1. 默认/宽松模式 (fallback_incident): 未匹配规则的告警正常生成 Incident
	cfgFallback := alert.AggregatorConfig{
		UnmatchedAlertStrategy: alert.StrategyFallbackIncident,
		Rules:                  []alert.CorrelationRule{}, // 无任何规则
	}
	aggFallback := alert.NewAlertAggregator(cfgFallback)
	feed1, incs1, err := aggFallback.Ingest([]alert.RawAlert{rawUnmatched})
	require.NoError(t, err)
	require.Len(t, feed1, 1)
	require.Len(t, incs1, 1, "宽松模式下未命中规则应生成兜底 Incident")
	assert.Equal(t, "device:sw-edge-01", incs1[0].PrimaryURI)

	// 2. 严谨/场景驱动模式 (ignore): 未匹配规则的告警仅在 Feed 留存，不生成 Incident
	cfgIgnore := alert.AggregatorConfig{
		UnmatchedAlertStrategy: alert.StrategyIgnore,
		Rules:                  []alert.CorrelationRule{}, // 无任何规则
	}
	aggIgnore := alert.NewAlertAggregator(cfgIgnore)
	feed2, incs2, err := aggIgnore.Ingest([]alert.RawAlert{rawUnmatched})
	require.NoError(t, err)
	require.Len(t, feed2, 1, "告警动态流应正常记录该告警")
	require.Empty(t, incs2, "严谨模式下未命中规则绝不生成 Incident")

	// 3. 严谨模式下，命中关联规则的告警依然正常生成 Incident
	cfgIgnoreWithRule := alert.AggregatorConfig{
		UnmatchedAlertStrategy: alert.StrategyIgnore,
		Rules: []alert.CorrelationRule{
			{
				ID:         "rule-matched",
				Name:       "测试已知故障",
				Enabled:    true,
				AlertNames: []string{"KnownFaultAlarm"},
				GroupBy:    "device",
			},
		},
	}
	aggIgnoreRule := alert.NewAlertAggregator(cfgIgnoreWithRule)
	rawMatched := alert.RawAlert{
		Source:     "kafka",
		Name:       "KnownFaultAlarm",
		Severity:   alert.SeverityCritical,
		StartedAt:  now,
		EntityName: "sw-edge-01",
		Labels: map[string]string{
			"device": "sw-edge-01",
		},
	}
	feed3, incs3, err := aggIgnoreRule.Ingest([]alert.RawAlert{rawMatched})
	require.NoError(t, err)
	require.Len(t, feed3, 1)
	require.Len(t, incs3, 1, "严谨模式下命中了规则的告警必须正常生成 Incident")
}

func TestAlertAggregator_UnmatchedAlertGhostIncidentPrevention(t *testing.T) {
	now := time.Now()
	// 1. 初始化宽松模式，先产生一个已归纳到 Incident 的历史告警
	cfg := alert.AggregatorConfig{
		UnmatchedAlertStrategy: alert.StrategyFallbackIncident,
		Rules:                  []alert.CorrelationRule{},
	}
	agg := alert.NewAlertAggregator(cfg)

	raw := alert.RawAlert{
		Source:     "controller",
		Name:       "Telemetry连接失败",
		Severity:   alert.SeverityCritical,
		StartedAt:  now.Add(-10 * time.Minute),
		EntityName: "NJ-CORE-RT-ZX-M6KS-02-WLC11",
		Labels: map[string]string{
			"device": "NJ-CORE-RT-ZX-M6KS-02-WLC11",
		},
	}

	_, incs, err := agg.Ingest([]alert.RawAlert{raw})
	require.NoError(t, err)
	require.Len(t, incs, 1, "初始状态下生成了历史 Incident")
	historyIncID := incs[0].ID

	// 2. 切换为场景驱动模式 (StrategyIgnore)
	cfg.UnmatchedAlertStrategy = alert.StrategyIgnore
	agg.UpdateConfig(cfg)

	// 3. 产生新的同名告警 (新时间戳)
	rawNew := alert.RawAlert{
		Source:     "controller",
		Name:       "Telemetry连接失败",
		Severity:   alert.SeverityCritical,
		StartedAt:  now,
		EntityName: "NJ-CORE-RT-ZX-M6KS-02-WLC11",
		Labels: map[string]string{
			"device": "NJ-CORE-RT-ZX-M6KS-02-WLC11",
		},
	}

	_, newIncs, err := agg.Ingest([]alert.RawAlert{rawNew})
	require.NoError(t, err)
	require.Empty(t, newIncs, "场景驱动模式下未命中规则不应产生新 Incident")

	// 4. 查询告警流 (ListAlertsPaged)
	pageResult := agg.ListAlertsPaged(alert.AlertQueryParams{
		Page:     1,
		PageSize: 10,
	})
	require.NotEmpty(t, pageResult.Items)

	// 找到该告警，断言其 IncidentID 不应被错误回填为历史 Incident 的 ID
	var targetAlert *alert.NormalizedAlert
	for _, a := range pageResult.Items {
		if a.Name == "Telemetry连接失败" {
			targetAlert = a
			break
		}
	}
	require.NotNil(t, targetAlert)
	assert.Empty(t, targetAlert.IncidentID, "场景驱动模式下被忽略的告警，其 IncidentID 应保持为空，不能被幽灵关联历史事件 %s", historyIncID)
}



