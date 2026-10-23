package provider

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var (
	// ErrInfluxUnreachable 无法连接 InfluxDB 服务
	ErrInfluxUnreachable = errors.New("influxdb service unreachable")
	// ErrInfluxAuthFailed 认证鉴权失败 (Token 或用户名密码错误)
	ErrInfluxAuthFailed = errors.New("influxdb authentication failed")
	// ErrInfluxNotFound 目标数据库或 Bucket 未找到
	ErrInfluxNotFound = errors.New("influxdb database/bucket not found")
)

// InfluxPingResult 拨测与连通性检查结果
type InfluxPingResult struct {
	Connected       bool   `json:"connected"`
	MajorVersion    string `json:"major_version"`    // "v1" | "v2"
	ServerVersion   string `json:"server_version"`   // 服务端真实版本号，例如 "1.8.10" 或 "2.7.5"
	TargetNamespace string `json:"target_namespace"` // 校验通过的目标库名或 Bucket
	Message         string `json:"message"`
}

// InfluxClient 针对 InfluxDB 1.x 和 2.x 的通用轻量客户端
type InfluxClient struct {
	cfg        InfluxDBConfig
	httpClient *http.Client
	baseURL    string
}

// NewInfluxClient 创建 InfluxDB 客户端实例
func NewInfluxClient(cfg InfluxDBConfig) (*InfluxClient, error) {
	u := strings.TrimSpace(cfg.URL)
	if u == "" {
		return nil, errors.New("influxdb url cannot be empty")
	}
	u = strings.TrimRight(u, "/")
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		u = "http://" + u
	}

	timeout := 5 * time.Second
	if cfg.TimeoutSeconds > 0 {
		timeout = time.Duration(cfg.TimeoutSeconds) * time.Second
	}

	return &InfluxClient{
		cfg:     cfg,
		baseURL: u,
		httpClient: &http.Client{
			Timeout: timeout,
		},
	}, nil
}

// Ping 对 InfluxDB 进行深度连通性拨测，同时适配 1.x 与 2.x API
func (c *InfluxClient) Ping(ctx context.Context) (*InfluxPingResult, error) {
	mode := strings.ToLower(strings.TrimSpace(c.cfg.Version))
	if mode == "" || mode == "auto" {
		// 自动判断版本策略：
		// 1. 如果填了 Token 或 Org，优先按 v2 拨测
		if c.cfg.Token != "" || c.cfg.Org != "" {
			mode = "v2"
		} else if c.cfg.Database != "" || c.cfg.Username != "" {
			mode = "v1"
		} else {
			// 未填特征字段时通过 /health 与 /ping 探测
			mode = c.detectVersion(ctx)
		}
	}

	if mode == "v2" {
		return c.pingV2(ctx)
	}
	return c.pingV1(ctx)
}

// detectVersion 探测目标 InfluxDB 大版本
func (c *InfluxClient) detectVersion(ctx context.Context) string {
	// 尝试 v2 的 /health
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/health", nil)
	resp, err := c.httpClient.Do(req)
	if err == nil {
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			return "v2"
		}
	}

	// 否则默认按 v1
	return "v1"
}

// pingV1 针对 InfluxDB 1.x 版本的连通性探测
func (c *InfluxClient) pingV1(ctx context.Context) (*InfluxPingResult, error) {
	// 1. 发起 GET /ping 基础心跳
	pingURL := c.baseURL + "/ping"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pingURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build ping request: %w", err)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInfluxUnreachable, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: status code %d", ErrInfluxUnreachable, resp.StatusCode)
	}

	version := resp.Header.Get("X-Influxdb-Version")
	if version == "" {
		version = "1.x"
	}

	targetDB := strings.TrimSpace(c.cfg.Database)
	result := &InfluxPingResult{
		Connected:       true,
		MajorVersion:    "v1",
		ServerVersion:   version,
		TargetNamespace: targetDB,
		Message:         fmt.Sprintf("InfluxDB 1.x 服务在线 (版本: %s)", version),
	}

	// 2. 如果配置了目标 Database，做一次轻量 InfluxQL 查询验证数据库与鉴权
	if targetDB != "" {
		q := "SHOW MEASUREMENTS LIMIT 1"
		queryURL := fmt.Sprintf("%s/query?db=%s&q=%s", c.baseURL, url.QueryEscape(targetDB), url.QueryEscape(q))
		qReq, err := http.NewRequestWithContext(ctx, http.MethodGet, queryURL, nil)
		if err == nil {
			if c.cfg.Username != "" || c.cfg.Password != "" {
				qReq.SetBasicAuth(c.cfg.Username, c.cfg.Password)
			}
			qResp, qErr := c.httpClient.Do(qReq)
			if qErr == nil {
				defer qResp.Body.Close()
				if qResp.StatusCode == http.StatusUnauthorized || qResp.StatusCode == http.StatusForbidden {
					return nil, fmt.Errorf("%w: 1.x 用户名或密码错误", ErrInfluxAuthFailed)
				}
				if qResp.StatusCode == http.StatusNotFound {
					return nil, fmt.Errorf("%w: 数据库 [%s] 不存在", ErrInfluxNotFound, targetDB)
				}
				if qResp.StatusCode == http.StatusOK {
					result.Message = fmt.Sprintf("InfluxDB 1.x 服务正常 (版本: %s)，数据库 [%s] 校验通过", version, targetDB)
				}
			}
		}
	}

	return result, nil
}

// pingV2 针对 InfluxDB 2.x 版本的连通性探测
func (c *InfluxClient) pingV2(ctx context.Context) (*InfluxPingResult, error) {
	// 1. 发起 GET /health 探活
	healthURL := c.baseURL + "/health"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build health request: %w", err)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		// 回退尝试 /ping (2.x 也兼容 /ping 端点)
		pingReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/ping", nil)
		if pingResp, pingErr := c.httpClient.Do(pingReq); pingErr == nil {
			_ = pingResp.Body.Close()
		} else {
			return nil, fmt.Errorf("%w: %v", ErrInfluxUnreachable, err)
		}
	} else {
		defer resp.Body.Close()
	}

	// 2. 如果配置了 Token，进行 2.x API 鉴权与 Bucket 检查
	token := strings.TrimSpace(c.cfg.Token)
	bucket := strings.TrimSpace(c.cfg.Bucket)
	org := strings.TrimSpace(c.cfg.Org)

	result := &InfluxPingResult{
		Connected:       true,
		MajorVersion:    "v2",
		ServerVersion:   "2.x",
		TargetNamespace: bucket,
		Message:         "InfluxDB 2.x 服务在线",
	}

	if token != "" {
		// 校验 Token 鉴权以及 Bucket 是否存在
		bucketURL := c.baseURL + "/api/v2/buckets"
		if bucket != "" {
			bucketURL += "?name=" + url.QueryEscape(bucket)
		}
		if org != "" {
			sep := "?"
			if strings.Contains(bucketURL, "?") {
				sep = "&"
			}
			bucketURL += sep + "org=" + url.QueryEscape(org)
		}

		bReq, err := http.NewRequestWithContext(ctx, http.MethodGet, bucketURL, nil)
		if err != nil {
			return nil, fmt.Errorf("build bucket check request: %w", err)
		}
		bReq.Header.Set("Authorization", "Token "+token)

		bResp, bErr := c.httpClient.Do(bReq)
		if bErr != nil {
			return nil, fmt.Errorf("verify 2.x token/bucket failed: %w", bErr)
		}
		defer bResp.Body.Close()

		if bResp.StatusCode == http.StatusUnauthorized || bResp.StatusCode == http.StatusForbidden {
			return nil, fmt.Errorf("%w: 2.x API Token 无效或权限不足", ErrInfluxAuthFailed)
		}

		if bResp.StatusCode == http.StatusOK {
			// 解析看 Bucket 是否存在
			type bucketsResp struct {
				Buckets []struct {
					Name string `json:"name"`
				} `json:"buckets"`
			}
			var bData bucketsResp
			bodyBytes, _ := io.ReadAll(bResp.Body)
			_ = json.Unmarshal(bodyBytes, &bData)

			if bucket != "" {
				found := false
				for _, b := range bData.Buckets {
					if b.Name == bucket {
						found = true
						break
					}
				}
				if !found && len(bData.Buckets) == 0 {
					return nil, fmt.Errorf("%w: 存储桶 Bucket [%s] 在 Org [%s] 下不存在", ErrInfluxNotFound, bucket, org)
				}
				result.Message = fmt.Sprintf("InfluxDB 2.x 鉴权成功，Bucket [%s] 校验通过", bucket)
			} else {
				result.Message = "InfluxDB 2.x Token 鉴权成功"
			}
		}
	}

	return result, nil
}

// BasicAuthHeader 生成标准 HTTP Basic 认证头
func BasicAuthHeader(username, password string) string {
	auth := username + ":" + password
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(auth))
}

// MetricDataPoint 单个时序指标采样点
type MetricDataPoint struct {
	Time  time.Time `json:"time"`
	Value float64   `json:"value"`
}

// QueryMetricSeries 从 InfluxDB 查询特定网络实体的时序指标序列（支持 1.x InfluxQL 与 2.x 兼容查询）
func (c *InfluxClient) QueryMetricSeries(
	ctx context.Context,
	measurement string,
	field string,
	targetTag string,
	targetVal string,
	timeRange string,
) ([]MetricDataPoint, error) {
	if timeRange == "" {
		timeRange = "1h"
	}
	if field == "" {
		field = "value"
	}

	// 针对 InfluxDB 1.x 构造 InfluxQL
	db := strings.TrimSpace(c.cfg.Database)
	if db == "" {
		db = strings.TrimSpace(c.cfg.Bucket)
	}

	whereClause := fmt.Sprintf("time > now() - %s", timeRange)
	if targetVal != "" {
		conditions := []string{
			fmt.Sprintf("\"host\" = '%s'", targetVal),
			fmt.Sprintf("\"host\" =~ /(?i)%s/", targetVal),
			fmt.Sprintf("\"ip\" = '%s'", targetVal),
			fmt.Sprintf("\"routername\" = '%s'", targetVal),
			fmt.Sprintf("\"routername\" =~ /(?i)%s/", targetVal),
			fmt.Sprintf("\"hn1\" = '%s'", targetVal),
			fmt.Sprintf("\"hn2\" = '%s'", targetVal),
			fmt.Sprintf("\"pe_name\" = '%s'", targetVal),
			fmt.Sprintf("\"linkId\" =~ /(?i)%s/", targetVal),
			fmt.Sprintf("\"name\" = '%s'", targetVal),
			fmt.Sprintf("\"name\" =~ /(?i)%s/", targetVal),
		}
		if targetTag != "" {
			conditions = append(conditions, fmt.Sprintf("\"%s\" = '%s'", targetTag, targetVal))
			conditions = append(conditions, fmt.Sprintf("\"%s\" =~ /(?i)%s/", targetTag, targetVal))
		}
		whereClause += fmt.Sprintf(" AND (%s)", strings.Join(conditions, " OR "))
	}

	// 针对时延类探测指标（TWAMP 延时、RTT），过滤掉设备超时时写入的无符号溢出哨兵值 (uint64)-1 (如 18446744073709552000)
	if measurement == "telemetry_twamp" && field == "twoWayAvgDelay" {
		whereClause += " AND \"twoWayAvgDelay\" < 100000000"
	}

	q := fmt.Sprintf("SELECT mean(\"%s\") AS val FROM \"%s\" WHERE %s GROUP BY time(1m) fill(null) ORDER BY time ASC",
		field, measurement, whereClause)

	queryURL := fmt.Sprintf("%s/query?db=%s&q=%s", c.baseURL, url.QueryEscape(db), url.QueryEscape(q))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, queryURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build query request: %w", err)
	}

	if c.cfg.Token != "" {
		req.Header.Set("Authorization", "Token "+c.cfg.Token)
	} else if c.cfg.Username != "" || c.cfg.Password != "" {
		req.SetBasicAuth(c.cfg.Username, c.cfg.Password)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("execute influxdb query: %w", err)
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read influxdb response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		slog.Warn("influxdb query http error", "status", resp.StatusCode, "body", string(bodyBytes), "q", q)
		return nil, fmt.Errorf("influxdb query returned status %d: %s", resp.StatusCode, string(bodyBytes))
	}

	type influxResponse struct {
		Results []struct {
			StatementID int    `json:"statement_id"`
			Error       string `json:"error,omitempty"`
			Series      []struct {
				Name    string          `json:"name"`
				Columns []string        `json:"columns"`
				Values  [][]interface{} `json:"values"`
			} `json:"series"`
		} `json:"results"`
	}

	var raw influxResponse
	if err := json.Unmarshal(bodyBytes, &raw); err != nil {
		slog.Error("failed to decode influxdb response", "error", err, "raw_body", string(bodyBytes))
		return nil, fmt.Errorf("decode query response: %w", err)
	}

	// 检查 InfluxDB 内部是否有错误 (例如: "field not found: usage" 或语法错误)
	for _, res := range raw.Results {
		if res.Error != "" {
			slog.Warn("influxdb returned query error in body", "error", res.Error, "q", q)
			return nil, fmt.Errorf("influxdb query error: %s", res.Error)
		}
	}

	var points []MetricDataPoint
	for _, res := range raw.Results {
		for _, s := range res.Series {
			timeIdx := -1
			valIdx := -1
			for idx, col := range s.Columns {
				switch col {
				case "time":
					timeIdx = idx
				case "val", "value", field:
					valIdx = idx
				}
			}
			if timeIdx == -1 || valIdx == -1 {
				continue
			}

			for _, row := range s.Values {
				if len(row) <= timeIdx || len(row) <= valIdx {
					continue
				}
				timeStr, _ := row[timeIdx].(string)
				t, parseErr := time.Parse(time.RFC3339, timeStr)
				if parseErr != nil {
					continue
				}

				var v float64
				switch num := row[valIdx].(type) {
				case float64:
					v = num
				case int64:
					v = float64(num)
				case json.Number:
					v, _ = num.Float64()
				default:
					continue // null 或无法转换的值跳过
				}

				points = append(points, MetricDataPoint{
					Time:  t,
					Value: v,
				})
			}
		}
	}

	slog.Info("influxdb metric query completed",
		"measurement", measurement,
		"target_tag", targetTag,
		"target_val", targetVal,
		"points", len(points),
		"influxql", q,
	)

	return points, nil
}
