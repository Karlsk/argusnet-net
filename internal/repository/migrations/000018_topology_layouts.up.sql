-- 000018_topology_layouts.up.sql
-- 全局网络拓扑布局与设备坐标持久化表
CREATE TABLE IF NOT EXISTS topology_layouts (
    view_name   VARCHAR(64) PRIMARY KEY DEFAULT 'default',
    positions   JSONB NOT NULL DEFAULT '{}',
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

COMMENT ON TABLE topology_layouts IS '网络数字孪生全局拓扑空间布局元数据表';
COMMENT ON COLUMN topology_layouts.view_name IS '拓扑视图命名（缺省为 default 全局主拓扑）';
COMMENT ON COLUMN topology_layouts.positions IS '节点空间坐标字典，格式为 { "device:NJ-SCT-R01": {"x": 250, "y": 120}, ... }';
COMMENT ON COLUMN topology_layouts.updated_at IS '最后更新时间戳';
