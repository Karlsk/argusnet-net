# 验证指南

使用隔离库、模拟凭据和测试控制器，不操作生产设备。根目录准备 Go 1.26.1、golangci-lint、swag、Node 和 web/node_modules，确认 internal/webfs/dist 存在。集成环境另需 Docker、PG17 和隔离 Neo4j。

## 命令

~~~sh
gofmt -l .
PATH="$(go env GOPATH)/bin:$PATH" make swagger
go vet ./...
go build ./... && go test -race ./...
go build ./... && go test -race ./internal/repository/... ./internal/service/... ./internal/api/handlers/...
go test -race -cover ./internal/{graph,service,repository,api,api/handlers,api/response,connector/controller}
PATH="$(go env GOPATH)/bin:$PATH" golangci-lint run --timeout=5m
go test -count=1 -v -tags=integration ./internal/repository/... ./internal/graph/...
grep -rn 'MATCH (' internal/ --exclude='*_test.go'
(cd web && npm run lint && npm run build)
~~~

格式零输出，构建、测试无失败，lint 无新增告警，业务层 Cypher 命中仅限 internal/graph/neo4j.go。确认关键集成用例实际执行，跳过不算通过。覆盖要求见 [plan.md](plan.md)。用项目现有启动方式在隔离环境分别配置 GRAPH_DRIVER=pg_memory、GRAPH_DRIVER=neo4j，启动 go run ./cmd/server 并以测试用户登录。

## 验收路径

1. 在隔离 PG 测试中确认 23 → 24 → 23 → 24，检查唯一约束、索引和默认值。单独运行 TestPGMemoryGraph_Integration，仍应先 21 → 20 → 21 再到最新。
2. 在 /cmdb/devices 添加 CE-01、ce01、192.0.2.1，选择 Firewall，绑定模拟凭据。立即查询 device:CE-01。更名后 URI 不变。无控制器全量同步后仍可查。
3. 引入 PE-01、PE-02 两台模拟控制器设备。控制器 PE-01 直接绑定已有凭据，检查人工记录数不变。再次同步验证人工绑定未变，解绑后再同步允许首次自动补绑。再轮换自动凭据，核对保留人工 updated_by 时后续跳过的既有行为。检查标签、责任人、机房不丢失，响应和日志无秘密。
4. 为 PE-02 显式覆盖建立同 UID 人工记录，仅锁管理地址，改变控制器地址和状态后同步，恰有三台，地址保留人工值，状态更新。删除人工记录，PE-02 与扩展保留。删除 CE-01 后节点消失，凭据及审计仍可查。
5. 下载标准模板，填五条不同标识的记录，在第二和第四条填非法地址。分别用 BOM CSV、JSON 预检，按实际文件行号核对两条错误，比较台账、侧表和图均不变。修正后提交新增五条，重传未开启覆盖时得到 409065。验证 2000/2001、批内重复、未登录、失败重试。
6. 在两驱动上用测试屏障延迟采集，并执行增量、恢复或手工更新。核对并发读可用，最终图保留后写结果。分别注入采集、台账、组装、清理、节点和边写入错误，比较旧图和另一逻辑库，检查没有失败快照或锁泄漏。强制一次手工图写失败，检查台账与扩展回滚并返回失败。

## 已确认的 Q7、Q8

internal/connector/controller/controller.go 上报 VPN、ISIS、BGP 等部分采集失败，禁止发布残图，Connector 接口不变。纯人工删除在台账事务中清除 device_ext_attrs 及绑定，保留 ssh_credentials 与审计，双源保留扩展。验证子采集失败及同 UID 重建不会继承旧绑定。
