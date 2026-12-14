package migrate

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/luo303/mindos/backend/internal/testsupport"
	"github.com/luo303/mindos/backend/migrations"
)

// 本文件是真实 PostgreSQL 集成测试，覆盖迁移的质量门槛：
// up → down → up、重复 up 幂等、dirty 中断识别与 force 恢复。
//
// 运行方式：先启动 compose，再设置指向"postgres 维护库"的连接串：
//
//	MINDOS_TEST_DSN="host=localhost port=5432 user=mindos password=mindos_dev_password dbname=postgres sslmode=disable"
//	go test -race -count=1 -run Integration ./internal/migrate/
//
// 未设置该变量时全部跳过（CI 之外不强制有数据库），但迁移验收必须实测通过。
// 测试会创建 mindos_migrate_test_<随机> 数据库并在结束时 DROP，不碰开发库。

// setupTestDB 创建独立测试库并返回指向它的 Runner。
// 用独立库而不是共享开发库：集成测试要执行 down（删扩展），
// 跑在开发库上会把别人正在用的环境拆掉。
func setupTestDB(t *testing.T) *Runner {
	t.Helper()
	db := testsupport.NewDatabase(t, "migrate")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("ping test db: %v", err)
	}
	return New(db, migrations.FS)
}

func applyFixtureMigrationsThrough(t *testing.T, ctx context.Context, runner *Runner, version int) {
	t.Helper()
	if err := runner.ensureTable(ctx); err != nil {
		t.Fatal(err)
	}
	migrations, err := load(runner.fsys)
	if err != nil {
		t.Fatal(err)
	}
	for _, migration := range migrations {
		if migration.version > version {
			break
		}
		if err := runner.apply(ctx, migration.version, migration.up); err != nil {
			t.Fatal(err)
		}
	}
	if status, err := runner.Version(ctx); err != nil || status.Version != version || status.Dirty {
		t.Fatalf("expected version %d clean: %+v %v", version, status, err)
	}
}

func TestLegacyApprovalRetirementIntegration(t *testing.T) {
	runner := setupTestDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	applyFixtureMigrationsThrough(t, ctx, runner, 30)
	var owner int64
	if err := runner.db.QueryRowContext(ctx, `INSERT INTO users (email, password_hash) VALUES ('retirement@example.test', 'test') RETURNING id`).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	insert := `INSERT INTO agent_approvals (owner_id, tool_name, summary, status, expires_at)
		VALUES ($1, 'create_todo', 'test', $2, now() + $3::interval)`
	for _, status := range []string{"pending", "approved"} {
		expiry := "1 day"
		if status == "approved" {
			expiry = "-1 day"
		}
		if _, err := runner.db.ExecContext(ctx, insert, owner, status, expiry); err != nil {
			t.Fatal(err)
		}
		if err := runner.Up(ctx); err == nil || !strings.Contains(err.Error(), "legacy approvals still active") {
			t.Fatalf("retirement with %s approval: %v", status, err)
		}
		if version, err := runner.Version(ctx); err != nil || !version.Dirty || version.Version != 31 {
			t.Fatalf("blocked migration should leave version 31 dirty: %+v %v", version, err)
		}
		if _, err := runner.db.ExecContext(ctx, `UPDATE agent_approvals SET status = 'completed' WHERE owner_id = $1`, owner); err != nil {
			t.Fatal(err)
		}
		if err := runner.Force(ctx, 30); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := runner.db.ExecContext(ctx, insert, owner, "pending", "-1 day"); err != nil {
		t.Fatal(err)
	}
	if err := runner.Up(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := runner.db.ExecContext(ctx, insert, owner, "pending", "1 day"); err == nil {
		t.Fatal("retired writer can still insert a pending approval")
	}
	var count int
	if err := runner.db.QueryRowContext(ctx, `SELECT count(*) FROM agent_approvals WHERE owner_id = $1`, owner).Scan(&count); err != nil || count != 3 {
		t.Fatalf("approval history changed: count=%d err=%v", count, err)
	}
}

func TestDocumentSearchSyncBackfillsExistingChunksIntegration(t *testing.T) {
	runner := setupTestDB(t)
	ctx := t.Context()
	applyFixtureMigrationsThrough(t, ctx, runner, 32)
	var owner, document int64
	if err := runner.db.QueryRowContext(ctx, `INSERT INTO users(email, password_hash)
		VALUES ('backfill@example.test', 'test') RETURNING id`).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	if err := runner.db.QueryRowContext(ctx, `INSERT INTO documents(owner_id, title, source_type, mime, content_hash, status, chunk_count)
		VALUES ($1, 'old document', 'note', 'text/plain', repeat('a', 64), 'ready', 2) RETURNING id`, owner).Scan(&document); err != nil {
		t.Fatal(err)
	}
	if _, err := runner.db.ExecContext(ctx, `INSERT INTO document_chunks(document_id, seq, content, start_offset, end_offset)
		VALUES ($1, 0, 'first chunk', 0, 11), ($1, 1, 'second chunk', 12, 24)`, document); err != nil {
		t.Fatal(err)
	}
	if err := runner.Up(ctx); err != nil {
		t.Fatal(err)
	}
	var projectionOwner, desired, applied int64
	var slots int
	var status string
	if err := runner.db.QueryRowContext(ctx, `SELECT owner_id, desired_version, applied_version, slots, status
		FROM document_search_sync WHERE document_id = $1`, document).Scan(&projectionOwner, &desired, &applied, &slots, &status); err != nil {
		t.Fatal(err)
	}
	if projectionOwner != owner || desired != 1 || applied != 0 || slots != 2 || status != "pending" {
		t.Fatalf("invalid backfill state: owner=%d desired=%d applied=%d slots=%d status=%s", projectionOwner, desired, applied, slots, status)
	}
}

func TestGitHubAccountSeparationIntegration(t *testing.T) {
	runner := setupTestDB(t)
	ctx := t.Context()
	applyFixtureMigrationsThrough(t, ctx, runner, 39)
	_, err := runner.db.ExecContext(ctx, `
		INSERT INTO users (email, password_hash) VALUES
			('local@example.test', 'fixture-hash'),
			('github@example.test', '!github-only'),
			('unbound@example.test', 'fixture-hash');
		INSERT INTO github_identities (github_user_id, user_id)
			SELECT 42, id FROM users WHERE email = 'local@example.test'
			UNION ALL SELECT 43, id FROM users WHERE email = 'github@example.test';
		INSERT INTO sessions (user_id, token_hash, expires_at)
			SELECT id, decode(lpad(id::text, 64, '0'), 'hex'), now() + interval '1 day' FROM users;
		INSERT INTO conversations (owner_id, title)
			SELECT id, 'Original workspace' FROM users WHERE email = 'local@example.test';
		INSERT INTO oauth_flows (state_hash, purpose, binding_hash, payload, expires_at)
			SELECT decode(lpad(n::text, 64, '0'), 'hex'), purpose, decode(repeat('00', 32), 'hex'),
				decode('00', 'hex'), now() + interval '1 day'
			FROM (VALUES (1, 'github_link'), (2, 'github_login'), (3, 'mcp_authorize')) AS flows(n, purpose)`)
	if err != nil {
		t.Fatal(err)
	}
	if err := runner.Up(ctx); err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct {
		query string
		want  int
	}{
		{"SELECT count(*) FROM users", 3},
		{"SELECT count(*) FROM github_identities WHERE github_user_id = 42", 0},
		{"SELECT count(*) FROM github_identities i JOIN users u ON u.id = i.user_id WHERE github_user_id = 43 AND u.email = 'github@example.test'", 1},
		{"SELECT count(*) FROM sessions s JOIN users u ON u.id = s.user_id WHERE u.email = 'local@example.test'", 0},
		{"SELECT count(*) FROM sessions", 2},
		{"SELECT count(*) FROM conversations c JOIN users u ON u.id = c.owner_id WHERE u.email = 'local@example.test' AND c.title = 'Original workspace'", 1},
		{"SELECT count(*) FROM oauth_flows WHERE purpose = 'github_link'", 0},
		{"SELECT count(*) FROM oauth_flows", 2},
	} {
		var count int
		if err := runner.db.QueryRowContext(ctx, check.query).Scan(&count); err != nil || count != check.want {
			t.Fatalf("%s: count=%d, want %d, err=%v", check.query, count, check.want, err)
		}
	}

	// 0041/0042 与本测试无关，先回溯到 0040，让下面每一步 Down 都落在 0040 上。
	// 不这样做的话，单次 Down 只回滚链式靠后的迁移（41/42），测不到 0040 的行为。
	rollbackTo := func(v int) {
		t.Helper()
		for {
			st, err := runner.Version(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if st.Version <= v {
				break
			}
			if err := runner.Down(ctx); err != nil {
				t.Fatalf("down to %d: %v", v, err)
			}
		}
	}

	rollbackTo(40)
	if err := runner.Down(ctx); err != nil {
		t.Fatalf("rollback with unique emails: %v", err)
	}
	if _, err := runner.db.ExecContext(ctx, `INSERT INTO users (email, password_hash) VALUES ('local@example.test', '!github-only')`); err == nil {
		t.Fatal("rollback did not restore the global email uniqueness constraint")
	}
	if err := runner.Up(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := runner.db.ExecContext(ctx, `INSERT INTO users (email, password_hash) VALUES ('local@example.test', '!github-only')`); err != nil {
		t.Fatalf("same email across login types: %v", err)
	}
	rollbackTo(40)
	if err := runner.Down(ctx); err == nil || !strings.Contains(err.Error(), "duplicate account emails") {
		t.Fatalf("rollback with duplicate emails: %v", err)
	}
	var count int
	if err := runner.db.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE email = 'local@example.test'`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("rollback changed account data: count=%d err=%v", count, err)
	}
}

func TestSchemaCommentsIntegration(t *testing.T) {
	runner := setupTestDB(t)
	ctx := t.Context()
	if err := runner.Up(ctx); err != nil {
		t.Fatalf("Up: %v", err)
	}

	rows, err := runner.db.QueryContext(ctx, `
		WITH app_tables AS (
			SELECT c.oid, format('%I.%I', n.nspname, c.relname) AS table_name
			FROM pg_class c
			JOIN pg_namespace n ON n.oid = c.relnamespace
			WHERE c.relkind IN ('r', 'p')
			AND n.nspname <> 'information_schema' AND n.nspname !~ '^pg_'
			AND NOT EXISTS (
				SELECT 1 FROM pg_depend d
				WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.deptype = 'e'
			)
		)
		SELECT table_name AS object_name
		FROM app_tables
		WHERE COALESCE(obj_description(oid, 'pg_class'), '') !~ '[^[:space:]]'
		UNION ALL
		SELECT t.table_name || '.' || quote_ident(a.attname)
		FROM app_tables t
		JOIN pg_attribute a ON a.attrelid = t.oid
		WHERE a.attnum > 0 AND NOT a.attisdropped
		AND COALESCE(col_description(t.oid, a.attnum), '') !~ '[^[:space:]]'
		ORDER BY object_name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		t.Errorf("missing database comment: %s", name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestUpDownUpIntegration(t *testing.T) {
	runner := setupTestDB(t)
	ctx := context.Background()

	// 从未迁移过：Version 不报错误返回零值。
	st, err := runner.Version(ctx)
	if err != nil {
		t.Fatalf("Version on fresh db: %v", err)
	}
	if st.Version != 0 || st.Dirty {
		t.Fatalf("fresh db status = %+v, want zero", st)
	}

	// 回归：表已建但没有记录（ensureTable 之后、第一条迁移之前）也必须等于
	// "从未迁移"。早期实现只把"表不存在"当零值，漏了 QueryRow 的 ErrNoRows，
	// 导致空库首次 up 直接失败：Up 先建表再查版本，每次都撞在 ErrNoRows 上。
	if err := runner.ensureTable(ctx); err != nil {
		t.Fatalf("ensureTable: %v", err)
	}
	st, err = runner.Version(ctx)
	if err != nil {
		t.Fatalf("Version on empty schema_migrations: %v", err)
	}
	if st.Version != 0 || st.Dirty {
		t.Fatalf("empty schema_migrations status = %+v, want zero", st)
	}

	// up：应用到最新版本。
	if err := runner.Up(ctx); err != nil {
		t.Fatalf("Up: %v", err)
	}
	st, err = runner.Version(ctx)
	if err != nil {
		t.Fatalf("Version after up: %v", err)
	}
	latest, err := runner.Latest()
	if err != nil {
		t.Fatalf("Latest: %v", err)
	}
	if st.Version != latest || st.Dirty {
		t.Fatalf("after up = %+v, want version %d clean", st, latest)
	}

	// 重复 up 幂等：不报错、版本不变。
	if err := runner.Up(ctx); err != nil {
		t.Fatalf("second Up should be no-op: %v", err)
	}
	st, _ = runner.Version(ctx)
	if st.Version != latest {
		t.Fatalf("version changed after no-op up: %d", st.Version)
	}

	// down 的语义是"回滚最近一个"（与 CLI 帮助、README 一致），所以这里逐个回滚到 0。
	// 原来只调一次就断言归零，在只有一个迁移时恰好成立；迁移数增加后必然失败，
	// 而这条用例要求 MINDOS_TEST_DSN，平时不跑就发现不了。
	before, _ := runner.Version(ctx)
	if err := runner.Down(ctx); err != nil {
		t.Fatalf("Down: %v", err)
	}
	st, err = runner.Version(ctx)
	if err != nil {
		t.Fatalf("Version after down: %v", err)
	}
	if st.Version != before.Version-1 {
		t.Fatalf("one down moved version %d → %d, want exactly one step back", before.Version, st.Version)
	}

	// 剩下的逐个回滚，验证每个 down 脚本都能真的把结构拆干净。
	for st.Version > 0 {
		if err := runner.Down(ctx); err != nil {
			t.Fatalf("Down at version %d: %v", st.Version, err)
		}
		if st, err = runner.Version(ctx); err != nil {
			t.Fatalf("Version after down: %v", err)
		}
	}
	if st.Version != 0 {
		t.Fatalf("after rolling back all, version = %d, want 0", st.Version)
	}

	// 再 up 回到最新（空库 up→down→up 的完整循环）。
	if err := runner.Up(ctx); err != nil {
		t.Fatalf("Up again: %v", err)
	}
	st, _ = runner.Version(ctx)
	if st.Version != latest || st.Dirty {
		t.Fatalf("after re-up = %+v, want version %d clean", st, latest)
	}

	// 验证 0001 迁移真的启用了扩展（而不只是版本号写对了）。
	var extExists bool
	row := runner.db.QueryRowContext(ctx,
		"SELECT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'vector')")
	if err := row.Scan(&extExists); err != nil {
		t.Fatalf("check extension: %v", err)
	}
	if !extExists {
		t.Fatal("pgvector extension should be enabled after up")
	}
}

func TestTrustedAllPolicyDowngradeIntegration(t *testing.T) {
	runner := setupTestDB(t)
	ctx := context.Background()
	if err := runner.Up(ctx); err != nil {
		t.Fatalf("Up: %v", err)
	}
	owner := testsupport.NewUser(t, testsupport.NewGorm(t, runner.db), "mcp-first@test.local")
	var connectionID int64
	if err := runner.db.QueryRowContext(ctx,
		`INSERT INTO mcp_connections (owner_id, name, endpoint) VALUES ($1, 'fixture', 'https://example.com/mcp') RETURNING id`,
		owner).Scan(&connectionID); err != nil {
		t.Fatalf("insert connection: %v", err)
	}
	var toolID int64
	if err := runner.db.QueryRowContext(ctx,
		`INSERT INTO mcp_tools (owner_id, connection_id, name, description, input_schema, fingerprint, policy)
		 VALUES ($1, $2, 'write', '', '{}'::jsonb, repeat('a', 64), 'trusted_all') RETURNING id`,
		owner, connectionID).Scan(&toolID); err != nil {
		t.Fatalf("insert trusted_all tool: %v", err)
	}
	if err := runner.Down(ctx); err != nil {
		t.Fatalf("Down 0044: %v", err)
	}
	var policy string
	if err := runner.db.QueryRowContext(ctx, `SELECT policy FROM mcp_tools WHERE id = $1`, toolID).Scan(&policy); err != nil {
		t.Fatalf("read downgraded policy: %v", err)
	}
	if policy != "approval_required" {
		t.Fatalf("downgraded policy = %q, want approval_required", policy)
	}
	if _, err := runner.db.ExecContext(ctx, `UPDATE mcp_tools SET policy = 'trusted_all' WHERE id = $1`, toolID); err == nil {
		t.Fatal("old policy constraint still accepted trusted_all")
	}
}

// TestAIReaderMigrationIntegration 验证 0014 的角色、策略与列授权真的生效，
// 并验证 down 只拆本库的策略/授权、不删共享角色。
func TestAIReaderMigrationIntegration(t *testing.T) {
	runner := setupTestDB(t)
	ctx := context.Background()

	if err := runner.Up(ctx); err != nil {
		t.Fatalf("Up: %v", err)
	}

	mustBool := func(query string) bool {
		t.Helper()
		var value bool
		if err := runner.db.QueryRowContext(ctx, query).Scan(&value); err != nil {
			t.Fatalf("query %q: %v", query, err)
		}
		return value
	}

	var super, bypass bool
	if err := runner.db.QueryRowContext(ctx,
		`SELECT rolsuper, rolbypassrls FROM pg_roles WHERE rolname = 'mindos_ai_reader'`,
	).Scan(&super, &bypass); err != nil {
		t.Fatalf("read role: %v", err)
	}
	if super || bypass {
		t.Fatalf("role attrs = super:%v bypass:%v, want both false", super, bypass)
	}

	var policies int
	if err := runner.db.QueryRowContext(ctx,
		`SELECT count(*) FROM pg_policies WHERE tablename IN ('documents', 'document_chunks')`,
	).Scan(&policies); err != nil {
		t.Fatalf("count policies: %v", err)
	}
	if policies != 2 {
		t.Fatalf("policies = %d, want 2", policies)
	}

	if !mustBool(`SELECT has_column_privilege('mindos_ai_reader', 'public.documents', 'title', 'SELECT')`) {
		t.Error("documents.title should be readable")
	}
	if mustBool(`SELECT has_column_privilege('mindos_ai_reader', 'public.documents', 'content', 'SELECT')`) {
		t.Error("documents.content must not be readable")
	}
	if mustBool(`SELECT has_column_privilege('mindos_ai_reader', 'public.document_chunks', 'content', 'SELECT')`) {
		t.Error("document_chunks.content must not be readable")
	}
	if mustBool(`SELECT has_function_privilege('mindos_ai_reader', 'pg_catalog.set_config(text,text,boolean)', 'EXECUTE')`) {
		t.Error("set_config must not be executable")
	}

	// 回滚到 0013（0014 之前）：0015 的会话表也要先退掉，
	// 否则 0014 的 down 还没执行。
	for {
		st, err := runner.Version(ctx)
		if err != nil {
			t.Fatalf("Version: %v", err)
		}
		if st.Version <= 13 {
			break
		}
		if err := runner.Down(ctx); err != nil {
			t.Fatalf("Down at %d: %v", st.Version, err)
		}
	}
	if err := runner.db.QueryRowContext(ctx,
		`SELECT count(*) FROM pg_policies WHERE tablename IN ('documents', 'document_chunks')`,
	).Scan(&policies); err != nil {
		t.Fatalf("count policies after down: %v", err)
	}
	if policies != 0 {
		t.Fatalf("policies after down = %d, want 0", policies)
	}
	if mustBool(`SELECT has_column_privilege('mindos_ai_reader', 'public.documents', 'title', 'SELECT')`) {
		t.Error("column privilege should be revoked by down")
	}
	// 角色是集群级的：down 不删它，否则别的库还在引用时会直接失败。
	if !mustBool(`SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'mindos_ai_reader')`) {
		t.Error("role should survive down; cleanup is manual after all databases are down")
	}

	if err := runner.Up(ctx); err != nil {
		t.Fatalf("Up again: %v", err)
	}
}

// TestDirtyRecoveryIntegration 覆盖"迁移中断"场景：
// 手工把版本标记弄脏，验证 Up 拒绝执行、Force 能恢复、恢复后可继续。
func TestDirtyRecoveryIntegration(t *testing.T) {
	runner := setupTestDB(t)
	ctx := context.Background()

	if err := runner.Up(ctx); err != nil {
		t.Fatalf("Up: %v", err)
	}
	latest, _ := runner.Latest()

	// 模拟"执行到一半崩溃"：version 标记为 dirty。
	// 用不存在的版本号 999，验证报错信息能原样带回这个版本。
	if _, err := runner.db.ExecContext(ctx,
		`INSERT INTO schema_migrations (version, dirty) VALUES (999, true)`); err != nil {
		t.Fatalf("simulate dirty: %v", err)
	}

	st, err := runner.Version(ctx)
	if err != nil {
		t.Fatalf("Version with dirty: %v", err)
	}
	if !st.Dirty || st.Version != 999 {
		t.Fatalf("dirty status = %+v, want version 999 dirty", st)
	}

	// dirty 状态下 up / down 都必须拒绝，而不是带着脏标记继续跑。
	if err := runner.Up(ctx); err == nil {
		t.Fatal("Up should refuse while dirty")
	} else if !strings.Contains(err.Error(), "999") {
		t.Fatalf("dirty error should name version 999: %v", err)
	}
	if err := runner.Down(ctx); err == nil {
		t.Fatal("Down should refuse while dirty")
	}

	// 恢复路径一：确认结构实际完整后 force 到真实版本。
	if err := runner.Force(ctx, latest); err != nil {
		t.Fatalf("Force: %v", err)
	}
	st, err = runner.Version(ctx)
	if err != nil {
		t.Fatalf("Version after force: %v", err)
	}
	if st.Version != latest || st.Dirty {
		t.Fatalf("after force = %+v, want version %d clean", st, latest)
	}

	// 恢复后一切照常：up 是幂等空操作。
	if err := runner.Up(ctx); err != nil {
		t.Fatalf("Up after recovery: %v", err)
	}
}

// TestForceToZeroIntegration 验证 force 0 把库恢复到"从未迁移"状态。
func TestForceToZeroIntegration(t *testing.T) {
	runner := setupTestDB(t)
	ctx := context.Background()

	if err := runner.Up(ctx); err != nil {
		t.Fatalf("Up: %v", err)
	}
	if err := runner.Force(ctx, 0); err != nil {
		t.Fatalf("Force 0: %v", err)
	}
	st, err := runner.Version(ctx)
	if err != nil {
		t.Fatalf("Version: %v", err)
	}
	if st.Version != 0 || st.Dirty {
		t.Fatalf("after force 0 = %+v, want zero", st)
	}
}
