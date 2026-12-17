package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/connector"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/normalizer"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
)

type cmdbTestRepo struct {
	repository.ManualCMDBRepository
	rows []manualDevice
	err  error
}

func (r *cmdbTestRepo) List(context.Context, repository.ManualCMDBFilter) ([]manualDevice, int, error) {
	return r.rows, len(r.rows), r.err
}

type cmdbConnector struct {
	mockConnector
	wait func()
}

func (c *cmdbConnector) Metadata() connector.ConnectorMetadata {
	return connector.ConnectorMetadata{Name: "driver", Type: "controller", EntityTypes: []string{"Device"}}
}
func (c *cmdbConnector) Collect(context.Context, string) ([]connector.Resource, error) {
	if c.wait != nil {
		c.wait()
	}
	return []connector.Resource{
		{Kind: "Device", Properties: map[string]any{"serial_number": "PE1", "hostname": "auto", "management_ip": "192.0.2.1", "status": "Down"}},
		{Kind: "Device", Properties: map[string]any{"serial_number": "PE2", "hostname": "auto2"}},
	}, c.collectErr
}
func cmdbSyncFixture(t *testing.T, c *cmdbConnector, r *cmdbTestRepo) *SyncService {
	t.Helper()
	reg := loadTestOntology(t)
	conns := connector.NewConnectorRegistry()
	if c != nil {
		conns.Register(c)
	}
	g, e := graph.NewPGMemoryGraph(t.Context(), nil, 2)
	require.NoError(t, e)
	return NewSyncService(conns, normalizer.NewNormalizer(reg), assembler.NewGraphAssembler(reg), g, snapshot.NewGraphLock(), nopEventBus{}, nopEventBus{}, WithManualCMDBRepository(r))
}
func TestFullSyncManual(t *testing.T) {
	ctx := t.Context()
	c := &cmdbConnector{}
	r := &cmdbTestRepo{rows: []manualDevice{
		{DeviceURI: "device:PE1", SerialNumber: "PE1", Hostname: "manual", DeviceType: "Edge", ManagementIP: "192.0.2.2", LockedFields: []string{"management_ip"}},
		{DeviceURI: "device:CE", SerialNumber: "CE", Hostname: "customer", DeviceType: "Switch", ManagementIP: "192.0.2.3"},
	}}
	s := cmdbSyncFixture(t, c, r)
	result, e := s.FullSync(ctx)
	require.NoError(t, e)
	require.Equal(t, 3, result.NodesCreated)
	node, e := s.graph.GetNodeByURI(ctx, "default", "device:PE1")
	require.NoError(t, e)
	require.NotNil(t, node)
	require.Equal(t, "Down", node.Props["status"])
	require.Equal(t, "192.0.2.2", node.Props["management_ip"])
	require.Equal(t, "auto", node.Props["hostname"])
	r.rows[0].LockedFields = nil
	r.rows[0].IsManualLocked = true
	_, e = s.FullSync(ctx)
	require.NoError(t, e)
	node, e = s.graph.GetNodeByURI(ctx, "default", "device:PE1")
	require.NoError(t, e)
	require.Equal(t, "manual", node.Props["hostname"])
	before, e := s.graph.GetFullGraph(ctx, "default")
	require.NoError(t, e)
	for _, fault := range []func(){
		func() { c.collectErr = errors.New("partial") },
		func() { c.collectErr = nil; r.err = errors.New("ledger") },
		func() { r.err = nil; r.rows[1].DeviceType = "invalid" },
	} {
		fault()
		_, e = s.FullSync(ctx)
		require.Error(t, e)
		after, e := s.graph.GetFullGraph(ctx, "default")
		require.NoError(t, e)
		require.ElementsMatch(t, before.Nodes, after.Nodes)
	}
	r.rows = r.rows[:1]
	pure := cmdbSyncFixture(t, nil, r)
	result, e = pure.FullSync(ctx)
	require.NoError(t, e)
	require.Equal(t, 1, result.NodesCreated)
}
func TestFullSyncRejectsStaleCollection(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	s := cmdbSyncFixture(t, &cmdbConnector{wait: func() { close(started); <-release }}, &cmdbTestRepo{})
	ctx := t.Context()
	done := make(chan error, 1)
	go func() { _, err := s.FullSync(ctx); done <- err }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("collection not started")
	}
	updated := make(chan error, 1)
	go func() {
		s.lock.Lock()
		defer s.lock.Unlock()
		updated <- s.graph.Upsert(ctx, "default", []assembler.Node{assembler.NewNode("Device", "device:new", nil)}, nil)
	}()
	select {
	case err := <-updated:
		require.NoError(t, err)
	case <-time.After(time.Second):
		close(release)
		t.Fatal("collector blocked write")
	}
	close(release)
	require.Error(t, <-done)
	node, e := s.graph.GetNodeByURI(ctx, "default", "device:new")
	require.NoError(t, e)
	require.NotNil(t, node)
}

type withoutReplacement struct{ graph.GraphDB }

func TestMissingReplacementDoesNotClear(t *testing.T) {
	s := cmdbSyncFixture(t, nil, &cmdbTestRepo{})
	ctx := t.Context()
	require.NoError(t, s.graph.Upsert(ctx, "default", []assembler.Node{assembler.NewNode("Device", "device:old", nil)}, nil))
	s.graph = withoutReplacement{s.graph}
	_, e := s.FullSync(ctx)
	require.Error(t, e)
	n, e := s.graph.GetNodeByURI(ctx, "default", "device:old")
	require.NoError(t, e)
	require.NotNil(t, n)
}
