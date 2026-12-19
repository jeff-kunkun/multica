package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/multica-ai/multica/server/internal/analytics"
	"github.com/multica-ai/multica/server/internal/events"
	"github.com/multica-ai/multica/server/internal/middleware"
	"github.com/multica-ai/multica/server/internal/service"
	"github.com/multica-ai/multica/server/internal/testutil"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

// Synthetic migrated-shape fixture on an isolated PostgreSQL instance. The
// offline installer needs exclusive database access, so run this suite alone.
// The ledger/checkpoint shim represents the migration precondition; these tests
// cover snapshot derivation and handlers, not a real-data migration.
func TestKunHistoricalWrite(t *testing.T) {
	if os.Getenv("MULTICA_KUN_D21_SYNTHETIC") != "1" {
		t.Skip("requires isolated synthetic PG17; run bash run-tests.sh")
	}
	ctx := context.Background()
	t.Setenv("MULTICA_KUN_WORKSPACE_CHAT_READ", "1")
	var hadModules, hadShares bool
	dbfx.QueryRow(t, `SELECT to_regclass('public.workspace_module_visibility') IS NOT NULL,to_regclass('public.resource_share') IS NOT NULL`).Scan(&hadModules, &hadShares)
	dbfx.Exec(t, `ALTER TABLE project ADD COLUMN IF NOT EXISTS created_by uuid;
 CREATE TABLE IF NOT EXISTS workspace_module_visibility(workspace_id uuid,module text,visibility text,project_id uuid);
 CREATE TABLE IF NOT EXISTS resource_share(workspace_id uuid,resource_type text,resource_id text,member_id uuid);
 CREATE SCHEMA kun_d21;
 CREATE TABLE kun_d21.state(step text); INSERT INTO kun_d21.state VALUES('complete');
 CREATE TABLE kun_d21.visibility_before(tbl text,id uuid,visibility text);
 CREATE FUNCTION kun_d21.digest_diff(text) RETURNS SETOF text LANGUAGE sql AS 'SELECT NULL::text WHERE false';`)
	t.Cleanup(func() {
		if _, err := testPool.Exec(ctx, `ROLLBACK; DROP SCHEMA IF EXISTS kun_d21_write CASCADE; DROP SCHEMA IF EXISTS kun_d21 CASCADE`); err != nil {
			t.Error("history cleanup failed")
		}
		if !hadModules {
			if _, err := testPool.Exec(ctx, `DROP TABLE public.workspace_module_visibility`); err != nil {
				t.Error(err)
			}
		}
		if !hadShares {
			if _, err := testPool.Exec(ctx, `DROP TABLE public.resource_share`); err != nil {
				t.Error(err)
			}
		}
	})
	author := dbfx.User(t, "D21 author", uuid.NewString()+"@example.test")
	reader := dbfx.User(t, "D21 reader", uuid.NewString()+"@example.test")
	admin := dbfx.User(t, "D21 admin", uuid.NewString()+"@example.test")
	shared := dbfx.User(t, "D21 prior writer", uuid.NewString()+"@example.test")
	for _, u := range []string{author, reader, shared} {
		dbfx.Member(t, testWorkspaceID, u, "member")
	}
	dbfx.Member(t, testWorkspaceID, admin, "admin")
	p := dbfx.Project(t, "original project", testutil.Cols{"created_by": author, "creator_type": "member", "creator_id": author, "lead_type": "member", "lead_id": author})
	issue := dbfx.Issue(t, "original private issue", testutil.Cols{"project_id": p, "creator_id": author})
	sharedIssue := dbfx.Issue(t, "original shared issue", testutil.Cols{"project_id": p, "creator_id": author})
	shadowIssue := dbfx.Issue(t, "another member private child", testutil.Cols{"creator_id": reader, "project_id": p})
	leadOnlyProject := dbfx.Project(t, "lead is not creator", testutil.Cols{"created_by": author, "creator_type": "member", "creator_id": author, "lead_type": "member", "lead_id": shared})
	assignedIssue := dbfx.Issue(t, "old assigned private", testutil.Cols{"creator_id": author, "assignee_type": "member", "assignee_id": shared, "project_id": p})
	memberProject := dbfx.Project(t, "old project membership", testutil.Cols{"created_by": author})
	dbfx.Exec(t, `INSERT INTO project_member(project_id,workspace_id,user_id,added_by) VALUES($1,$2,$3,$4)`, memberProject, testWorkspaceID, shared, author)
	memberIssue := dbfx.Issue(t, "old project member issue", testutil.Cols{"creator_id": author, "project_id": memberProject})
	comment := dbfx.Insert(t, "comment", testutil.Cols{"workspace_id": testWorkspaceID, "issue_id": issue, "author_type": "member", "author_id": author, "content": "original comment"})
	att := dbfx.Insert(t, "attachment", testutil.Cols{"workspace_id": testWorkspaceID, "issue_id": issue, "uploader_type": "member", "uploader_id": reader, "filename": "test.txt", "url": "/uploads/test.txt", "content_type": "text/plain", "size_bytes": 1})
	dbfx.Exec(t, `INSERT INTO resource_share VALUES($1,'issue',$2,$3)`, testWorkspaceID, sharedIssue, shared)
	dbfx.Exec(t, `INSERT INTO kun_d21.visibility_before SELECT 'issue',id,'workspace' FROM issue; INSERT INTO kun_d21.visibility_before SELECT 'project',id,'workspace' FROM project`)
	dbfx.Exec(t, `UPDATE kun_d21.visibility_before SET visibility='private' WHERE id=ANY($1::uuid[])`, []string{issue, p, assignedIssue, shadowIssue})
	dbfx.Exec(t, `UPDATE kun_d21.visibility_before SET visibility='project' WHERE id=ANY($1::uuid[])`, []string{sharedIssue, memberProject, memberIssue})
	chatAgent := dbfx.Agent(t, "old chat agent", handlerTestRuntimeID(t), testutil.Cols{"owner_id": author, "visibility": "private"})
	chat := dbfx.ChatSession(t, chatAgent, testutil.Cols{"creator_id": author, "project_id": p})
	message := dbfx.Insert(t, "chat_message", testutil.Cols{"chat_session_id": chat, "role": "assistant", "content": "retained old chat"})
	install, err := os.ReadFile("../../kunpatch-d21-write/install.sql")
	if err != nil {
		t.Fatal(err)
	}
	testPool.Reset()
	if _, err := testPool.Exec(ctx, string(install)); err != nil {
		testPool.Exec(ctx, "ROLLBACK")
		t.Fatalf("install: %v", err)
	}
	t.Run("D19 link read preserves D21 historical write boundary", func(t *testing.T) {
		f := newKunLinkFixture(t)
		// Model a retained private target after D21 widened live reads. The
		// source run is new; only its linked target belongs to the old snapshot.
		dbfx.Exec(t, `INSERT INTO kun_d21.visibility_before(tbl,id,visibility) VALUES('issue',$1,'private')`, f.issue)
		dbfx.Exec(t, `INSERT INTO kun_d21_write.objects(kind,id,workspace_id) VALUES('issue',$1,$2)`, f.issue, f.ws)
		t.Cleanup(func() {
			dbfx.Exec(t, `DELETE FROM kun_d21_write.objects WHERE kind='issue' AND id=$1`, f.issue)
			dbfx.Exec(t, `DELETE FROM kun_d21.visibility_before WHERE tbl='issue' AND id=$1`, f.issue)
		})
		// The originator was not a prior writer, so there is no historical grant.
		kunChatStatus(t, kunChatCall(t, testHandler, testHandler.GetIssue, f.originator, f.ws, "GET", "id", f.issue, ""), 200)
		kunChatStatus(t, kunChatCall(t, testHandler, testHandler.UpdateIssue, f.originator, f.ws, "PATCH", "id", f.issue, `{"title":"D19 must not grant writes"}`), 403)
		linked := kunLinkCall(t, f.request("GET", ""), 200)
		if strings.Contains(linked.Body.String(), f.token) {
			t.Fatal("link response exposed a task credential")
		}
		kunChatStatus(t, kunChatCall(t, testHandler, testHandler.UpdateIssue, f.originator, f.ws, "PATCH", "id", f.issue, `{"title":"D19 must not grant writes"}`), 403)
		kunLinkCall(t, f.request("PATCH", ""), 405)
		dbfx.Exec(t, `DELETE FROM member WHERE workspace_id=$1 AND user_id=$2`, f.ws, f.originator)
		kunLinkCall(t, f.request("GET", ""), 404)
	})
	call := func(fn http.HandlerFunc, user, method, id, body string) *httptest.ResponseRecorder {
		return kunChatCall(t, testHandler, fn, user, testWorkspaceID, method, "id", id, body)
	}
	chatRead := kunChatCall(t, testHandler, testHandler.ListChatMessages, reader, testWorkspaceID, "GET", "sessionId", chat, "")
	kunChatStatus(t, chatRead, 200)
	if !strings.Contains(chatRead.Body.String(), message) || !strings.Contains(chatRead.Body.String(), "retained old chat") {
		t.Fatal("old chat message was not readable")
	}
	kunAssertChatWritesDenied(t, testHandler, reader, testWorkspaceID, chat)
	for _, user := range []string{reader, admin} {
		t.Run("read but no write/"+user, func(t *testing.T) {
			kunChatStatus(t, call(testHandler.GetIssue, user, "GET", issue, ""), 200)
			kunChatStatus(t, call(testHandler.GetProject, user, "GET", p, ""), 200)
			for _, body := range []string{`{"title":"forbidden"}`, `{"status":"done"}`, `{"project_id":null}`, `{"assignee_type":"member","assignee_id":"` + user + `"}`} {
				kunChatStatus(t, call(testHandler.UpdateIssue, user, "PATCH", issue, body), 403)
			}
			kunChatStatus(t, call(testHandler.CreateComment, user, "POST", issue, `{"content":"forbidden"}`), 403)
			kunChatStatus(t, call(testHandler.UpdateProject, user, "PATCH", p, `{"title":"forbidden"}`), 403)
			kunChatStatus(t, call(testHandler.DeleteProject, user, "DELETE", p, ""), 403)
			kunChatStatus(t, call(testHandler.DeleteIssue, user, "DELETE", issue, ""), 403)
			kunChatStatus(t, call(testHandler.DeleteAttachment, user, "DELETE", att, ""), 403)
			kunChatStatus(t, kunChatCall(t, testHandler, testHandler.UpdateComment, user, testWorkspaceID, "PATCH", "commentId", comment, `{"content":"forbidden"}`), 403)
		})
	}
	t.Run("bulk parent and plugin gates", func(t *testing.T) {
		own := dbfx.Issue(t, "reader new issue", testutil.Cols{"creator_id": reader})
		kunChatStatus(t, call(testHandler.BatchUpdateIssues, reader, "POST", "", `{"issue_ids":["`+own+`","`+issue+`"],"updates":{"title":"partial forbidden"}}`), 403)
		var title string
		dbfx.QueryRow(t, `SELECT title FROM issue WHERE id=$1`, own).Scan(&title)
		if title != "reader new issue" {
			t.Fatal("denied batch partially wrote")
		}
		kunChatStatus(t, call(testHandler.BatchDeleteIssues, admin, "POST", "", `{"issue_ids":["`+own+`","`+issue+`"]}`), 403)
		if dbfx.Count(t, `SELECT count(*) FROM issue WHERE id=$1`, own) != 1 {
			t.Fatal("denied batch deleted a target")
		}
		kunChatStatus(t, call(testHandler.UpdateIssue, reader, "PATCH", own, `{"parent_issue_id":"`+issue+`"}`), 403)
		kunChatStatus(t, call(testHandler.UpdateIssue, reader, "PATCH", own, `{"project_id":"`+p+`"}`), 403)
		req := newRequest("PATCH", "/v1/issues/"+issue, nil)
		rec := httptest.NewRecorder()
		readerMember, err := testHandler.Queries.GetMemberByUserAndWorkspace(context.Background(), db.GetMemberByUserAndWorkspaceParams{WorkspaceID: parseUUID(testWorkspaceID), UserID: parseUUID(reader)})
		if err != nil {
			t.Fatal(err)
		}
		_, ok := testHandler.pluginIssueForUser(rec, req, service.PluginActionCaller{WorkspaceID: parseUUID(testWorkspaceID), UserID: parseUUID(reader)}, pluginActor{Type: "member", Member: readerMember}, issue)
		if ok || rec.Code != 403 {
			t.Fatal("plugin member bypassed historical gate")
		}
	})
	t.Run("agent cannot borrow expanded reads", func(t *testing.T) {
		agent := dbfx.Agent(t, "D21 gate agent", handlerTestRuntimeID(t), testutil.Cols{"owner_id": author})
		task := dbfx.Task(t, agent, testutil.Cols{"originator_user_id": reader, "accountable_user_id": reader, "runtime_id": handlerTestRuntimeID(t)})
		invoke := func() *httptest.ResponseRecorder {
			req := withURLParam(newRequest("PATCH", "/api/issues/"+issue, map[string]any{"title": "agent edit"}), "id", issue)
			req.Header.Set("X-Agent-ID", agent)
			req.Header.Set("X-Task-ID", task)
			req.Header.Set("X-Actor-Source", "task_token")
			rec := httptest.NewRecorder()
			middleware.RequireWorkspaceMember(testHandler.Queries)(http.HandlerFunc(testHandler.UpdateIssue)).ServeHTTP(rec, req)
			return rec
		}
		kunChatStatus(t, invoke(), 403)
		dbfx.Exec(t, `UPDATE agent_task_queue SET originator_user_id=$1,accountable_user_id=$1 WHERE id=$2`, author, task)
		kunChatStatus(t, invoke(), 200)
		dbfx.Exec(t, `UPDATE agent SET owner_id=$1 WHERE id=$2`, reader, agent)
		kunChatStatus(t, invoke(), 403)
	})
	t.Run("historical project management", func(t *testing.T) {
		kunChatStatus(t, call(testHandler.AddProjectMembers, admin, "POST", p, `{"user_ids":["`+reader+`"]}`), 403)
		kunChatStatus(t, call(testHandler.AddProjectMembers, author, "POST", p, `{"user_ids":["`+reader+`"]}`), 200)
		kunChatStatus(t, call(testHandler.UpdateProject, reader, "PATCH", p, `{"title":"membership cannot widen snapshot"}`), 403)
		kunChatStatus(t, call(testHandler.SetProjectWorkflow, admin, "PUT", p, `{"workflow_id":null}`), 403)
		kunChatStatus(t, call(testHandler.DeleteProject, author, "DELETE", p, ""), 403)
		var retainedProject string
		dbfx.QueryRow(t, `SELECT project_id FROM issue WHERE id=$1`, shadowIssue).Scan(&retainedProject)
		if retainedProject != p {
			t.Fatal("project deletion detached forbidden historical issue")
		}
		for _, actor := range []string{shared, author, admin, testUserID} {
			kunChatStatus(t, call(testHandler.UpdateProject, actor, "PATCH", leadOnlyProject, `{"visibility":"private"}`), 403)
		}
		kunChatStatus(t, call(testHandler.GetProject, reader, "GET", leadOnlyProject, ""), 200)
		kunChatStatus(t, call(testHandler.AddProjectMembers, shared, "POST", leadOnlyProject, `{"user_ids":["`+reader+`"]}`), 200)
		dbfx.Exec(t, `UPDATE member SET role='admin' WHERE workspace_id=$1 AND user_id=$2`, testWorkspaceID, shared)
		kunChatStatus(t, call(testHandler.AddProjectMembers, shared, "POST", memberProject, `{"user_ids":["`+reader+`"]}`), 403)
		dbfx.Exec(t, `UPDATE member SET role='member' WHERE workspace_id=$1 AND user_id=$2`, testWorkspaceID, shared)
	})
	t.Run("moving cannot hide retained issues", func(t *testing.T) {
		private := dbfx.Project(t, "new private target", testutil.Cols{"created_by": author, "visibility": "private", "lead_type": "member", "lead_id": author})
		dbfx.Exec(t, `INSERT INTO project_member(project_id,workspace_id,user_id,added_by) VALUES($1,$2,$3,$3)`, private, testWorkspaceID, author)
		kunChatStatus(t, call(testHandler.UpdateIssue, author, "PATCH", issue, `{"project_id":"`+private+`"}`), 403)
		kunChatStatus(t, call(testHandler.MoveIssue, author, "POST", issue, `{"project_id":"`+private+`","before_id":null,"after_id":null}`), 403)
		kunChatStatus(t, call(testHandler.BatchUpdateIssues, author, "POST", "", `{"issue_ids":["`+issue+`"],"updates":{"project_id":"`+private+`"}}`), 403)
		target := dbfx.Project(t, "new workspace target", testutil.Cols{"created_by": author})
		kunChatStatus(t, call(testHandler.UpdateIssue, author, "PATCH", sharedIssue, `{"project_id":"`+target+`"}`), 200)
		kunChatStatus(t, call(testHandler.UpdateProject, testUserID, "PATCH", target, `{"visibility":"private"}`), 403)
		kunChatStatus(t, call(testHandler.GetIssue, reader, "GET", sharedIssue, ""), 200)
		kunChatStatus(t, call(testHandler.UpdateIssue, author, "PATCH", sharedIssue, `{"project_id":"`+p+`"}`), 200)
	})
	t.Run("read helpers and personal state", func(t *testing.T) {
		kunChatStatus(t, call(testHandler.MarkIssueRead, reader, "POST", issue, ""), 200)
		kunChatStatus(t, call(testHandler.PreviewCommentTriggers, reader, "POST", issue, `{"content":"preview"}`), 200)
	})
	kunChatStatus(t, call(testHandler.UpdateIssue, author, "PATCH", issue, `{"title":"author edit"}`), 200)
	kunChatStatus(t, call(testHandler.UpdateIssue, shared, "PATCH", sharedIssue, `{"title":"prior writer edit"}`), 200)
	kunChatStatus(t, call(testHandler.UpdateIssue, shared, "PATCH", assignedIssue, `{"status":"done"}`), 200)
	kunChatStatus(t, call(testHandler.UpdateIssue, shared, "PATCH", memberIssue, `{"title":"old project member edit"}`), 200)
	kunChatStatus(t, call(testHandler.UpdateProject, shared, "PATCH", memberProject, `{"title":"old project member edit"}`), 200)
	kunChatStatus(t, call(testHandler.CreateComment, author, "POST", issue, `{"content":"author comment"}`), 201)
	kunChatStatus(t, call(testHandler.UpdateProject, author, "PATCH", p, `{"title":"author project edit"}`), 200)
	kunChatStatus(t, call(testHandler.UpdateIssue, testUserID, "PATCH", issue, `{"title":"owner edit"}`), 200)
	var projectID string
	dbfx.QueryRow(t, `SELECT project_id FROM issue WHERE id=$1`, issue).Scan(&projectID)
	if projectID != p {
		t.Fatal("issue moved out of original project")
	}
	if n := dbfx.Count(t, `SELECT count(*) FROM comment WHERE issue_id=$1 AND content='forbidden'`, issue); n != 0 {
		t.Fatal("denied comment was written")
	}
	outsider := dbfx.User(t, "outside", uuid.NewString()+"@example.test")
	for _, u := range []string{"", outsider} {
		for _, method := range []string{"GET", "PATCH"} {
			fn := testHandler.GetIssue
			if method == "PATCH" {
				fn = testHandler.UpdateIssue
			}
			w := call(fn, u, method, issue, `{"title":"forbidden"}`)
			if w.Code != 401 && w.Code != 404 {
				t.Fatalf("anonymous/cross-workspace status=%d", w.Code)
			}
		}
	}
	dbfx.Exec(t, `DELETE FROM member WHERE user_id=$1 AND workspace_id=$2`, shared, testWorkspaceID)
	w := call(testHandler.UpdateIssue, shared, "PATCH", sharedIssue, `{"title":"revoked"}`)
	if w.Code != 404 {
		t.Fatalf("revoked member status=%d", w.Code)
	}
	dbfx.Exec(t, `CREATE ROLE d21_write_test_app LOGIN NOSUPERUSER NOINHERIT NOCREATEROLE NOCREATEDB;
 GRANT USAGE ON SCHEMA public,kun_d21_write TO d21_write_test_app;
 GRANT SELECT,INSERT,UPDATE,DELETE ON ALL TABLES IN SCHEMA public TO d21_write_test_app;
 GRANT USAGE,SELECT ON ALL SEQUENCES IN SCHEMA public TO d21_write_test_app;
 GRANT EXECUTE ON FUNCTION kun_d21_write.allowed(uuid,text,uuid,uuid,boolean),kun_d21_write.historical(uuid,text,uuid) TO d21_write_test_app`)
	t.Cleanup(func() { testPool.Exec(ctx, `DROP OWNED BY d21_write_test_app; DROP ROLE d21_write_test_app`) })
	for _, sql := range []string{`SELECT * FROM kun_d21_write.grants`, `UPDATE kun_d21_write.grants SET manage=true`, `SELECT * FROM kun_d21.visibility_before`} {
		tx, err := testPool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tx.Exec(ctx, `SET LOCAL ROLE d21_write_test_app`); err != nil {
			t.Fatal(err)
		}
		_, err = tx.Exec(ctx, sql)
		tx.Rollback(ctx)
		if err == nil {
			t.Fatal("ordinary role accessed raw history")
		}
	}
	tx, err := testPool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `SET LOCAL ROLE d21_write_test_app`); err != nil {
		t.Fatal(err)
	}
	var allowed bool
	if err = tx.QueryRow(ctx, `SELECT kun_d21_write.allowed($1,'issue',$2,$3,false)`, testWorkspaceID, issue, author).Scan(&allowed); err != nil || !allowed {
		t.Fatalf("ordinary role capability lookup failed: %v", err)
	}
	tx.Rollback(ctx)
	t.Run("ordinary application role handlers", func(t *testing.T) {
		cfg := testPool.Config()
		cfg.ConnConfig.User = "d21_write_test_app"
		cfg.MaxConns = 2
		pool, err := pgxpool.NewWithConfig(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer pool.Close()
		h := New(db.New(pool), pool, testHandler.Hub, events.New(), service.NewEmailService(), nil, nil, analytics.NoopClient{}, Config{})
		kunChatStatus(t, kunChatCall(t, h, h.GetIssue, reader, testWorkspaceID, "GET", "id", issue, ""), 200)
		kunChatStatus(t, kunChatCall(t, h, h.UpdateIssue, reader, testWorkspaceID, "PATCH", "id", issue, `{"title":"ordinary role forbidden"}`), 403)
		kunChatStatus(t, kunChatCall(t, h, h.UpdateIssue, author, testWorkspaceID, "PATCH", "id", issue, `{"title":"ordinary role author edit"}`), 200)
	})
	t.Run("missing snapshot object is not new", func(t *testing.T) {
		dbfx.Exec(t, `DELETE FROM kun_d21_write.objects WHERE kind='issue' AND id=$1`, issue)
		kunChatStatus(t, call(testHandler.UpdateIssue, author, "PATCH", issue, `{"title":"missing history forbidden"}`), 403)
		dbfx.Exec(t, `INSERT INTO kun_d21_write.objects(kind,id,workspace_id) VALUES('issue',$1,$2)`, issue, testWorkspaceID)
	})
	// Installation failure cannot silently restore official writable visibility.
	dbfx.Exec(t, `ALTER FUNCTION kun_d21_write.allowed(uuid,text,uuid,uuid,boolean) RENAME TO unavailable`)
	w = call(testHandler.UpdateIssue, author, "PATCH", issue, `{"title":"must fail closed"}`)
	if w.Code != 500 || strings.Contains(w.Body.String(), "SELECT") {
		t.Fatal("missing history did not fail closed")
	}
}
