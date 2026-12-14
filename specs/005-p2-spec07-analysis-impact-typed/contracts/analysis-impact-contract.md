# Frozen Contract: AnalysisService & ImpactEngine (`P2_spec_07`, PR `V1-2C`)

## 1. Go Exported Interfaces & Signatures (Zero Breaking Change)

### `internal/service` (`AnalysisService`)

```go
func (s *AnalysisService) QueryTopology(ctx context.Context, label string, limit int) (*TopologyResult, error)
func (s *AnalysisService) QueryTopologyWithSnapshot(ctx context.Context, snapshotName, label string, limit int) (*TopologyResult, error)
func (s *AnalysisService) QueryTopologyPaged(ctx context.Context, snapshotName, label string, limit, offset int) (*TopologyResult, error)
func (s *AnalysisService) EvaluateBlastRadius(ctx context.Context, snapshotName, nodeURI string, depth int) (*engine.ImpactResult, error)
```

### `internal/engine` (`ImpactEngine`)

```go
var ErrNodeNotFound = errors.New("engine: source node not found")

func NewImpactEngine(gdbs ...graph.GraphDB) *ImpactEngine
func (e *ImpactEngine) Analyze(ctx context.Context, nodeURI string, depth int) (*ImpactResult, error)
func (e *ImpactEngine) AnalyzeWithDB(ctx context.Context, dbName, nodeURI string, depth int) (*ImpactResult, error)
```

## 2. HTTP & MCP Compatibility

- `GET /api/v1/topology` & MCP `query_topology`：入参/出参 JSON 结构 100% 保持不变。
- `GET /api/v1/topology/blast-radius` & MCP `evaluate_blast_radius`：入参/出参 JSON 结构 100% 保持不变。

## 3. Error Semantics

| 场景 | 返回错误 | 上层 HTTP 映射（保持既有） |
|------|----------|--------------------------|
| 非法 Label（含空格/符号等非 `[A-Za-z0-9_]`） | `fmt.Errorf("invalid entity label %q: ...", label)` | `400` 参数错误 |
| `ListNodes` 失败 | `fmt.Errorf("query topology: %w", err)` | `500` |
| `GetNeighbors` 失败 | `fmt.Errorf("query topology neighbors for %s: %w", node.URI, err)` | `500` |
| 源节点不存在 | `fmt.Errorf("%w: %q in db %q", ErrNodeNotFound, nodeURI, dbName)` | `404` / `404001` (`response.CodeNotFound`) |
| `nodeURI` 为空 | `errors.New("engine: node URI must not be empty")` | `400` |
| `e.gdb == nil` | `errors.New("engine: graph db not configured")` | `500` |
| `ctx` 已取消 | `ctx.Err()` | 上下文取消 |

## 4. Zero-Cypher Global Static Gate

```bash
grep -rnE 'MATCH[[:space:]]|gdb\.Query\(|\.graph\.Query\(' internal/ --exclude='*_test.go'
```

验收要求：**仅**命中 `internal/graph/neo4j.go`。
