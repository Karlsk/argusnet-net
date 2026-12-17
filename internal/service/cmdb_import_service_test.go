package service

import (
	"context"
	"fmt"
	"io/fs"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gitlab.com/pml/network-digital-twin/internal/normalizer"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

func TestCMDBPreview(t *testing.T) {
	s := &CMDBImportService{normalizer: normalizer.NewNormalizer(loadTestOntology(t))}
	head := "\ufeffserial_number,hostname,management_ip,device_type\n"
	p, e := s.ParseAndValidateCSV(strings.NewReader(head + "A,a,192.0.2.1,Firewall\nB,b,bad,Edge\nC,a,192.0.2.1,Switch\nD,d,bad,Core\nE,e,::1,Access\n"))
	require.NoError(t, e)
	require.Len(t, p.Items, 3)
	require.Len(t, p.RowErrors, 2)
	require.Equal(t, 3, p.RowErrors[0].Row)
	require.Equal(t, 5, p.RowErrors[1].Row)
	for _, n := range []int{121, 122} {
		p, e = s.ParseAndValidateCSV(strings.NewReader(head + strings.Repeat("s", n) + ",a,::1,Edge\n"))
		require.NoError(t, e)
		require.Len(t, p.RowErrors, n-121)
	}
}
func TestCMDBInvalidInputs(t *testing.T) {
	s := &CMDBImportService{normalizer: normalizer.NewNormalizer(loadTestOntology(t))}
	head := "serial_number,hostname,management_ip\n"
	for _, text := range []string{"A,a,::1\nA,a,::1", "device:device:A,a,::1", "A,,::1", "A,a,bad", "A,a"} {
		p, e := s.ParseAndValidateCSV(strings.NewReader(head + text))
		require.NoError(t, e)
		require.NotEmpty(t, p.RowErrors)
	}
	for _, text := range []string{"", "bad\n", head + strings.Repeat("A,a,::1\n", 2001)} {
		_, e := s.ParseAndValidateCSV(strings.NewReader(text))
		require.Error(t, e)
	}
	p, e := s.ParseAndValidateCSV(strings.NewReader(head + strings.Repeat("A,a,::1\n", 2000)))
	require.NoError(t, e)
	require.NotEmpty(t, p.RowErrors)
	p, e = s.parseJSON(strings.NewReader(`[{"serial_number":"X","hostname":"ce","management_ip":"bad"},{"hostname":"x","management_ip":"::1"}]`))
	require.NoError(t, e)
	require.Len(t, p.RowErrors, 2)
	for _, text := range []string{`[{"password":"bad"}]`, `[{"extra_props_jsonb":{"secret":"x"}}]`, `{}`, `[]`} {
		_, e := s.parseJSON(strings.NewReader(text))
		require.Error(t, e)
	}
}

func (r *ledgerStub) BatchUpsert(ctx context.Context, ds []manualDevice) (int, int, error) {
	n := len(r.rows)
	for i := range ds {
		if e := r.Upsert(ctx, &ds[i]); e != nil {
			return 0, 0, e
		}
	}
	return len(r.rows) - n, len(ds) - (len(r.rows) - n), nil
}
func TestCMDBCommit(t *testing.T) {
	ctx := t.Context()
	r := &ledgerStub{}
	syncSvc := cmdbSyncFixture(t, nil, &r.cmdbTestRepo)
	s := NewCMDBImportService(syncSvc, r, r, nil)
	input := "serial_number,hostname,management_ip\nA,ce,::1\nB,ce,::1"
	p, e := s.Preview(ctx, strings.NewReader(input), false, false)
	require.NoError(t, e)
	require.Empty(t, p.RowErrors)
	require.Zero(t, r.writes)
	result, e := s.CommitImport(ctx, p.Items, "ops")
	require.NoError(t, e)
	require.Equal(t, 2, result.Inserted)
	_, e = s.CommitImport(ctx, p.Items, "ops")
	require.ErrorIs(t, e, fs.ErrExist)
	p, e = s.Preview(ctx, strings.NewReader(input), false, false)
	require.NoError(t, e)
	require.Len(t, p.RowErrors, 2)
	p, e = s.Preview(ctx, strings.NewReader(input), false, true)
	require.NoError(t, e)
	require.Empty(t, p.RowErrors)
	result, e = s.Import(ctx, strings.NewReader(input), false, true, "ops")
	require.NoError(t, e)
	require.Equal(t, 2, result.Updated)
	r.failWrite = true
	_, e = s.Import(ctx, strings.NewReader(input+"\nC,ce,::1"), false, true, "ops")
	require.Error(t, e)
	node, e := syncSvc.graph.GetNodeByURI(ctx, "default", "device:C")
	require.NoError(t, e)
	require.Nil(t, node)
	_, e = s.Import(ctx, strings.NewReader(input+"\nA,ce,::1"), false, true, "ops")
	require.ErrorIs(t, e, fs.ErrInvalid)
}

func TestCMDBTwoThousand(t *testing.T) {
	r := &ledgerStub{}
	svc := NewCMDBImportService(cmdbSyncFixture(t, nil, &r.cmdbTestRepo), r, r, nil)
	var b strings.Builder
	b.WriteString("serial_number,hostname,management_ip\n")
	for i := 0; i < 2000; i++ {
		fmt.Fprintf(&b, "CE-%d,router,192.0.2.1\n", i)
	}
	result, e := svc.Import(t.Context(), strings.NewReader(b.String()), false, false, "ops")
	require.NoError(t, e)
	require.Equal(t, 2000, result.Inserted)
	_, total, e := svc.List(t.Context(), repository.ManualCMDBFilter{Limit: 10})
	require.NoError(t, e)
	require.Equal(t, 2000, total)
}
