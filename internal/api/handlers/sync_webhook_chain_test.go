package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/connector"
	"gitlab.com/pml/network-digital-twin/internal/events"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/normalizer"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/schema"
	"gitlab.com/pml/network-digital-twin/internal/service"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
)

// HTTP 入队后等消费者处理完，核实关系实际删除、坏行可见且后续事件仍能执行。
func TestWebhookToMemoryGraph(t *testing.T) {
	reg := schema.NewSchemaRegistry()
	require.NoError(t, reg.Load(filepath.Join("..", "..", "..", "ontology")))
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		db, err := graph.NewPGMemoryGraph(ctx, nil, 0)
		require.NoError(t, err)
		defer db.Close()
		nodes := []assembler.Node{{URI: "device:A"}, {URI: "device:B"}}
		edges := []assembler.Relation{{Type: "CONNECTS_TO", From: "device:A", To: "device:B"}}
		require.NoError(t, db.Upsert(ctx, "default", nodes, edges))
		before, err := db.GetFullGraph(ctx, "default")
		require.NoError(t, err)
		require.Len(t, before.Relations, 1)
		pub, con := events.NewChannelEventBus(3)
		svc := service.NewSyncService(connector.NewConnectorRegistry(), normalizer.NewNormalizer(reg),
			assembler.NewGraphAssembler(reg), db, snapshot.NewGraphLock(), pub, con,
			service.WithSyncLogRepository(repository.NewMemSyncLogRepository()))
		router := newSyncRouter(NewSyncHandler(svc))
		svc.StartConsumer(ctx)
		for _, body := range []string{
			`{"action":"update","entity_type":"Device","data":[{}]}`,
			`{"action":"delete_relation","relations":[{"type":"CONNECTS_TO","from":"device:A","to":"device:B"}]}`,
		} {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/sync/webhook", strings.NewReader(body)))
			require.Equal(t, http.StatusAccepted, w.Code)
		}
		synctest.Wait()
		logs, err := svc.GetSyncLogs(ctx, 2)
		require.NoError(t, err)
		require.Len(t, logs, 2)
		require.Contains(t, logs[0].ErrorMessage+logs[1].ErrorMessage, "1 of 1")
		after, err := db.GetFullGraph(ctx, "default")
		require.NoError(t, err)
		require.Len(t, after.Nodes, 2)
		require.Empty(t, after.Relations)
		cancel()
		synctest.Wait()
	})
}
