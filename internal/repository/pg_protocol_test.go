package repository

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// A local pgwire peer exercises the real pgx codecs and concrete pool without Docker.
// Each expected SQL fragment consumes one result. The integration suite verifies SQL on PG17.
type pgReply struct {
	fragment string
	rows     [][]any
}

func resultRow(fragment string, values ...any) pgReply { return pgReply{fragment, [][]any{values}} }
func command(fragment string) pgReply                  { return pgReply{fragment, nil} }
func scriptedPool(t *testing.T, script ...pgReply) *pgxpool.Pool {
	t.Helper()
	cfg, err := pgxpool.ParseConfig("postgres://fixture@127.0.0.1/test?sslmode=disable")
	require.NoError(t, err)
	cfg.MaxConns = 1
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	cfg.ConnConfig.DialFunc = func(context.Context, string, string) (net.Conn, error) {
		client, peer := net.Pipe()
		go func() {
			defer peer.Close()
			b := pgproto3.NewBackend(peer, peer)
			if _, err := b.ReceiveStartupMessage(); err != nil {
				return
			}
			b.Send(&pgproto3.AuthenticationOk{})
			b.Send(&pgproto3.ParameterStatus{Name: "client_encoding", Value: "UTF8"})
			b.Send(&pgproto3.ParameterStatus{Name: "standard_conforming_strings", Value: "on"})
			state := byte('I')
			b.Send(&pgproto3.ReadyForQuery{TxStatus: state})
			if err := b.Flush(); err != nil {
				return
			}
			types := pgtype.NewMap()
			for {
				msg, err := b.Receive()
				if err != nil {
					return
				}
				q, ok := msg.(*pgproto3.Query)
				if !ok {
					return
				}
				sql := strings.ToLower(strings.Join(strings.Fields(q.String), " "))
				if len(script) == 0 || !strings.Contains(sql, strings.ToLower(script[0].fragment)) {
					t.Errorf("unexpected SQL in fixture: %.90s", sql)
					return
				}
				reply := script[0]
				script = script[1:]
				tag := "UPDATE 1"
				switch sql {
				case "begin":
					state = 'T'
					tag = "BEGIN"
				case "commit":
					state = 'I'
					tag = "COMMIT"
				case "rollback":
					state = 'I'
					tag = "ROLLBACK"
				}
				if strings.HasPrefix(sql, "select") {
					tag = "SELECT 0"
				}
				if reply.rows != nil {
					tag = "SELECT 1"
					for i, row := range reply.rows {
						fields := make([]pgproto3.FieldDescription, len(row))
						values := make([][]byte, len(row))
						for j, v := range row {
							typ, ok := types.TypeForValue(v)
							if !ok {
								t.Errorf("unsupported fixture %T", v)
								return
							}
							fields[j] = pgproto3.FieldDescription{Name: []byte("col"), DataTypeOID: typ.OID, DataTypeSize: -1}
							values[j], err = types.Encode(typ.OID, pgtype.TextFormatCode, v, []byte{})
							if err != nil {
								t.Error(err)
								return
							}
						}
						if i == 0 {
							b.Send(&pgproto3.RowDescription{Fields: fields})
						}
						b.Send(&pgproto3.DataRow{Values: values})
					}
				}
				b.Send(&pgproto3.CommandComplete{CommandTag: []byte(tag)})
				b.Send(&pgproto3.ReadyForQuery{TxStatus: state})
				if err := b.Flush(); err != nil {
					return
				}
			}
		}()
		return client, nil
	}
	cfg.ConnConfig.ConnectTimeout = time.Second
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	require.NoError(t, err)
	t.Cleanup(func() {
		pool.Close()
		if len(script) > 0 {
			t.Errorf("unconsumed query %s", script[0].fragment)
		}
	})
	return pool
}
