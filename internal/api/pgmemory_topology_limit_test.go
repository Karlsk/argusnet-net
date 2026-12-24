package api

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/service"
)

// 07-4：limit 上限在完整路由链上的回归。图里放上限还多的设备，确认默认库、带 offset、带 snapshot 三种查法
// 都被服务层截到上限，上限之后的数据仍能翻页取到，超大 limit 配 offset 不再让请求 panic。

// bulkDevices 往 default 图里一次性写入 n 台设备，URI 为 device:SN00001 起；写法与手工设备写图相同，持图写锁。
func (e *chainEnv) bulkDevices(t *testing.T, n int) {
	t.Helper()
	nodes := make([]assembler.Node, n)
	for i := range nodes {
		serial := fmt.Sprintf("SN%05d", i+1)
		nodes[i] = assembler.Node{
			Labels: []string{"Resource", "Device"},
			URI:    "device:" + serial,
			Props:  map[string]any{"serial_number": serial, "hostname": "Router_" + serial},
		}
	}
	unlock := e.holdWrite(t)
	defer unlock()
	require.NoError(t, e.gdb.BulkCreate(context.Background(), "default", nodes, nil))
}

func TestPGMemoryTopologyLimit_CapOnRoutes(t *testing.T) {
	const (
		total    = service.MaxTopologyLimit + 501
		snapName = "limit-snap"
	)
	env := newChainEnv(t)
	env.bulkDevices(t, total)
	env.createSnapshot(t, snapName)

	deviceURI := func(n int) string { return fmt.Sprintf("device:SN%05d", n) }

	t.Run("缺省仍是一页默认条数", func(t *testing.T) {
		page := env.topology(t, "label=Device")
		require.Equal(t, service.DefaultTopologyLimit, page.Count)
		require.Equal(t, deviceURI(1), page.uris()[0])
		require.Equal(t, deviceURI(service.DefaultTopologyLimit), page.uris()[len(page.uris())-1])
	})

	t.Run("超过上限的 limit 被截到上限", func(t *testing.T) {
		page := env.topology(t, "label=Device&limit=999999")
		require.Equal(t, service.MaxTopologyLimit, page.Count)
		require.Len(t, page.uris(), service.MaxTopologyLimit)
		require.Equal(t, deviceURI(1), page.uris()[0])
		require.Equal(t, deviceURI(service.MaxTopologyLimit), page.uris()[len(page.uris())-1])
	})

	t.Run("上限加一同样被截", func(t *testing.T) {
		page := env.topology(t, "label=Device&limit=2001")
		require.Equal(t, service.MaxTopologyLimit, page.Count)
	})

	t.Run("截断不丢数据，从上限处翻页取到剩下的", func(t *testing.T) {
		page := env.topology(t, "label=Device&limit=999999&offset=2000")
		require.Equal(t, total-service.MaxTopologyLimit, page.Count)
		require.Equal(t, deviceURI(service.MaxTopologyLimit+1), page.uris()[0])
		require.Equal(t, deviceURI(total), page.uris()[len(page.uris())-1])
		require.Equal(t, service.MaxTopologyLimit, page.Offset)
	})

	t.Run("解析不出来的 limit 回到默认值", func(t *testing.T) {
		page := env.topology(t, "label=Device&limit=abc&offset=1")
		require.Equal(t, service.DefaultTopologyLimit, page.Count)
		require.Equal(t, deviceURI(2), page.uris()[0])
		require.Equal(t, deviceURI(service.DefaultTopologyLimit+1), page.uris()[len(page.uris())-1])
	})

	t.Run("溢出的 limit 回到默认值", func(t *testing.T) {
		page := env.topology(t, "label=Device&limit=99999999999999999999")
		require.Equal(t, service.DefaultTopologyLimit, page.Count)
	})

	// 修复前这个请求到驱动层时 offset+limit 溢出成负数，切片越界，整条请求以 500 结束。
	t.Run("超大 limit 加 offset 不再 panic", func(t *testing.T) {
		page := env.topology(t, "label=Device&limit=9223372036854775807&offset=1")
		require.Equal(t, service.MaxTopologyLimit, page.Count)
		require.Equal(t, deviceURI(2), page.uris()[0])
	})

	t.Run("快照查询同样受上限约束", func(t *testing.T) {
		page := env.topology(t, "label=Device&snapshot="+snapName+"&limit=999999")
		require.Equal(t, service.MaxTopologyLimit, page.Count)
		require.Equal(t, snapName, page.Snapshot)
		require.Equal(t, deviceURI(1), page.uris()[0])
	})
}
