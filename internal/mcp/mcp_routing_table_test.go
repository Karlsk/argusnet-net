package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"gitlab.com/pml/network-digital-twin/internal/bastion"
	"gitlab.com/pml/network-digital-twin/internal/config"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

// toolResultText 拼出工具结果里的全部文本内容。
func toolResultText(res *mcpsdk.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcpsdk.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

// TestRunHuaweiReadonlyCLI_UnfilteredRoutingTableBlocked 覆盖审计项 02-1 在 MCP 入口的表现：
// 工具描述与 command 参数说明提示路由表全表会被拦截；无过滤的全表命令经真实网关返回带提示的错误，
// 带查询参数或管道过滤的命令通过白名单。
func TestRunHuaweiReadonlyCLI_UnfilteredRoutingTableBlocked(t *testing.T) {
	ctx := context.Background()

	// 真实网关 + 内存仓储：白名单拦截发生在建连之前，不需要凭据与拨号器
	gw := bastion.NewGateway(repository.NewMemBastionRepository(), nil, config.BastionConfig{}, nil, nil)
	t.Cleanup(func() { _ = gw.Close() })
	cs := newTestServer(t, &toolHandlers{bastionGW: gw})

	// 1. 工具描述与入参说明都带提示（与 internal/api/handlers/mcp.go 的元数据清单双端同步）
	listRes, err := cs.ListTools(ctx, &mcpsdk.ListToolsParams{})
	if err != nil {
		t.Fatalf("ListTools() error = %v", err)
	}
	var tool *mcpsdk.Tool
	for _, listed := range listRes.Tools {
		if listed.Name == "run_huawei_readonly_cli" {
			tool = listed
		}
	}
	if tool == nil {
		t.Fatal("run_huawei_readonly_cli is not registered")
	}
	schema, err := json.Marshal(tool.InputSchema)
	if err != nil {
		t.Fatalf("marshal input schema: %v", err)
	}
	for name, text := range map[string]string{
		"tool description": tool.Description,
		"input schema":     string(schema),
	} {
		for _, want := range []string{"routing-table", "| include"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s does not mention %q", name, want)
			}
		}
	}

	call := func(command string) string {
		t.Helper()
		res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{
			Name:      "run_huawei_readonly_cli",
			Arguments: map[string]any{"device_uid": "device:NJ-R01", "command": command},
		})
		if err != nil {
			t.Fatalf("CallTool(%q) error = %v", command, err)
		}
		if !res.IsError {
			t.Fatalf("CallTool(%q) must fail: this case has no ssh credential bound", command)
		}
		return toolResultText(res)
	}

	// 2. 全表命令：被白名单拦截，错误信息带缩小范围的提示
	if text := call("display bgp vpnv4 all routing-table"); !strings.Contains(text, "unfiltered routing-table") || !strings.Contains(text, "| include") {
		t.Errorf("blocked result does not carry the hint: %q", text)
	}

	// 3. 带查询参数或管道过滤：通过白名单，止于凭据缺失
	for _, cmd := range []string{
		"display ip routing-table 10.1.0.0/24",
		`display ip routing-table | include 10\.1\.`,
	} {
		if text := call(cmd); strings.Contains(text, "command blocked by readonly whitelist") {
			t.Errorf("CallTool(%q) was blocked by the whitelist: %q", cmd, text)
		}
	}
}
