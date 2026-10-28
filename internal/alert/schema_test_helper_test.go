package alert_test

import (
	"testing"

	"gitlab.com/pml/network-digital-twin/internal/schema"
)

// schemaRegistryForTest 是测试专用的 SchemaRegistry 包装，
// 实现了 alert.AlertNormalizer 所需的接口（即 schema.SchemaRegistry）。
type schemaRegistryForTest struct {
	schema.SchemaRegistry
}

// newSchemaRegistryForTest 从指定 ontology 目录加载 SchemaRegistry，测试失败则 t.Fatal。
func newSchemaRegistryForTest(t *testing.T, ontologyDir string) *schemaRegistryForTest {
	t.Helper()
	reg := schema.NewSchemaRegistry()
	if err := reg.Load(ontologyDir); err != nil {
		t.Fatalf("failed to load ontology from %s: %v", ontologyDir, err)
	}
	return &schemaRegistryForTest{SchemaRegistry: reg}
}
