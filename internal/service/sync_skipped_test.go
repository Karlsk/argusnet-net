package service

import (
	"bytes"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/provider"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
)

func TestIncrementalSkippedResources(t *testing.T) {
	good := map[string]any{"serial_number": "ok", "hostname": "router"}
	bad := map[string]any{"hostname": "invalid"}
	orphan := map[string]any{"serial_number": "orphan", "hostname": "router", "interfaces": []any{"iface:absent"}}
	for _, tc := range []struct {
		name           string
		rows           []map[string]any
		nodes, orphans int
		detail         string
	}{
		{"partial", []map[string]any{bad, good}, 1, 0, "1 of 2"},
		{"all", []map[string]any{bad, bad}, 0, 0, "2 of 2"},
		{"empty", nil, 0, 0, ""},
		{"success", []map[string]any{good}, 1, 0, ""},
		{"orphan and skip", []map[string]any{bad, orphan}, 1, 1, "1 of 2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := &mockGraphDB{}
			s := newKafkaSyncService(t, g, snapshot.NewGraphLock())
			s.syncLogRepo = repository.NewMemSyncLogRepository()
			result, err := s.IncrementalSync(t.Context(), SyncEvent{Action: "update", EntityType: "Device", Data: tc.rows})
			require.NoError(t, err)
			require.Equal(t, tc.nodes, result.NodesCreated)
			require.Equal(t, len(tc.rows)-tc.nodes, result.NodesSkipped)
			require.Len(t, g.upsertNodes, tc.nodes)
			logs, err := s.GetSyncLogs(t.Context(), 1)
			require.NoError(t, err)
			require.Len(t, logs, 1)
			rec := logs[0]
			require.Equal(t, "success", rec.Status)
			require.Equal(t, tc.orphans, rec.OrphanEdges)
			if tc.detail == "" {
				require.Empty(t, rec.ErrorMessage)
				return
			}
			require.Contains(t, rec.ErrorMessage, tc.detail)
			require.Contains(t, rec.ErrorMessage, "Device")
			require.Contains(t, rec.ErrorMessage, "row 1: invalid resource")
			require.Contains(t, string(rec.Warnings), "resource_skipped")
			require.Len(t, result.Warnings, tc.orphans+1)
		})
	}
}

func TestKafkaSkippedResources(t *testing.T) {
	f := newKafkaFixture(t, provider.CategoryTopology, &mockGraphDB{})
	var buf bytes.Buffer
	old := slog.Default()
	defer slog.SetDefault(old)
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	msg := kafkaMessage(8, `{"action":"update","entity_type":"Device","data":[{"hostname":"router","serial_number":"ok","status":"`+logSecret+`"}]}`)
	session, err := f.deliver(t, t.Context(), msg)
	require.NoError(t, err)
	require.Equal(t, []int64{8}, session.marked)
	p, err := f.handler.manager.repo.GetByID(t.Context(), f.provider.ID)
	require.NoError(t, err)
	require.Equal(t, "HEALTHY", p.Status)
	require.Contains(t, p.LastError, "1 of 1")
	require.NotContains(t, p.LastError, logSecret)
	require.NotContains(t, buf.String(), logSecret)
	require.Contains(t, buf.String(), "level=WARN")
	require.Contains(t, buf.String(), "kafka topology resources skipped")
	_, err = f.deliver(t, t.Context(), kafkaMessage(9, kafkaTopoUpdatePayload))
	require.NoError(t, err)
	p, err = f.handler.manager.repo.GetByID(t.Context(), f.provider.ID)
	require.NoError(t, err)
	require.Empty(t, p.LastError)
}

func TestSkippedUnknownKind(t *testing.T) {
	s := newKafkaSyncService(t, &mockGraphDB{}, snapshot.NewGraphLock())
	r, err := s.IncrementalSync(t.Context(), SyncEvent{Action: "update", EntityType: "UnknownKind", Data: []map[string]any{{}}})
	require.NoError(t, err)
	require.Len(t, r.Warnings, 1)
	require.Contains(t, r.Warnings[0].Detail, "unknown entity type")
}
