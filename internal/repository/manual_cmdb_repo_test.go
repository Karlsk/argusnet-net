package repository

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
)

func TestManualCMDBDefaults(t *testing.T) {
	d := ManualCMDBDevice{SerialNumber: "SN"}
	d.defaults()
	require.Equal(t, "device:SN", d.DeviceURI)
	require.Equal(t, "MANUAL", d.SourceMode)
	require.Equal(t, "Edge", d.DeviceType)
	require.NotNil(t, d.LockedFields)
	require.NotNil(t, d.ExtraProps)
}

type manualMockPool struct {
	mockPG
	tx *manualTx
}

func (m *manualMockPool) Begin(context.Context) (pgx.Tx, error) { return m.tx, nil }

type manualTx struct {
	pgx.Tx
	batch              *pgx.Batch
	err                error
	committed, removed bool
}

func (m *manualTx) Commit(context.Context) error   { m.committed = true; return nil }
func (m *manualTx) Rollback(context.Context) error { return nil }
func (m *manualTx) QueryRow(context.Context, string, ...any) pgx.Row {
	return &mockRow{values: []any{"SN"}, err: m.err}
}
func (m *manualTx) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	m.removed = true
	return pgconn.CommandTag{}, m.err
}
func (m *manualTx) SendBatch(_ context.Context, b *pgx.Batch) pgx.BatchResults {
	m.batch = b
	return &manualResults{tx: m}
}

type manualResults struct {
	pgx.BatchResults
	tx *manualTx
}

func (m *manualResults) QueryRow() pgx.Row { return manualReturn{err: m.tx.err} }
func (m *manualResults) Close() error {
	for _, q := range m.tx.batch.QueuedQueries {
		if e := q.Fn(m); e != nil {
			return e
		}
	}
	return nil
}

type manualReturn struct{ err error }

func (r manualReturn) Scan(dest ...any) error {
	*dest[0].(*int64) = 11
	*dest[4].(*bool) = true
	return r.err
}
func TestManualLedgerSQL(t *testing.T) {
	ctx := t.Context()
	pool := &manualMockPool{tx: &manualTx{}}
	r := &pgManualCMDB{pool: pool, removeExtension: true}
	pool.queryRowResult = &mockRow{values: []any{1}}
	pool.queryResult = &mockRows{data: [][]any{{int64(1), "device:SN", "SN"}}}
	rows, n, e := r.List(ctx, ManualCMDBFilter{SourceMode: "MANUAL"})
	require.NoError(t, e)
	require.Equal(t, 1, n)
	require.Equal(t, "SN", rows[0].SerialNumber)
	pool.queryErr = pgx.ErrNoRows
	_, _, e = r.List(ctx, ManualCMDBFilter{})
	require.ErrorIs(t, e, pgx.ErrNoRows)
	pool.queryRowResult = &mockRow{err: pgx.ErrNoRows}
	_, _, e = r.List(ctx, ManualCMDBFilter{})
	require.ErrorIs(t, e, pgx.ErrNoRows)
	_, e = r.GetByURI(ctx, "device:x")
	require.ErrorIs(t, e, pgx.ErrNoRows)
	d := ManualCMDBDevice{SerialNumber: "SN"}
	require.NoError(t, r.Upsert(ctx, &d))
	require.EqualValues(t, 11, d.ID)
	require.True(t, pool.tx.committed)
	require.NoError(t, r.Delete(ctx, "device:SN"))
	require.True(t, pool.tx.removed)
	pool.tx = &manualTx{err: pgx.ErrNoRows}
	require.ErrorIs(t, r.Upsert(ctx, &d), pgx.ErrNoRows)
	require.ErrorIs(t, r.Delete(ctx, "device:SN"), pgx.ErrNoRows)
	require.False(t, pool.tx.committed)
}
