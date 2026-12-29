//go:build integration

package repository_test

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database/postgres"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

// wantAuditCmdTextBytes 是 Spec 04c 冻结的命令摘要落库上限（16KB）。
const wantAuditCmdTextBytes = 16 * 1024

// 000025 放宽 command_text 的列宽。回退与再次升级按这两个版本号定位，
// 不依赖“最新版本是哪一版”：000025 之后再加迁移，回退的仍是 000025。
const (
	versionWiden       = 25
	versionBeforeWiden = versionWiden - 1
)

// buildCmdText 生成恰好 size 字节、ASCII 与多字节中文混合的多行命令摘要。
func buildCmdText(size int) string {
	var b strings.Builder
	for i := 0; b.Len() < size; i++ {
		line := fmt.Sprintf("display interface GigabitEthernet0/0/%d | 中文备注%d", i, i)
		if b.Len() > 0 {
			line = "\n" + line
		}
		if b.Len()+len(line) > size {
			break
		}
		b.WriteString(line)
	}
	if pad := size - b.Len(); pad > 0 {
		b.WriteString(strings.Repeat("x", pad))
	}
	return b.String()
}

// requireSameCmdText 断言两段命令摘要逐字节相同；比对长度与 SHA-256，失败时不打印整段 16KB 原文。
func requireSameCmdText(t *testing.T, want, got, msg string, args ...any) {
	t.Helper()
	if len(args) > 0 {
		msg = fmt.Sprintf(msg, args...)
	}
	sum := func(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
	require.Equal(t, len(want), len(got), msg+" (length)")
	require.Equal(t, sum(want), sum(got), msg)
}

// sshAuditCmdTextColumn 读取 ssh_exec_audits.command_text 的列类型与字符宽度（TEXT 时宽度为 NULL）。
func sshAuditCmdTextColumn(t *testing.T, db *sql.DB) (string, int64) {
	t.Helper()
	var dataType string
	var width sql.Null[int64]
	require.NoError(t, db.QueryRow(
		`SELECT data_type, character_maximum_length FROM information_schema.columns
		 WHERE table_name = 'ssh_exec_audits' AND column_name = 'command_text'`,
	).Scan(&dataType, &width))
	if width.Valid {
		return dataType, width.V
	}
	return dataType, 0
}

// TestSSHAuditCmdTextMigration 覆盖 04c-1：000025 把 ssh_exec_audits.command_text 从 VARCHAR(1024)
// 放宽为 TEXT 后，16KB 命令摘要在 PG 仓储的两条写入路径与查询路径上往返无损；迁移可逆，
// 回退时超出旧列宽的行先被截到 1024 字符。
func TestSSHAuditCmdTextMigration(t *testing.T) {
	ctx := t.Context()
	url, closePG := setupPostgresContainer(t)
	defer closePG()

	db, err := sql.Open("pgx", url)
	require.NoError(t, err)
	defer db.Close()
	driver, err := postgres.WithInstance(db, &postgres.Config{})
	require.NoError(t, err)
	src, err := iofs.New(os.DirFS("migrations"), ".")
	require.NoError(t, err)
	m, err := migrate.NewWithInstance("iofs", src, "postgres", driver)
	require.NoError(t, err)
	defer m.Close()

	pool, err := pgxpool.New(ctx, url)
	require.NoError(t, err)
	defer pool.Close()
	repo := repository.NewPGBastionRepository(pool)

	// 1. 迁移到最新：列放宽为 TEXT
	require.NoError(t, m.Up())
	dataType, width := sshAuditCmdTextColumn(t, db)
	require.Equal(t, "text", dataType)
	require.Zero(t, width)

	// 2. 16KB 以内的摘要两条写入路径都原样保存：创建时写入（AI 单命令）、结束时回填（WebSSH 会话）
	type sample struct {
		id      int64
		summary string
	}
	sizes := []int{1025, 4 * 1024, wantAuditCmdTextBytes}
	samples := make([]sample, 0, 2*len(sizes)+1)
	for _, size := range sizes {
		summary := buildCmdText(size)
		require.Equal(t, size, len(summary), "fixture must be exactly %d bytes", size)

		created, err := repo.CreateAudit(ctx, &repository.SSHExecAudit{
			ActorType:   "AI_AGENT",
			ActorID:     "p4-rca",
			DeviceUID:   "NJ-R01",
			CommandText: summary,
			ExecStatus:  "SUCCESS",
		})
		require.NoError(t, err)
		samples = append(samples, sample{id: created, summary: summary})

		updated, err := repo.CreateAudit(ctx, &repository.SSHExecAudit{
			ActorType:   "HUMAN_WEBSSH",
			ActorID:     "alice",
			DeviceUID:   "NJ-R01",
			CommandText: "",
			ExecStatus:  "RUNNING",
		})
		require.NoError(t, err)
		require.NoError(t, repo.UpdateAudit(ctx, updated, "SUCCESS", 120, summary, "casts/a.cast"))
		samples = append(samples, sample{id: updated, summary: summary})
	}

	// 超过上限的摘要按 UTF-8 字符边界截到 16KB：恰好一个中文字符跨在边界上
	overLimit := buildCmdText(wantAuditCmdTextBytes-2) + "中文摘要超出上限"
	created, err := repo.CreateAudit(ctx, &repository.SSHExecAudit{
		ActorType:   "HUMAN_WEBSSH",
		ActorID:     "alice",
		DeviceUID:   "NJ-R01",
		CommandText: overLimit,
		ExecStatus:  "SUCCESS",
	})
	require.NoError(t, err)
	wantTruncated := overLimit[:wantAuditCmdTextBytes-2]
	samples = append(samples, sample{id: created, summary: wantTruncated})

	for _, s := range samples {
		got, err := repo.GetAuditByID(ctx, s.id)
		require.NoError(t, err)
		requireSameCmdText(t, s.summary, got.CommandText, "audit %d: command_text must round-trip intact", s.id)
		assert.True(t, utf8.ValidString(got.CommandText))
	}

	// 审计查询 API 走的分页查询同样不截断
	items, total, err := repo.ListAudits(ctx, repository.BastionAuditFilter{DeviceUID: "NJ-R01", Limit: 50})
	require.NoError(t, err)
	require.Equal(t, len(samples), total)
	require.Len(t, items, len(samples))
	byID := make(map[int64]string, len(samples))
	for _, s := range samples {
		byID[s.id] = s.summary
	}
	for _, item := range items {
		requireSameCmdText(t, byID[item.ID], item.CommandText, "listed audit %d: command_text must round-trip intact", item.ID)
	}

	// 3. 回退到 000025 之前：列恢复 VARCHAR(1024)，超出旧列宽的行被截到 1024 字符（有损，按字符而非字节截断）
	require.NoError(t, m.Migrate(versionBeforeWiden))
	dataType, width = sshAuditCmdTextColumn(t, db)
	require.Equal(t, "character varying", dataType)
	require.Equal(t, int64(1024), width)
	for _, s := range samples {
		var stored string
		require.NoError(t, db.QueryRow("SELECT command_text FROM ssh_exec_audits WHERE id = $1", s.id).Scan(&stored))
		assert.LessOrEqual(t, len([]rune(stored)), 1024, "audit %d must fit the old column width", s.id)
		assert.True(t, strings.HasPrefix(s.summary, stored), "audit %d: rollback must keep the leading characters", s.id)
		assert.True(t, utf8.ValidString(stored))
	}

	// 旧列宽下超过 1024 字符的值会被数据库拒绝：放宽到 16KB 的应用版本必须先执行 000025 再发布
	_, err = db.Exec("UPDATE ssh_exec_audits SET command_text = $1 WHERE id = $2", strings.Repeat("c", 1025), samples[0].id)
	require.Error(t, err, "value too long for type character varying(1024)")

	// 4. 再次升级到 000025：列重新放宽为 TEXT
	require.NoError(t, m.Migrate(versionWiden))
	dataType, width = sshAuditCmdTextColumn(t, db)
	require.Equal(t, "text", dataType)
	require.Zero(t, width)
}
