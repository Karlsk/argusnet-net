package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"time"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/normalizer"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

// ErrSyncBaselineChanged 表示全量同步采集期间活动图被并发修改，需调用方重试。
var ErrSyncBaselineChanged = errors.New("active graph changed during collection; retry synchronization")

// ErrSyncNoUpstreamData 表示当前活动图存在非手工节点，但本轮全量同步未采集到任何上游资源，已中止发布防止清空拓扑。
var ErrSyncNoUpstreamData = errors.New("no upstream resources collected while active graph contains non-manual nodes")

type collectionFailure struct{ cause error }

func (e collectionFailure) Error() string {
	if e.cause != nil {
		return "upstream collection failed: " + e.cause.Error()
	}
	return "upstream collection failed"
}
func (e collectionFailure) Unwrap() error         { return e.cause }
func (e collectionFailure) ExternalFailure() bool { return true }

type graphReplacer interface {
	ReplaceGraph(context.Context, string, []assembler.Node, []assembler.Relation) error
}

// WithManualCMDBRepository enables the manual ledger in FullSync.
func WithManualCMDBRepository(repo repository.ManualCMDBRepository) SyncOption {
	return func(s *SyncService) { s.manual = repo }
}

func (s *SyncService) graphBaseline(ctx context.Context) (*assembler.GraphModel, error) {
	s.lock.RLock()
	defer s.lock.RUnlock()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return s.graph.GetFullGraph(ctx, "default")
}
func sortGraph(m *assembler.GraphModel) {
	slices.SortFunc(m.Nodes, func(a, b assembler.Node) int { return cmp.Compare(a.URI, b.URI) })
	slices.SortFunc(m.Relations, func(a, b assembler.Relation) int {
		return cmp.Or(cmp.Compare(a.Type, b.Type), cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To))
	})
}
func (s *SyncService) verifyBaseline(ctx context.Context, before *assembler.GraphModel) error {
	after, err := s.graph.GetFullGraph(ctx, "default")
	if err != nil {
		return fmt.Errorf("check graph before publishing: %w", err)
	}
	if before == nil || after == nil {
		return errors.New("missing graph baseline")
	}
	sortGraph(before)
	sortGraph(after)
	if !reflect.DeepEqual(before, after) {
		return ErrSyncBaselineChanged
	}
	return nil
}

func hasNonManualNodes(m *assembler.GraphModel) bool {
	if m == nil {
		return false
	}
	for _, n := range m.Nodes {
		if src, _ := n.Props["source_mode"].(string); src != "MANUAL" {
			return true
		}
	}
	return false
}
func (s *SyncService) collectNormalized(ctx context.Context, devicesOnly bool) ([]normalizer.NormalizedResource, []assembler.ValidationWarning, error) {
	var items []normalizer.NormalizedResource
	var warnings []assembler.ValidationWarning
	for _, meta := range s.registry.List() {
		conn, err := s.registry.Get(meta.Name)
		if err != nil {
			return nil, nil, fmt.Errorf("resolve connector %s: %w", meta.Name, err)
		}
		for _, kind := range meta.EntityTypes {
			if devicesOnly && kind != "Device" {
				continue
			}
			resources, e := conn.Collect(ctx, kind)
			if e != nil {
				slog.Error("collect resource failed",
					"connector", meta.Name,
					"connector_type", meta.Type,
					"entity_type", kind,
					"error", e,
				)
				if meta.Type == "controller" || devicesOnly {
					return nil, nil, collectionFailure{fmt.Errorf("collect %s from %s: %w", kind, meta.Name, e)}
				}
				warnings = append(warnings, assembler.ValidationWarning{Type: "collect_error", Detail: fmt.Sprintf("connector %s: collect %s failed: %v", meta.Name, kind, e)})
				continue
			}
			for _, r := range resources {
				n, e := s.normalizer.Normalize(r)
				if e != nil {
					slog.Warn("normalize failed", "kind", r.Kind, "id", r.ID)
					if devicesOnly {
						return nil, nil, fmt.Errorf("normalize device: %w", e)
					}
					continue
				}
				items = append(items, *n)
			}
		}
	}
	return items, warnings, ctx.Err()
}
func mergeManual(n *normalizer.Normalizer, items []normalizer.NormalizedResource, rows []manualDevice) ([]normalizer.NormalizedResource, error) {
	idx := map[string]int{}
	out := make([]normalizer.NormalizedResource, 0, len(items)+len(rows))
	for _, v := range items {
		if i, ok := idx[v.URI]; ok {
			out[i] = v
			continue
		}
		idx[v.URI] = len(out)
		out = append(out, v)
	}
	for _, d := range rows {
		v, e := normalizeManual(n, d)
		if e != nil {
			return nil, fmt.Errorf("normalize manual device: %w", e)
		}
		if v.URI != d.DeviceURI {
			return nil, errors.New("manual device identity mismatch")
		}
		i, ok := idx[v.URI]
		if !ok {
			v.Properties["source_mode"] = "MANUAL"
			idx[v.URI] = len(out)
			out = append(out, *v)
			continue
		}
		fields := d.LockedFields
		if len(fields) == 0 && d.IsManualLocked {
			fields = []string{"management_ip", "hostname", "vendor", "model"}
		}
		for _, field := range fields {
			switch field {
			case "management_ip", "hostname", "vendor", "model", "device_type", "os_version":
				out[i].Properties[field] = v.Properties[field]
			default:
				return nil, errors.New("invalid locked field")
			}
		}
	}
	return out, nil
}
func (s *SyncService) buildAndPublish(ctx context.Context) (*assembler.GraphModel, []assembler.ValidationWarning, []assembler.ValidationWarning, error) {
	target, ok := s.graph.(graphReplacer)
	if !ok {
		return nil, nil, nil, errors.New("graph does not support atomic replacement")
	}
	before, err := s.graphBaseline(ctx)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("read baseline: %w", err)
	}
	items, collectWarnings, err := s.collectNormalized(ctx, false)
	if err != nil {
		return nil, nil, nil, err
	}
	if len(items) == 0 && hasNonManualNodes(before) {
		slog.Warn("full sync aborted: no upstream resources collected while active graph contains non-manual nodes",
			"baseline_nodes", len(before.Nodes),
		)
		return nil, nil, nil, ErrSyncNoUpstreamData
	}
	s.lock.Lock()
	defer s.lock.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err = s.verifyBaseline(ctx, before); err != nil {
		return nil, nil, nil, err
	}
	var rows []manualDevice
	if s.manual != nil {
		rows, _, err = s.manual.List(ctx, repository.ManualCMDBFilter{})
		if err != nil {
			return nil, nil, nil, fmt.Errorf("read manual devices: %w", err)
		}
	}
	items, err = mergeManual(s.normalizer, items, rows)
	if err != nil {
		return nil, nil, nil, err
	}
	model, warnings, err := s.assembler.Assemble(items)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("assemble graph: %w", err)
	}
	// Future stages after assembly: spec10 business edges, then spec17 locked layers.
	if err = target.ReplaceGraph(ctx, "default", model.Nodes, model.Relations); err != nil {
		return nil, nil, nil, fmt.Errorf("replace graph: %w", err)
	}
	if s.snapshotMgr != nil {
		s.snapshotMgr.SetActiveSnapshot("")
	}
	return model, warnings, collectWarnings, nil
}
