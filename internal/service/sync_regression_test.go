package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/connector"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/normalizer"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
)

type failingControllerConnector struct {
	err error
}

func (f *failingControllerConnector) Metadata() connector.ConnectorMetadata {
	return connector.ConnectorMetadata{Name: "ctrl-1", Type: "controller", EntityTypes: []string{"Device"}}
}
func (f *failingControllerConnector) Collect(context.Context, string) ([]connector.Resource, error) {
	return nil, f.err
}
func (f *failingControllerConnector) Stream(context.Context, string) (<-chan connector.Resource, error) {
	return nil, nil
}
func (f *failingControllerConnector) Ping(context.Context) error { return nil }
func (f *failingControllerConnector) Close() error               { return nil }

func TestFullSync_CollectionFailurePreservesCause(t *testing.T) {
	reg := loadTestOntology(t)
	gdb, err := graph.NewPGMemoryGraph(context.Background(), nil, 2)
	require.NoError(t, err)
	defer gdb.Close()

	cReg := connector.NewConnectorRegistry()
	cReg.Register(&failingControllerConnector{err: errors.New("fetch devices: status 401")})

	svc := NewSyncService(cReg, normalizer.NewNormalizer(reg), assembler.NewGraphAssembler(reg), gdb, snapshot.NewGraphLock(), nopEventBus{}, nopEventBus{})
	_, err = svc.FullSync(context.Background())
	require.Error(t, err)
	require.Contains(t, err.Error(), "status 401")
}

type stubManualRepo struct {
	rows []repository.ManualCMDBDevice
}

func (s *stubManualRepo) List(context.Context, repository.ManualCMDBFilter) ([]repository.ManualCMDBDevice, int, error) {
	return append([]repository.ManualCMDBDevice(nil), s.rows...), len(s.rows), nil
}
func (s *stubManualRepo) GetByURI(context.Context, string) (*repository.ManualCMDBDevice, error) {
	return nil, nil
}
func (s *stubManualRepo) Upsert(_ context.Context, d *repository.ManualCMDBDevice) error {
	s.rows = append(s.rows, *d)
	return nil
}
func (s *stubManualRepo) BatchUpsert(context.Context, []repository.ManualCMDBDevice) (int, int, error) {
	return 0, 0, nil
}
func (s *stubManualRepo) Delete(context.Context, string) error { return nil }

func TestFullSync_NoUpstreamAbortsWhenNonManualNodesExist(t *testing.T) {
	reg := loadTestOntology(t)
	gdb, err := graph.NewPGMemoryGraph(context.Background(), nil, 2)
	require.NoError(t, err)
	defer gdb.Close()

	// 预置一个来自控制器的非手工节点
	require.NoError(t, gdb.BulkCreate(context.Background(), "default", []assembler.Node{
		{URI: "device:PE-01", Labels: []string{"Resource", "Device"}, Props: map[string]any{"serial_number": "PE-01", "hostname": "PE-01"}},
	}, nil))

	// 模拟所有控制器被禁用：registry 为空，但手工台账有 1 台设备
	manualRepo := &stubManualRepo{}
	require.NoError(t, manualRepo.Upsert(context.Background(), &repository.ManualCMDBDevice{
		DeviceURI: "device:CE-01", SerialNumber: "CE-01", Hostname: "CE-01", ManagementIP: "10.0.0.1", DeviceType: "Edge", SourceMode: "MANUAL",
	}))

	cReg := connector.NewConnectorRegistry()
	svc := NewSyncService(cReg, normalizer.NewNormalizer(reg), assembler.NewGraphAssembler(reg), gdb, snapshot.NewGraphLock(), nopEventBus{}, nopEventBus{}, WithManualCMDBRepository(manualRepo))

	_, err = svc.FullSync(context.Background())
	require.ErrorIs(t, err, ErrSyncNoUpstreamData)

	// 原有非手工节点必须保留
	pe, getErr := gdb.GetNodeByURI(context.Background(), "default", "device:PE-01")
	require.NoError(t, getErr)
	require.NotNil(t, pe)
}

func TestFullSync_ManualOnlyModeAllowedWhenNoNonManualNodes(t *testing.T) {
	reg := loadTestOntology(t)
	gdb, err := graph.NewPGMemoryGraph(context.Background(), nil, 2)
	require.NoError(t, err)
	defer gdb.Close()

	manualRepo := &stubManualRepo{}
	require.NoError(t, manualRepo.Upsert(context.Background(), &repository.ManualCMDBDevice{
		DeviceURI: "device:CE-01", SerialNumber: "CE-01", Hostname: "CE-01", ManagementIP: "10.0.0.1", DeviceType: "Edge", SourceMode: "MANUAL",
	}))

	cReg := connector.NewConnectorRegistry()
	svc := NewSyncService(cReg, normalizer.NewNormalizer(reg), assembler.NewGraphAssembler(reg), gdb, snapshot.NewGraphLock(), nopEventBus{}, nopEventBus{}, WithManualCMDBRepository(manualRepo))

	res, err := svc.FullSync(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, res.NodesCreated)
}

func TestVPN_SRv6L3VPNEnumAllowed(t *testing.T) {
	reg := loadTestOntology(t)
	norm := normalizer.NewNormalizer(reg)
	res, err := norm.Normalize(connector.Resource{
		Kind: "VPN",
		ID:   "l3_2202",
		Properties: map[string]any{
			"vpn_id":      "l3_2202",
			"name":        "vpn-srv6",
			"tunnel_type": "srv6-l3vpn",
		},
	})
	require.NoError(t, err)
	require.Equal(t, "vpn:l3_2202", res.URI)
	require.Equal(t, "srv6-l3vpn", res.Properties["tunnel_type"])
}
