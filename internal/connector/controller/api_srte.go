// Package controller 实现 Controller Connector 及统一 API 适配层。
// api_srte.go 定义 SR-TE 路径管理相关 API（文档第 3/4 章）。
// 查询类方法已实现，写操作（路径计算/策略创建）仅预留接口骨架。
package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"gitlab.com/pml/network-digital-twin/internal/connector"
)

// ──────────────────────────────
// SR-TE 路径管理（文档第 3/4 章）
// ──────────────────────────────

// FetchSRTEPathDetail 查询单个 SR-TE 隧道策略详情。
// API: GET /api/sr/config/terra-te-svc:te-policy-instance/{id}
// 服务端响应可能为 object 或 array，统一返回第一个元素。
func (c *ControllerClient) FetchSRTEPathDetail(
	ctx context.Context, instanceID string,
) (map[string]any, error) {
	if err := c.ensureToken(ctx); err != nil {
		return nil, fmt.Errorf("fetch srte path detail: %w", err)
	}

	path := fmt.Sprintf(c.apiPaths.SRTEPathDetail+"/%s", url.PathEscape(instanceID))
	resp, err := c.http.Get(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("fetch srte path detail for %s: %w", instanceID, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch srte path detail for %s: status %d", instanceID, resp.StatusCode)
	}

	// 读取原始响应体，兼容 object / array 两种格式
	rawBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read srte path detail response: %w", err)
	}

	// 先尝试 object
	var result map[string]any
	if err := json.Unmarshal(rawBytes, &result); err == nil {
		return result, nil
	}

	// 回退: 尝试 array，取第一个元素
	var arr []map[string]any
	if err := json.Unmarshal(rawBytes, &arr); err == nil {
		if len(arr) > 0 {
			return arr[0], nil
		}
		return map[string]any{}, nil
	}

	return nil, fmt.Errorf("decode srte path detail response: unexpected format")
}

// ComputeSRTEPath 计算 SR-TE 路径（写操作，预留骨架）。
// 注意：此为写操作，V1.2 仅预留接口，实际实现需评估安全影响。
// V2 引入 HTTP API 后再开放写操作。
func (c *ControllerClient) ComputeSRTEPath(
	_ context.Context, _ map[string]any,
) (map[string]any, error) {
	return nil, connector.ErrNotImplemented
}

// CreateSRTEPolicy 创建 SR-TE 策略（写操作，预留骨架）。
// 注意：此为写操作，V1.2 仅预留接口，实际实现需评估安全影响。
// V2 引入 HTTP API 后再开放写操作。
func (c *ControllerClient) CreateSRTEPolicy(
	_ context.Context, _ map[string]any,
) (map[string]any, error) {
	return nil, connector.ErrNotImplemented
}

// FetchTunnelsPaged 分页获取 SR-TE 隧道策略列表，用于提取 SegmentList。
// API: POST /api/sr/config/terra-te-svc:te-policy-instance/ByPage?pageNumber=N&pageSize=N
// 请求体为空 JSON {}，响应为 Spring Boot Page 格式: {content, total_pages, total_elements, ...}
// 返回展平后的所有 tunnel policy 实例。
func (c *ControllerClient) FetchTunnelsPaged(ctx context.Context) ([]map[string]any, error) {
	if err := c.ensureToken(ctx); err != nil {
		return nil, fmt.Errorf("fetch tunnels paged: %w", err)
	}

	var allItems []map[string]any
	pageNum := 1
	pageSize := 50

	for {
		// pageNumber 为 1-based
		path := fmt.Sprintf("%s?pageNumber=%d&pageSize=%d", c.apiPaths.SegmentLists, pageNum, pageSize)
		resp, err := c.http.PostJSON(ctx, path, strings.NewReader("{}"))
		if err != nil {
			return nil, fmt.Errorf("fetch tunnels paged page %d: %w", pageNum, err)
		}

		// Spring Boot Page 响应: content / total_pages / total_elements 与 PagedResult 兼容
		var pageResp PagedResult
		if err := json.NewDecoder(resp.Body).Decode(&pageResp); err != nil {
			resp.Body.Close()
			return nil, fmt.Errorf("decode tunnels paged page %d: %w", pageNum, err)
		}
		resp.Body.Close()

		allItems = append(allItems, pageResp.Content...)

		if pageNum >= pageResp.TotalPages || len(pageResp.Content) == 0 {
			break
		}
		pageNum++
	}

	return allItems, nil
}
