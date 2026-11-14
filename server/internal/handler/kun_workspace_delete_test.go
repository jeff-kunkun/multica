package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/multica-ai/multica/server/internal/testutil"
)

func requireKunDeleteTables(t *testing.T) {
	t.Helper()
	for table := range kunWorkspaceDeletionManifest {
		var exists bool
		dbfx.QueryRow(t, `SELECT to_regclass($1) IS NOT NULL`, table).Scan(&exists)
		if !exists {
			t.Skipf("patch schema not installed: %s absent", table)
		}
	}
}

func assertKunDeleteWorkspace(t *testing.T, h *Handler, workspaceID string) {
	t.Helper()
	w := httptest.NewRecorder()
	req := withURLParam(newRequest("DELETE", "/api/workspaces/"+workspaceID, nil), "id", workspaceID)
	h.DeleteWorkspace(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
}

// Exercise the real handler and all three task ownership paths, including
// inputs which were already orphaned before this workspace was deleted.
func TestKunWorkspaceDeleteSweepsPatchTables(t *testing.T) {
	if testPool == nil {
		t.Skip("database not available")
	}
	requireKunDeleteTables(t)
	lockRollupSingleton(t)
	setWorkspaceDeleteLockTimeoutForTest(t, 2*time.Second)
	// This fixture supplies runtimes for every completed task and creates two
	// dedicated workspaces. The random suffix keeps its cleanup test-owned.
	f := newWorkspaceDeletePathFixture(t, "kun-"+uuid.NewString())

	type rowCheck struct {
		table, id string
		keep      bool
	}
	var checks []rowCheck
	for _, ws := range []string{f.victimID, f.neighbourID} {
		keep := ws == f.neighbourID
		issueProgress := dbfx.Insert(t, "issue_progress", testutil.Cols{
			"workspace_id": ws, "issue_id": uuid.NewString(), "text": "p", "source": "cli", "author_type": "member",
		})
		chatProgress := dbfx.Insert(t, "chat_session_progress", testutil.Cols{
			"workspace_id": ws, "chat_session_id": uuid.NewString(), "text": "p", "source": "cli", "author_type": "member",
		})
		repo := dbfx.Insert(t, "kun_repo_connection", testutil.Cols{
			"workspace_id": ws, "repo_key": "delete-test", "repo_url": "u", "provider": "gitlab", "instance_url": "i", "access_token": []byte{0},
		})
		checks = append(checks, rowCheck{"issue_progress", issueProgress, keep}, rowCheck{"chat_session_progress", chatProgress, keep}, rowCheck{"kun_repo_connection", repo, keep})
	}
	victimAudit := dbfx.Insert(t, "password_reset_audit", testutil.Cols{"user_id": testUserID, "method": "admin", "workspace_id": f.victimID})
	neighbourAudit := dbfx.Insert(t, "password_reset_audit", testutil.Cols{"user_id": testUserID, "method": "admin", "workspace_id": f.neighbourID})

	orphanTask := uuid.NewString()
	for _, task := range []string{f.taskViaAgent, f.taskViaIssue, f.taskViaRuntime, f.neighbourTask, orphanTask} {
		input := dbfx.Insert(t, "kun_run_input", testutil.Cols{
			"id": uuid.NewString(), "task_id": task, "author_id": testUserID, "client_request_id": uuid.NewString(), "mode": "supplement", "content": "x",
		})
		dbfx.InsertNoID(t, "kun_run_input_capability", testutil.Cols{
			"task_id": task, "expires_at": testutil.Raw("now()+interval '1 minute'"),
		}, "task_id=$1", task)
		checks = append(checks, rowCheck{"kun_run_input", input, task == f.neighbourTask || task == orphanTask})
	}

	user := dbfx.User(t, "kun delete user", uuid.NewString()+"@delete.test")
	dbfx.Member(t, f.victimID, user, "member")
	dbfx.InsertNoID(t, "user_password_credential", testutil.Cols{
		"user_id": user, "username": uuid.NewString(), "password_hash": "delete-test",
	}, "user_id=$1", user)
	fingerprint := []byte(uuid.NewString())
	dbfx.InsertNoID(t, "signup_totp_used_step", testutil.Cols{
		"secret_fingerprint": fingerprint, "step": int64(1),
	}, "secret_fingerprint=$1 AND step=1", fingerprint)

	assertKunDeleteWorkspace(t, testHandler, f.victimID)
	for _, c := range checks {
		if exists := rowExists(t, c.table, c.id); exists != c.keep {
			t.Errorf("%s row %s exists=%v, want %v", c.table, c.id, exists, c.keep)
		}
	}
	for _, task := range []string{f.taskViaAgent, f.taskViaIssue, f.taskViaRuntime, f.neighbourTask, orphanTask} {
		want := 0
		if task == f.neighbourTask || task == orphanTask {
			want = 1
		}
		if n := dbfx.Count(t, `SELECT count(*) FROM kun_run_input_capability WHERE task_id=$1`, task); n != want {
			t.Errorf("capability for task %s: got %d want %d", task, n, want)
		}
		if task != orphanTask && rowExists(t, "agent_task_queue", task) != (task == f.neighbourTask) {
			t.Errorf("unexpected task survival: %s", task)
		}
	}
	if n := dbfx.Count(t, `SELECT count(*) FROM password_reset_audit WHERE id=$1 AND workspace_id IS NULL AND user_id=$2`, victimAudit, testUserID); n != 1 {
		t.Error("victim audit was not retained and detached")
	}
	if n := dbfx.Count(t, `SELECT count(*) FROM password_reset_audit WHERE id=$1 AND workspace_id=$2`, neighbourAudit, f.neighbourID); n != 1 {
		t.Error("neighbour audit was changed")
	}
	if n := dbfx.Count(t, `SELECT count(*) FROM user_password_credential WHERE user_id=$1 AND password_hash='delete-test'`, user); n != 1 {
		t.Error("user credential was changed")
	}
	if n := dbfx.Count(t, `SELECT count(*) FROM signup_totp_used_step WHERE secret_fingerprint=$1 AND step=1`, fingerprint); n != 1 {
		t.Error("consumed signup TOTP step was changed")
	}
	if rowExists(t, "workspace", f.victimID) || !rowExists(t, "workspace", f.neighbourID) {
		t.Error("unexpected workspace survival")
	}
}

// A transaction-local copy lets us test the singleton's detach policy without
// modifying or replacing an existing instance credential in the test database.
func TestKunWorkspaceDeleteDetachesAppCredential(t *testing.T) {
	if testPool == nil {
		t.Skip("database not available")
	}
	requireKunDeleteTables(t)
	ctx := context.Background()
	for _, owned := range []bool{true, false} {
		t.Run(map[bool]string{true: "owned", false: "neighbour"}[owned], func(t *testing.T) {
			tx, err := testPool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			if _, err := tx.Exec(ctx, `CREATE TEMP TABLE github_app_credential (LIKE public.github_app_credential INCLUDING ALL) ON COMMIT DROP`); err != nil {
				t.Fatal(err)
			}
			victim, owner := uuid.NewString(), uuid.NewString()
			if owned {
				owner = victim
			}
			if _, err := tx.Exec(ctx, `INSERT INTO github_app_credential(app_id,slug,name,html_url,manage_url,private_key,webhook_secret,client_secret,workspace_id)
VALUES(1,'s','n','u','m',$1,$1,$1,$2)`, []byte{42}, owner); err != nil {
				t.Fatal(err)
			}
			if err := deleteKunPatchWorkspaceRows(ctx, tx, parseUUID(victim)); err != nil {
				t.Fatal(err)
			}
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM github_app_credential WHERE app_id=1 AND private_key=$1 AND webhook_secret=$1 AND client_secret=$1
AND (($2::boolean AND workspace_id IS NULL) OR (NOT $2::boolean AND workspace_id=$3))`, []byte{42}, owned, owner).Scan(&n); err != nil || n != 1 {
				t.Fatalf("credential detach/preservation: count=%d error=%v", n, err)
			}
		})
	}
}

// A post-install owner without the frozen D21 grants must not delete retained
// history wholesale. The real kun_d21_write tables/functions from install.sql
// are created inside a rolled-back transaction (grants inserted directly; the
// snapshot derivation is covered by TestKunHistoricalWrite), and the handler
// reads and deletes through that transaction.
func TestKunWorkspaceDeleteHistoricalGate(t *testing.T) {
	if testPool == nil {
		t.Skip("database not available")
	}
	var installed bool
	dbfx.QueryRow(t, `SELECT to_regnamespace('kun_d21') IS NOT NULL OR to_regnamespace('kun_d21_write') IS NOT NULL`).Scan(&installed)
	if installed {
		t.Skip("D21 schema already present; this test installs its own copy")
	}
	install, err := os.ReadFile("../../kunpatch-d21-write/install.sql")
	if err != nil {
		t.Fatal(err)
	}
	ddl := regexp.MustCompile(`(?s)CREATE (?:TABLE kun_d21_write\.\w+ \(.*?\n\);|FUNCTION kun_d21_write\..*?\$\$;)`).FindAllString(string(install), -1)
	if len(ddl) != 4 {
		t.Fatalf("install.sql: found %d of 2 tables + 2 functions", len(ddl))
	}
	lockRollupSingleton(t)
	setWorkspaceDeleteLockTimeoutForTest(t, 2*time.Second)
	f := newWorkspaceDeletePathFixture(t, "d21-"+uuid.NewString())
	project := dbfx.Project(t, "d21 retained project", testutil.Cols{"workspace_id": f.victimID})

	ctx := context.Background()
	tx, err := testPool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%v\nSQL: %s", err, sql)
		}
	}
	count := func(sql string, args ...any) int {
		t.Helper()
		var n int
		if err := tx.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatalf("%v\nSQL: %s", err, sql)
		}
		return n
	}
	exec(`CREATE SCHEMA kun_d21; CREATE TABLE kun_d21.visibility_before(tbl text,id uuid,visibility text); CREATE SCHEMA kun_d21_write;
` + strings.Join(ddl, "\n"))
	// Retained: the victim's issue and project, and a neighbour issue nobody
	// here holds a grant on (it must not block the victim's deletion).
	for _, o := range [][3]string{{"issue", f.victimIssue, f.victimID}, {"project", project, f.victimID}, {"issue", f.neighbourIssue, f.neighbourID}} {
		exec(`INSERT INTO kun_d21_write.objects VALUES($1,$2,$3)`, o[0], o[1], o[2])
		exec(`INSERT INTO kun_d21.visibility_before VALUES($1,$2,'private')`, o[0], o[1])
	}
	// Any committed side effect before the gate would show up here.
	exec(`INSERT INTO cloud_agent_connection(workspace_id,provider,owner_id,token_id,config_encrypted) VALUES($1,'qoder_cloud',$2,gen_random_uuid(),'')`, f.victimID, testUserID)

	h := *testHandler
	h.DB, h.TxStarter = tx, tx
	deleteVictim := func() int {
		w := httptest.NewRecorder()
		h.DeleteWorkspace(w, withURLParam(newRequest("DELETE", "/api/workspaces/"+f.victimID, nil), "id", f.victimID))
		return w.Code
	}

	// testUserID is the victim's current owner but has no historical grant,
	// i.e. an owner added or promoted after installation.
	for _, grant := range []string{"", f.victimIssue} {
		if grant != "" {
			exec(`INSERT INTO kun_d21_write.grants VALUES('issue',$1,$2,false)`, grant, testUserID)
		}
		if code := deleteVictim(); code != http.StatusForbidden {
			t.Fatalf("grant %q: delete = %d, want 403", grant, code)
		}
		if count(`SELECT count(*) FROM workspace WHERE id=$1`, f.victimID) != 1 ||
			count(`SELECT count(*) FROM issue WHERE id=$1`, f.victimIssue) != 1 ||
			count(`SELECT count(*) FROM cloud_agent_connection WHERE workspace_id=$1 AND enabled AND status='starting'`, f.victimID) != 1 {
			t.Fatalf("grant %q: denied delete changed workspace data", grant)
		}
	}

	// The write grant on every retained victim object (what deleting each one
	// individually needs) is enough; management is not required.
	exec(`DELETE FROM cloud_agent_connection WHERE workspace_id=$1`, f.victimID)
	exec(`INSERT INTO kun_d21_write.grants VALUES('project',$1,$2,false)`, project, testUserID)
	if code := deleteVictim(); code != http.StatusNoContent {
		t.Fatalf("fully granted delete = %d, want 204", code)
	}
	if count(`SELECT count(*) FROM workspace WHERE id=$1`, f.victimID) != 0 ||
		count(`SELECT count(*) FROM workspace WHERE id=$1`, f.neighbourID) != 1 ||
		count(`SELECT count(*) FROM issue WHERE id=$1`, f.neighbourIssue) != 1 {
		t.Fatal("granted delete did not remove exactly the victim workspace")
	}
}

// Hide optional tables only inside a rolled-back transaction. The handler uses
// a nested transaction/savepoint, so it exercises real SQL (including commit)
// while leaving the shared schema and existing patch rows unchanged afterward.
func TestKunWorkspaceDeleteWithMissingPatchTables(t *testing.T) {
	if testPool == nil {
		t.Skip("database not available")
	}
	lockRollupSingleton(t)
	setWorkspaceDeleteLockTimeoutForTest(t, 2*time.Second)
	for _, all := range []bool{true, false} {
		t.Run(map[bool]string{true: "official_only", false: "one_optional_table_absent"}[all], func(t *testing.T) {
			f := newWorkspaceDeletePathFixture(t, "missing-"+uuid.NewString())
			ctx := context.Background()
			tx, err := testPool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			for table := range kunWorkspaceDeletionManifest {
				if !all && table != "kun_run_input" {
					continue
				}
				var exists bool
				if err := tx.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, table).Scan(&exists); err != nil {
					t.Fatal(err)
				}
				if exists {
					if _, err := tx.Exec(ctx, "ALTER TABLE "+pgx.Identifier{table}.Sanitize()+" RENAME TO "+pgx.Identifier{"kun_delete_hidden_" + table}.Sanitize()); err != nil {
						t.Fatal(err)
					}
				}
			}
			var hasCapability bool
			if err := tx.QueryRow(ctx, `SELECT to_regclass('kun_run_input_capability') IS NOT NULL`).Scan(&hasCapability); err != nil {
				t.Fatal(err)
			}
			if hasCapability {
				if _, err := tx.Exec(ctx, `INSERT INTO kun_run_input_capability(task_id,expires_at) VALUES($1,now())`, f.taskViaIssue); err != nil {
					t.Fatal(err)
				}
			}
			h := *testHandler
			h.TxStarter = tx
			assertKunDeleteWorkspace(t, &h, f.victimID)
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM workspace WHERE id=$1`, f.victimID).Scan(&n); err != nil || n != 0 {
				t.Fatalf("workspace deletion: count=%d error=%v", n, err)
			}
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM agent_task_queue WHERE id=$1`, f.neighbourTask).Scan(&n); err != nil || n != 1 {
				t.Fatalf("neighbour survival: count=%d error=%v", n, err)
			}
			if hasCapability {
				if err := tx.QueryRow(ctx, `SELECT count(*) FROM kun_run_input_capability WHERE task_id=$1`, f.taskViaIssue).Scan(&n); err != nil || n != 0 {
					t.Fatalf("remaining optional table cleanup: count=%d error=%v", n, err)
				}
			}
		})
	}
}
