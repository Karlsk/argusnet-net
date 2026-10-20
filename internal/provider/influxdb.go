package provider

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
