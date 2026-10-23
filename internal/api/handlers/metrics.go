package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"math/rand"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"gitlab.com/pml/network-digital-twin/internal/api/response"
	"gitlab.com/pml/network-digital-twin/internal/provider"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

// MetricsHandler 负责时序监控指标的聚合查询与场景化迷你图数据供给
type MetricsHandler struct {
	providerRepo repository.ProviderRepository
}

// NewMetricsHandler 创建 MetricsHandler 实例
func NewMetricsHandler(repo repository.ProviderRepository) *MetricsHandler {
	return &MetricsHandler{
		providerRepo: repo,
	}
}

// MetricQueryResponse 单个指标查询响应格式
type MetricQueryResponse struct {
	Target  string                     `json:"target"`
	Metric  string                     `json:"metric"`
	Unit    string                     `json:"unit"`
	Source  string                     `json:"source"` // "influxdb" | "mock"
	Latest  float64                    `json:"latest"`
	Peak    float64                    `json:"peak"`
	Average float64                    `json:"average"`
	Series  []provider.MetricDataPoint `json:"series"`
}

// QueryMetrics 查询网络节点/链路的时序指标数据
// @Summary 查询网络实体时序遥测指标
// @Tags Metrics
// @Produce json
// @Param target query string true "目标节点标识或名称 (例如 CORE-01 或 device:CORE-01)"
// @Param metric query string false "指标类型: cpu, memory, traffic, loss, temp (默认 cpu)"
// @Param range query string false "时间范围: 15m, 1h, 6h, 24h (默认 1h)"
// @Success 200 {object} response.Response{data=MetricQueryResponse}
// @Router /api/v1/metrics/query [get]
func (h *MetricsHandler) QueryMetrics(c *gin.Context) {
	target := strings.TrimSpace(c.Query("target"))
	if target == "" {
		target = "Core-Router-01"
	}
	// 剥离 URI 前缀 (例如 "device:CORE-01" -> "CORE-01")
	if strings.Contains(target, ":") {
		parts := strings.Split(target, ":")
		target = parts[len(parts)-1]
	}

	metric := strings.ToLower(strings.TrimSpace(c.Query("metric")))
	if metric == "" {
		metric = "cpu"
	}

	timeRange := strings.ToLower(strings.TrimSpace(c.Query("range")))
	if timeRange == "" {
		timeRange = "1h"
	}

	// 1. 尝试从启用的 InfluxDB Provider 查询真实数据
	if h.providerRepo != nil {
		points, err := h.tryQueryInfluxDB(c.Request.Context(), target, metric, timeRange)
		if err != nil {
			slog.Warn("try query influxdb failed", "target", target, "metric", metric, "error", err)
		} else if len(points) > 0 {
			resp := buildMetricResponse(target, metric, "influxdb", points)
			response.OK(c, resp)
			return
		}
	}

	// 2. 无数据时不回退 mock，真实返回空序列
	resp := buildMetricResponse(target, metric, "influxdb", make([]provider.MetricDataPoint, 0))
	response.OK(c, resp)
}

// tryQueryInfluxDB 尝试从启用的 InfluxDB 数据源拉取
func (h *MetricsHandler) tryQueryInfluxDB(ctx context.Context, target, metric, timeRange string) ([]provider.MetricDataPoint, error) {
	providers, err := h.providerRepo.List(ctx)
	if err != nil {
		return nil, err
	}

	var activeConfig []byte
	for _, p := range providers {
		if p.Enabled && p.ProviderType == provider.ProviderTypeInfluxDB {
			activeConfig = p.Config
			break
		}
	}

	if len(activeConfig) == 0 {
		return nil, fmt.Errorf("no active influxdb provider")
	}

	var cfg provider.InfluxDBConfig
	if err := json.Unmarshal(activeConfig, &cfg); err != nil {
		return nil, err
	}

	client, err := provider.NewInfluxClient(cfg)
	if err != nil {
		return nil, err
	}

	measurement, field, tag := resolveMeasurementField(metric)
	if measurement == "" {
		return nil, fmt.Errorf("unknown measurement mapping for metric: %s", metric)
	}
	return client.QueryMetricSeries(ctx, measurement, field, tag, target, timeRange)
}

// resolveMeasurementField 根据指标类型映射到用户 InfluxDB 中的真实表名
func resolveMeasurementField(metric string) (measurement, field, tag string) {
	switch metric {
	// ── 第一层：硬件与系统健康 (Hardware & System) ──
	case "cpu":
		// 用户实测表结构: dev_cpu_monitor, 字段: value, 标签: host (例如 NJ-SCT-R03) / ip
		return "dev_cpu_monitor", "value", "host"
	case "memory", "mem":
		// 用户实测表结构: dev_mem_monitor, 字段: used (例如 37), 标签: host / ip
		return "dev_mem_monitor", "used", "host"
	case "temp", "temperature":
		// 用户实测表结构: dev_temp_monitor, 字段: temp (例如 38), 标签: host / ip
		return "dev_temp_monitor", "temp", "host"
	case "disk":
		// 用户实测表结构: dev_disk_monitor, 字段: used_percent (例如 61.97), 标签: host / ip
		return "dev_disk_monitor", "used_percent", "host"

	// ── 第二层：接口与物理链路 (Interface & Physical Link) ──
	case "traffic", "traffic_in":
		// 用户实测活跃表: xr_intf_stats，字段: byte_in，标签: routername / host / name
		return "xr_intf_stats", "byte_in", "routername"
	case "traffic_out":
		// 用户实测活跃表: xr_intf_stats，字段: byte_out，标签: routername / host / name
		return "xr_intf_stats", "byte_out", "routername"
	case "loss":
		// 用户实测活跃表: pe_link_stats，字段: Loss (丢包率 %)，标签: hn1 / hn2 / linkId / if1
		return "pe_link_stats", "Loss", "linkId"
	case "jitter", "delay", "rtt":
		// 用户实测活跃表: pe_link_stats，字段: delayDeviation (抖动 ms) / rtt，标签: hn1 / hn2 / linkId
		return "pe_link_stats", "delayDeviation", "linkId"
	case "optical", "power":
		return "port_physical_stats", "rx_power", "host"

	// ── 第三层：业务切片与流量工程 (TE Tunnel & Slice SLA) ──
	case "te_tunnel":
		// 用户实测活跃表: te_tunnel_stats，字段: byte_in，标签: routername / host / name
		return "te_tunnel_stats", "byte_in", "routername"
	case "vpn_slice":
		// 用户实测活跃表: vpn_intf_stats，字段: byte_in，标签: routername / host / vpn_name
		return "vpn_intf_stats", "byte_in", "routername"
	case "twamp":
		// 用户实测活跃表: telemetry_twamp，字段: twoWayAvgDelay，标签: host / ip
		return "telemetry_twamp", "twoWayAvgDelay", "host"

	default:
		return "", "", ""
	}
}

// buildMetricResponse 计算汇总并打包响应
func buildMetricResponse(target, metric, source string, points []provider.MetricDataPoint) MetricQueryResponse {
	if points == nil {
		points = make([]provider.MetricDataPoint, 0)
	}
	unit := "%"
	switch metric {
	case "traffic", "traffic_in", "traffic_out", "te_tunnel", "vpn_slice":
		unit = "Mbps"
	case "loss":
		unit = "%"
	case "jitter", "delay", "rtt", "twamp":
		unit = "ms"
	case "temp", "temperature":
		unit = "°C"
	case "disk":
		unit = "%"
	case "optical", "power":
		unit = "dBm"
	}

	// 对特定采集物理量做标度规整（如流量字节转换为 Mbps、twamp 微秒转换为 ms）
	normalizedPoints := make([]provider.MetricDataPoint, 0, len(points))
	for _, p := range points {
		val := p.Value
		if metric == "twamp" {
			// 如果数值超过 100,000,000 (100秒) 或小于 0，说明是超时无响应时的 (uint64)-1 溢出哨兵值，予以忽略过滤
			if val >= 100000000 || val < 0 {
				continue
			}
			// 正常微秒 (us) 转换为毫秒 (ms)
			if val > 100 {
				val = val / 1000.0
			}
		} else if (metric == "traffic" || metric == "traffic_in" || metric == "traffic_out" || metric == "te_tunnel" || metric == "vpn_slice") && val > 1000 {
			// 字节速率换算为兆比特每秒 Mbps: bytes * 8 / 1,000,000
			val = (val * 8) / 1000000.0
		}
		val = math.Round(val*100) / 100
		normalizedPoints = append(normalizedPoints, provider.MetricDataPoint{
			Time:  p.Time,
			Value: val,
		})
	}

	var maxVal float64 = 0
	var sum float64 = 0
	for _, p := range normalizedPoints {
		if p.Value > maxVal {
			maxVal = p.Value
		}
		sum += p.Value
	}

	var avg float64 = 0
	var latest float64 = 0
	if len(normalizedPoints) > 0 {
		avg = math.Round((sum/float64(len(normalizedPoints)))*10) / 10
		latest = math.Round(normalizedPoints[len(normalizedPoints)-1].Value*10) / 10
	}

	return MetricQueryResponse{
		Target:  target,
		Metric:  metric,
		Unit:    unit,
		Source:  source,
		Latest:  latest,
		Peak:    math.Round(maxVal*10) / 10,
		Average: avg,
		Series:  normalizedPoints,
	}
}

// generateMockSeries 生成贴合网络波动特征的拟真序列
func generateMockSeries(target, metric, timeRange string) []provider.MetricDataPoint {
	duration := 1 * time.Hour
	switch timeRange {
	case "15m":
		duration = 15 * time.Minute
	case "6h":
		duration = 6 * time.Hour
	case "24h":
		duration = 24 * time.Hour
	}

	// 稳定种子的随机源，使同一设备在同一时刻的曲线连续平滑
	h := 0
	for _, ch := range target + metric {
		h += int(ch)
	}
	r := rand.New(rand.NewSource(int64(h + int(time.Now().Unix()/60))))

	baseVal := 35.0
	variance := 15.0
	if metric == "memory" {
		baseVal = 62.0
		variance = 6.0
	} else if metric == "traffic" {
		baseVal = 240.0
		variance = 80.0
	} else if metric == "loss" {
		baseVal = 0.2
		variance = 0.5
	} else if metric == "temp" {
		baseVal = 48.0
		variance = 3.0
	}

	// 生成 20~30 个点
	numPoints := 24
	step := duration / time.Duration(numPoints)
	startTime := time.Now().Add(-duration)

	points := make([]provider.MetricDataPoint, numPoints)
	current := baseVal

	for i := 0; i < numPoints; i++ {
		t := startTime.Add(time.Duration(i) * step)
		// 随机游走 + 均值回归
		delta := (r.Float64() - 0.48) * (variance * 0.4)
		current += delta
		// 回归向 baseVal
		current = current*0.85 + (baseVal+(r.Float64()-0.5)*variance)*0.15
		if metric == "cpu" || metric == "memory" {
			current = math.Max(10.0, math.Min(98.0, current))
		} else if metric == "loss" {
			current = math.Max(0.0, math.Min(12.0, current))
		}

		// 在倒数第 4~5 个点偶尔模拟一次小尖刺 (真实运维故障场景)
		if i == numPoints-5 && (metric == "cpu" || metric == "traffic") {
			current += variance * 1.5
		}

		points[i] = provider.MetricDataPoint{
			Time:  t.Truncate(time.Minute),
			Value: math.Round(current*10) / 10,
		}
	}

	return points
}
