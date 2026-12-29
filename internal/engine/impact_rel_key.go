package engine

// affectedRelKey 返回受影响关系在去重表里的键，由类型、起点、终点三段组成。
// 广度优先遍历沿图边走到 VPN，与隧道被命中后补记 TUNNEL_FOR，登记的是同一条关系；
// 两处必须用同一个键，结果里才不会出现重复的 affected_rels。
// 已知局限：关系类型名自己带冒号时，类型与起点分不开；本体里的类型名都是不带冒号的标识符。
func affectedRelKey(rel AffectedRel) string {
	return rel.Type + ":" + rel.From + "->" + rel.To
}
