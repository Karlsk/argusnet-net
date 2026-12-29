package service

import (
	"testing"

	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/provider"
)

// 本文件钉住 Kafka 数据源拓扑消息的线格式。线格式与 Webhook、事件总线共用同一个结构（events.SyncEvent），
// 字段名是 action、entity_type、connector、data、uris、relations。
// 此前消息直接解到没有 JSON 标签的 service.SyncEvent 上，线上的 entity_type 落不到字段里：
// update 消息里的资源因类型为空全被跳过，位移照常提交，数据源状态还是 HEALTHY——更新悄悄丢了，哪里都不报错。

// kafkaTopoUpdatePayload 是一条新增设备的拓扑事件，按线格式书写。
const kafkaTopoUpdatePayload = `{"action":"update","entity_type":"Device","connector":"mock",` +
	`"data":[{"serial_number":"SN001","hostname":"router-01","mgmt_ip":"10.0.0.1","status":"Up"}]}`

// TestProviderConsumeClaim_TopologyWireFieldsReachGraph 验证三种拓扑消息按线格式发来时，
// 线上的字段都原样到达图：资源带上 entity_type 对应的标签，删除的 URI 列表和关系的端点、属性不变。
func TestProviderConsumeClaim_TopologyWireFieldsReachGraph(t *testing.T) {
	cases := []struct {
		name    string
		payload string
		check   func(t *testing.T, gdb *mockGraphDB)
	}{
		{
			name:    "update",
			payload: kafkaTopoUpdatePayload,
			check: func(t *testing.T, gdb *mockGraphDB) {
				require.Len(t, gdb.upsertNodes, 1, "the data rows must reach the graph")
				node := gdb.upsertNodes[0]
				require.Equal(t, []string{"Resource", "Device"}, node.Labels, "labels come from entity_type")
				require.Equal(t, "device:SN001", node.URI)
				require.Equal(t, "router-01", node.Props["hostname"])
				require.Equal(t, "10.0.0.1", node.Props["management_ip"], "data goes through the ontology field mapping")
			},
		},
		{
			name:    "delete",
			payload: `{"action":"delete","entity_type":"Device","uris":["device:SN001","device:SN002"]}`,
			check: func(t *testing.T, gdb *mockGraphDB) {
				require.Equal(t, [][]string{{"device:SN001", "device:SN002"}}, gdb.deleteByURIsCalls)
			},
		},
		{
			name: "delete_relation",
			payload: `{"action":"delete_relation","relations":[{"type":"HAS_INTERFACE","from":"device:SN001","to":"iface:GE1",` +
				`"props":{"bandwidth":10000}}]}`,
			check: func(t *testing.T, gdb *mockGraphDB) {
				want := []assembler.Relation{{
					Type: "HAS_INTERFACE", From: "device:SN001", To: "iface:GE1",
					Props: map[string]any{"bandwidth": float64(10000)},
				}}
				require.Equal(t, [][]assembler.Relation{want}, gdb.deleteRelationsCalls)
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gdb := &mockGraphDB{}
			f := newKafkaFixture(t, provider.CategoryTopology, gdb)

			session, err := f.deliver(t, t.Context(), kafkaMessage(1, tc.payload))

			require.NoError(t, err)
			require.Equal(t, []int64{1}, session.marked)
			writes := len(gdb.upsertNodes) + len(gdb.upsertRels) + len(gdb.deleteByURIsCalls) + len(gdb.deleteRelationsCalls)
			require.Equal(t, 1, writes, "a topology event must cause exactly one graph write")
			tc.check(t, gdb)
		})
	}
}
