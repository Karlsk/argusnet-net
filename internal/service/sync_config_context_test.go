package service

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/connector"
	"gitlab.com/pml/network-digital-twin/internal/normalizer"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
)

type configTraceKey struct{}
type configProbe struct {
	*mockConnector
	release  chan struct{}
	observed chan bool
}

func (p *configProbe) FetchCurrentConfig(ctx context.Context, name string) (string, error) {
	<-p.release
	deadline, ok := ctx.Deadline()
	p.observed <- ok && time.Until(deadline) == 3*time.Minute && ctx.Value(configTraceKey{}) == "request" && ctx.Err() == nil && name == "router-01"
	return "configuration", ctx.Err()
}

func TestFullSyncConfigContext(t *testing.T) {
	ontology := loadTestOntology(t)
	for _, enabled := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			registry := connector.NewConnectorRegistry()
			device := connector.Resource{Kind: "Device", Properties: map[string]any{
				"serial_number": "SN001", "hostname": "router-01",
			}}
			probe := &configProbe{
				mockConnector: &mockConnector{
					name: "source", entityTypes: []string{"Device"},
					resources: map[string][]connector.Resource{"Device": {device}},
				},
				release: make(chan struct{}), observed: make(chan bool, 1),
			}
			registry.Register(probe)
			repo := repository.NewMemDeviceConfigRepository()
			svc := NewSyncService(registry, normalizer.NewNormalizer(ontology), assembler.NewGraphAssembler(ontology),
				&mockGraphDB{}, snapshot.NewGraphLock(), nopEventBus{}, nopEventBus{},
				WithDeviceConfigRepository(repo), WithDeviceConfigSyncFunc(func() bool { return enabled }))
			ctx, cancel := context.WithTimeout(context.WithValue(t.Context(), configTraceKey{}, "request"), time.Second)
			result, err := svc.FullSync(ctx)
			cancel()
			close(probe.release)
			synctest.Wait()
			require.NoError(t, err)
			require.Equal(t, 1, result.NodesCreated)
			if !enabled {
				require.Empty(t, probe.observed)
				return
			}
			require.Len(t, probe.observed, 1)
			require.True(t, <-probe.observed, "expected request value, independent 3-minute deadline and live context")
			history, err := repo.ListConfigHistory(t.Context(), "device:SN001", 1)
			require.NoError(t, err)
			require.Len(t, history, 1)
		})
	}
}
