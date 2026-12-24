package service

// DefaultTopologyLimit 是拓扑查询未给出 limit（或给出的值不大于 0）时返回的节点数。
const DefaultTopologyLimit = 100

// MaxTopologyLimit 是拓扑查询单次返回节点数的上限，超过它的请求按它截断。
// 上限只加在服务层：Batfish 导出靠 limit 0（不限）取全量，驱动层不设上限。
const MaxTopologyLimit = 2000

// clampTopologyLimit 把 limit 收敛到 [1, MaxTopologyLimit]：不大于 0 取默认值，超过上限按上限，其余原样返回。
func clampTopologyLimit(limit int) int {
	switch {
	case limit <= 0:
		return DefaultTopologyLimit
	case limit > MaxTopologyLimit:
		return MaxTopologyLimit
	default:
		return limit
	}
}
