package handlers

import (
	"bytes"
	"context"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

// 本文件是图驱动返回特殊数据形态时的导出样本用例。PGMemoryGraph 不会返回重复或乱序的数据，
// 这些形态由顶替驱动的 stub 构造，输出同样与 testdata/batfish 里的样本比较。

// batfishGoldenDriverCases 覆盖驱动层面的两种数据形态：设备行重复，节点与关系乱序。
func batfishGoldenDriverCases() []batfishGoldenCase {
	r1, r2 := goldenDevice("SN1", "R1"), goldenDevice("SN2", "R2")
	return []batfishGoldenCase{
		{
			// 驱动的设备查询返回重复行时，每台设备只导出一次。
			name: "duplicate_device_rows",
			querier: &stubBatfishGraphQuerier{
				listNodesFn: func(_ context.Context, _ string, _ string, _, _ int) ([]assembler.Node, int, error) {
					return []assembler.Node{r1, r1, r2}, 2, nil
				},
				getFullGraphFn: func(_ context.Context, _ string) (*assembler.GraphModel, error) {
					return &assembler.GraphModel{}, nil
				},
			},
		},
		goldenUnsortedCase(),
	}
}

// goldenUnsortedCase 的驱动返回乱序的节点与关系：Link 的先后按 Link URI 排，每条边的两端按接口 URI 排，
// 都不沿用驱动的返回顺序。
func goldenUnsortedCase() batfishGoldenCase {
	devices := []assembler.Node{goldenDevice("SN1", "R1"), goldenDevice("SN2", "R2"), goldenDevice("SN3", "R3")}
	return batfishGoldenCase{
		name: "unsorted_driver_rows",
		querier: &stubBatfishGraphQuerier{
			listNodesFn: func(_ context.Context, _ string, _ string, _, _ int) ([]assembler.Node, int, error) {
				return devices, len(devices), nil
			},
			getFullGraphFn: func(_ context.Context, _ string) (*assembler.GraphModel, error) {
				return goldenUnsortedModel(), nil
			},
		},
	}
}

// goldenUnsortedModel 是一份故意乱序的图模型：Link 节点夹在接口节点中间，每条 Link 的关系先写
// 接口 URI 在后的那个端点，Link 的出现顺序也与 URI 顺序相反。
func goldenUnsortedModel() *assembler.GraphModel {
	return &assembler.GraphModel{
		Nodes: []assembler.Node{
			goldenIface("iface:SN3_GE0_1", "SN3", "GE0/1"),
			goldenLinkNode("link:L2", nil),
			goldenIface("iface:SN2_GE0_2", "SN2", "GE0/2"),
			goldenLinkNode("link:L1", nil),
			goldenIface("iface:SN1_GE0_3", "SN1", "GE0/3"),
			goldenIface("iface:SN1_GE0_1", "SN1", "GE0/1"),
		},
		Relations: []assembler.Relation{
			{Type: "ENDPOINT", From: "link:L2", To: "iface:SN3_GE0_1"},
			{Type: "ENDPOINT", From: "link:L2", To: "iface:SN1_GE0_3"},
			{Type: "ENDPOINT", From: "link:L1", To: "iface:SN2_GE0_2"},
			{Type: "ENDPOINT", From: "link:L1", To: "iface:SN1_GE0_1"},
		},
	}
}

// goldenRepeatExports 是重复导出的次数。两条链路的先后取自 map 遍历时，单次导出有 1/2 的概率
// 碰巧与样本一致，20 次都一致的概率可以忽略。
const goldenRepeatExports = 20

// TestBatfishExportHandler_Deterministic 同一份图重复导出，ZIP 逐字节相同。样本用例只导出一次，
// 输出顺序取自 map 遍历的回归有可能那一次碰巧对上，多导出几次才能排除。
func TestBatfishExportHandler_Deterministic(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var first []byte
	for i := range goldenRepeatExports {
		w, _ := exportBatfishGolden(t, goldenUnsortedCase())
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		if i == 0 {
			first = w.Body.Bytes()
			continue
		}
		require.True(t, bytes.Equal(first, w.Body.Bytes()), "第 %d 次导出与第 1 次的字节不同", i+1)
	}
}
