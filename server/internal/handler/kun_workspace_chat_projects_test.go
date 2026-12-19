package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/multica-ai/multica/server/internal/testutil"
)

func TestKunWorkspaceChatReadLegacyProjects(t *testing.T) {
	t.Setenv("MULTICA_KUN_WORKSPACE_CHAT_READ", "1")
	ctx := context.Background()
	agent := createHandlerTestAgent(t, "D21 project reader", []byte("[]"))
	primary := dbfx.Project(t, "primary")
	secondary := dbfx.Project(t, "secondary")
	otherWS := dbfx.Workspace(t, "foreign projects", "d21-foreign-projects")
	foreign := dbfx.Project(t, "foreign", testutil.Cols{"workspace_id": otherWS})
	session := dbfx.ChatSession(t, agent, testutil.Cols{"project_id": primary})
	tx, err := testPool.Begin(ctx)
	if err != nil {
		t.Fatal("begin failed")
	}
	defer tx.Rollback(ctx)
	// Exercise the legacy relation in one rollback-only transaction. No schema
	// change survives, even on a clean official database without this table.
	_, err = tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS public.chat_session_project (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), workspace_id uuid NOT NULL,
 chat_session_id uuid NOT NULL,project_id uuid NOT NULL,position integer NOT NULL DEFAULT 0,
 created_at timestamptz NOT NULL DEFAULT now())`)
	if err != nil {
		t.Fatal("legacy fixture schema failed")
	}
	_, err = tx.Exec(ctx, `INSERT INTO public.chat_session_project (workspace_id,chat_session_id,project_id,position)
VALUES ($1,$2,$3,0),($1,$2,$4,1),($1,$2,$5,2)`, testWorkspaceID, session, primary, secondary, foreign)
	if err != nil {
		t.Fatal("legacy fixture failed")
	}
	h := *testHandler
	h.Queries = testHandler.Queries.WithTx(tx)
	h.DB = tx
	for _, fn := range []http.HandlerFunc{h.ListChatSessions, h.GetChatSession} {
		w := kunChatCall(t, &h, fn, testUserID, testWorkspaceID, "GET", "sessionId", session, "")
		kunChatStatus(t, w, 200)
		var data ChatSessionResponse
		if json.Unmarshal(w.Body.Bytes(), &data) != nil {
			var list []ChatSessionResponse
			if json.Unmarshal(w.Body.Bytes(), &list) != nil {
				t.Fatal("project response decode failed")
			}
			for _, item := range list {
				if item.ID == session {
					data = item
				}
			}
		}
		if len(data.ProjectIDs) != 2 || data.ProjectIDs[0] != primary || data.ProjectIDs[1] != secondary {
			t.Fatal("historical project association mismatch")
		}
	}
	var count int
	if tx.QueryRow(ctx, `SELECT count(*) FROM chat_session_project WHERE chat_session_id=$1`, session).Scan(&count) != nil || count != 3 {
		t.Fatal("read changed legacy data")
	}
}

func TestKunWorkspaceChatReadHidesPrivateProjectChats(t *testing.T) {
	t.Setenv("MULTICA_KUN_WORKSPACE_CHAT_READ", "1")
	f := newPrivateProjectFixture(t)
	agent := createHandlerTestAgent(t, "D21 private reader", []byte("[]"))
	session := dbfx.ChatSession(t, agent, testutil.Cols{"project_id": f.projectID})
	for _, tc := range []struct {
		name string
		user string
		want int
	}{
		{"outsider member", f.outsider, 404},
		{"outsider admin", f.outsideAdmin, 404},
		{"project member", f.insider, 200},
		{"creator", testUserID, 200},
	} {
		w := kunChatCall(t, testHandler, testHandler.GetChatSession, tc.user, testWorkspaceID, "GET", "sessionId", session, "")
		kunChatStatus(t, w, tc.want)
		list := kunChatCall(t, testHandler, testHandler.ListChatSessions, tc.user, testWorkspaceID, "GET", "", "", "")
		kunChatStatus(t, list, 200)
		if listed := strings.Contains(list.Body.String(), session); listed != (tc.want == 200) {
			t.Errorf("%s: listed=%v want %v", tc.name, listed, tc.want == 200)
		}
	}
}
