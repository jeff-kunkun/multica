package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
)

// Explicit restored-copy mode only: no fixtures, application workers, HTTP
// listeners, network clients or writes. The caller uses the ordinary app role.
func TestKunD21RealPermissions(t *testing.T) {
	if os.Getenv("MULTICA_KUN_CHAT_REHEARSAL") != "1" {
		t.Skip("explicit restored-copy mode required")
	}
	ctx := context.Background()
	var readonly string
	var unsafe bool
	if testPool.QueryRow(ctx, `SHOW default_transaction_read_only`).Scan(&readonly) != nil || readonly != "on" {
		t.Fatal("read-only required")
	}
	if testPool.QueryRow(ctx, `SELECT rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolbypassrls FROM pg_roles WHERE rolname=current_user`).Scan(&unsafe) != nil || unsafe {
		t.Fatal("ordinary app role required")
	}
	type sample struct {
		kind, id, ws, user, role, visibility string
		allowed, manage                      bool
	}
	rows, err := testPool.Query(ctx, `WITH objects AS (SELECT 'issue'::text kind,id,workspace_id FROM issue UNION ALL SELECT 'project',id,workspace_id FROM project), matrix AS (
 SELECT o.kind,o.id,o.workspace_id,m.user_id,m.role,'workspace'::text visibility,
 kun_d21_write.allowed(o.workspace_id,o.kind,o.id,m.user_id,false) allowed,
 kun_d21_write.allowed(o.workspace_id,o.kind,o.id,m.user_id,true) manage
 FROM objects o JOIN member m ON m.workspace_id=o.workspace_id
 ) SELECT DISTINCT ON(kind,workspace_id,role,allowed,manage) kind,id::text,workspace_id::text,user_id::text,role,visibility,allowed,manage
 FROM matrix ORDER BY kind,workspace_id,role,allowed,manage,id`)
	if err != nil {
		t.Fatal("matrix inventory failed")
	}
	var samples []sample
	for rows.Next() {
		var s sample
		if rows.Scan(&s.kind, &s.id, &s.ws, &s.user, &s.role, &s.visibility, &s.allowed, &s.manage) != nil {
			rows.Close()
			t.Fatal("matrix decode failed")
		}
		samples = append(samples, s)
	}
	rowerr := rows.Err()
	rows.Close()
	if rowerr != nil || len(samples) == 0 {
		t.Fatal("matrix empty or incomplete")
	}
	counts := map[string]int{}
	for _, s := range samples {
		gate := func(w http.ResponseWriter, r *http.Request) {
			if testHandler.kunHistoricalWrite(w, r, s.ws, s.kind, parseUUID(s.id), false) {
				w.WriteHeader(204)
			}
		}
		want := 403
		if s.allowed {
			want = 204
		}
		kunChatStatus(t, kunChatCall(t, testHandler, gate, s.user, s.ws, "PATCH", "id", s.id, ""), want)
		counts[s.kind+":"+s.role+":write:"+fmt.Sprint(s.allowed)]++
		manage := func(w http.ResponseWriter, r *http.Request) {
			if testHandler.kunHistoricalWrite(w, r, s.ws, s.kind, parseUUID(s.id), true) {
				w.WriteHeader(204)
			}
		}
		want = 403
		if s.manage {
			want = 204
		}
		kunChatStatus(t, kunChatCall(t, testHandler, manage, s.user, s.ws, "PATCH", "id", s.id, ""), want)
		if s.kind == "issue" {
			read := func(w http.ResponseWriter, r *http.Request) {
				if _, ok := testHandler.loadIssueForUser(w, r, s.id); ok {
					w.WriteHeader(204)
				}
			}
			kunChatStatus(t, kunChatCall(t, testHandler, read, s.user, s.ws, "GET", "id", s.id, ""), 204)
			if !s.allowed {
				kunChatStatus(t, kunChatCall(t, testHandler, testHandler.UpdateIssue, s.user, s.ws, "PATCH", "id", s.id, `{"title":"rehearsal must not write"}`), 403)
			}
		} else {
			kunChatStatus(t, kunChatCall(t, testHandler, testHandler.GetProject, s.user, s.ws, "GET", "id", s.id, ""), 200)
			if !s.allowed {
				kunChatStatus(t, kunChatCall(t, testHandler, testHandler.UpdateProject, s.user, s.ws, "PATCH", "id", s.id, `{"name":"rehearsal must not write"}`), 403)
			}
		}
		kunChatStatus(t, kunChatCall(t, testHandler, gate, "", s.ws, "PATCH", "id", s.id, ""), 401)
		var outsider, otherWS string
		err := testPool.QueryRow(ctx, `SELECT user_id::text,workspace_id::text FROM member WHERE workspace_id<>$1 AND role IN ('member','admin','owner') AND user_id NOT IN (SELECT user_id FROM member WHERE workspace_id=$1) ORDER BY workspace_id,user_id LIMIT 1`, s.ws).Scan(&outsider, &otherWS)
		if errors.Is(err, pgx.ErrNoRows) {
			counts["missing_outsider"]++
			continue
		}
		if err != nil {
			t.Fatal("cross-workspace member inventory failed")
		}
		read := testHandler.GetProject
		if s.kind == "issue" {
			read = func(w http.ResponseWriter, r *http.Request) {
				if _, ok := testHandler.loadIssueForUser(w, r, s.id); ok {
					w.WriteHeader(204)
				}
			}
		}
		kunChatStatus(t, kunChatCall(t, testHandler, gate, outsider, s.ws, "PATCH", "id", s.id, ""), 404)
		counts["cross_denied"]++
		// Keep the same non-member identity for its real workspace and a forged target workspace.
		for _, ws := range []string{otherWS, s.ws} {
			kunChatStatus(t, kunChatCall(t, testHandler, read, outsider, ws, "GET", "id", s.id, ""), 404)
			counts[s.kind+":cross_read_denied"]++
		}
	}
	if counts["issue:member:write:false"] == 0 || counts["issue:member:write:true"] == 0 || counts["issue:cross_read_denied"] == 0 || counts["project:cross_read_denied"] == 0 {
		t.Fatal("real permission categories missing")
	}
	fmt.Printf("PASS real permission samples=%d categories=%v\n", len(samples), counts)
}
