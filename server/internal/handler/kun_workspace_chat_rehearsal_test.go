package handler

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/multica-ai/multica/server/internal/dbreader"
	"github.com/multica-ai/multica/server/internal/service"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

type kunNoNetwork struct{}

func (kunNoNetwork) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("network disabled in D21 rehearsal")
}

// This TestMain branch intentionally does not call New, start a hub, create
// fixtures, run migrations, or call the ordinary test suite's cleanup.
func kunRunChatRehearsal(m *testing.M) int {
	flag.Parse()
	selector := flag.Lookup("test.run").Value.String()
	if (selector != "^TestKunWorkspaceChatReadRehearsal$" && selector != "^TestKunD21RealPermissions$") || flag.Lookup("test.bench").Value.String() != "" || os.Getenv("DATABASE_URL") == "" {
		fmt.Println("FAIL: explicit DATABASE_URL and exact D21 test selector required")
		return 1
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	http.DefaultTransport = kunNoNetwork{}
	http.DefaultClient = &http.Client{Transport: kunNoNetwork{}}
	cfg, err := pgxpool.ParseConfig(os.Getenv("DATABASE_URL"))
	if err != nil {
		fmt.Println("FAIL: database configuration")
		return 1
	}
	cfg.ConnConfig.RuntimeParams["default_transaction_read_only"] = "on"
	cfg.ConnConfig.RuntimeParams["statement_timeout"] = "15000"
	cfg.ConnConfig.RuntimeParams["application_name"] = "multica-d21-chat-rehearsal"
	cfg.MaxConns = 2
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		fmt.Println("FAIL: database connection")
		return 1
	}
	defer pool.Close()
	if pool.Ping(ctx) != nil {
		fmt.Println("FAIL: database connection")
		return 1
	}
	q := db.New(pool)
	testPool = pool
	testHandler = &Handler{Queries: q, ReadSelector: dbreader.NewPrimaryOnly(q), DB: pool, TxStarter: pool, TaskService: &service.TaskService{Queries: q, TxStarter: pool}}
	return m.Run()
}

// TestKunWorkspaceChatReadRehearsal is the standalone, read-only restored-copy
// entry point. It emits counts only, including on failure. The caller supplies
// the ordinary app role and mounts the same schema the upgraded server uses.
func TestKunWorkspaceChatReadRehearsal(t *testing.T) {
	if os.Getenv("MULTICA_KUN_CHAT_REHEARSAL") != "1" {
		t.Skip("explicit restored-copy mode required")
	}
	t.Setenv("MULTICA_KUN_WORKSPACE_CHAT_READ", "1")
	t.Setenv("MULTICA_KUN_LOG_EXPORT", "1")
	ctx := context.Background()
	var readonly string
	if testPool.QueryRow(ctx, `SHOW default_transaction_read_only`).Scan(&readonly) != nil || readonly != "on" {
		t.Fatal("read-only connection required")
	}
	type record struct{ id, workspace, creator string }
	rows, err := testPool.Query(ctx, `SELECT id::text,workspace_id::text,creator_id::text FROM chat_session ORDER BY workspace_id,id`)
	if err != nil {
		t.Fatal("chat inventory query failed")
	}
	var sessions []record
	for rows.Next() {
		var s record
		if rows.Scan(&s.id, &s.workspace, &s.creator) != nil {
			rows.Close()
			t.Fatal("chat inventory decode failed")
		}
		sessions = append(sessions, s)
	}
	rowsErr := rows.Err()
	rows.Close()
	if rowsErr != nil {
		t.Fatal("chat inventory read failed")
	}
	if len(sessions) == 0 {
		t.Fatal("no real chats to verify")
	}
	members := map[string][]string{}
	rows, err = testPool.Query(ctx, `SELECT workspace_id::text,user_id::text FROM member WHERE role IN ('member','admin','owner') ORDER BY workspace_id,user_id`)
	if err != nil {
		t.Fatal("member inventory query failed")
	}
	for rows.Next() {
		var ws, user string
		if rows.Scan(&ws, &user) != nil {
			rows.Close()
			t.Fatal("member inventory decode failed")
		}
		members[ws] = append(members[ws], user)
	}
	rowsErr = rows.Err()
	rows.Close()
	if rowsErr != nil {
		t.Fatal("member inventory read failed")
	}
	counts := struct{ Sessions, Members, ListChecks, ReadChecks, ForeignChecks, WriteDenials, Messages, Runs, Attachments, CrossDenials int }{}
	crossCounts := struct{ Workspaces, RunSamples, RunDenials, AttachmentSamples, AttachmentDenials, MissingOutsiders, MissingRuns, MissingAttachments int }{}
	type crossSample struct{ session, run, attachment string }
	crossSamples := map[string]crossSample{}
	counts.Sessions = len(sessions)
	for ws, users := range members {
		want := map[string]bool{}
		for _, s := range sessions {
			if s.workspace == ws {
				want[s.id] = true
			}
		}
		if len(want) == 0 {
			continue
		}
		counts.Members += len(users)
		for _, user := range users {
			w := kunChatCall(t, testHandler, testHandler.ListChatSessions, user, ws, "GET", "", "", "")
			kunChatStatus(t, w, 200)
			var listed []ChatSessionResponse
			if json.Unmarshal(w.Body.Bytes(), &listed) != nil || len(listed) != len(want) {
				t.Fatal("workspace chat count mismatch")
			}
			for _, s := range listed {
				if !want[s.ID] || s.WorkspaceID != ws || s.ReadOnly != (s.CreatorID != user) {
					t.Fatal("workspace chat projection mismatch")
				}
			}
			counts.ListChecks++
		}
	}
	for _, s := range sessions {
		sample := crossSamples[s.workspace]
		if sample.session == "" {
			sample.session = s.id
		}
		users := members[s.workspace]
		if len(users) == 0 {
			t.Fatal("chat workspace has no human member")
		}
		for _, user := range users {
			for _, fn := range []http.HandlerFunc{testHandler.GetChatSession, testHandler.ListChatMessagesPage, testHandler.GetPendingChatTask, testHandler.KunListChatRuns} {
				kunChatStatus(t, kunChatCall(t, testHandler, fn, user, s.workspace, "GET", "sessionId", s.id, ""), 200)
				counts.ReadChecks++
			}
			if user != s.creator {
				counts.ForeignChecks++
				kunAssertChatWritesDenied(t, testHandler, user, s.workspace, s.id)
				counts.WriteDenials += 8
			}
		}
		reader := users[0]
		for _, user := range users {
			if user != s.creator {
				reader = user
				break
			}
		}
		w := kunChatCall(t, testHandler, testHandler.ListChatMessages, reader, s.workspace, "GET", "sessionId", s.id, "")
		kunChatStatus(t, w, 200)
		var messages []ChatMessageResponse
		if json.Unmarshal(w.Body.Bytes(), &messages) != nil {
			t.Fatal("message response decode failed")
		}
		expected, err := testHandler.Queries.ListChatMessages(ctx, parseUUID(s.id))
		if err != nil {
			t.Fatal("message reference query failed")
		}
		expected = visibleChatMessages(expected)
		if len(messages) != len(expected) {
			t.Fatal("message count mismatch")
		}
		for i, m := range messages {
			if m.ID != uuidToString(expected[i].ID) || m.Content != expected[i].Content || m.ChatSessionID != s.id {
				t.Fatal("message preservation mismatch")
			}
		}
		counts.Messages += len(messages)
		w = kunChatCall(t, testHandler, testHandler.KunListChatRuns, reader, s.workspace, "GET", "sessionId", s.id, "")
		kunChatStatus(t, w, 200)
		var runs []AgentTaskResponse
		if json.Unmarshal(w.Body.Bytes(), &runs) != nil {
			t.Fatal("run response decode failed")
		}
		var expectedRuns int
		if testPool.QueryRow(ctx, `SELECT count(*) FROM agent_task_queue WHERE chat_session_id=$1`, s.id).Scan(&expectedRuns) != nil || len(runs) != expectedRuns {
			t.Fatal("run count mismatch")
		}
		if sample.run == "" && len(runs) > 0 {
			sample.run = runs[0].ID
		}
		for _, run := range runs {
			original, err := testHandler.Queries.GetAgentTask(ctx, parseUUID(run.ID))
			if err != nil {
				t.Fatal("run reference query failed")
			}
			want, _ := json.Marshal(taskToResponse(original, s.workspace))
			got, _ := json.Marshal(run)
			if string(got) != string(want) {
				t.Fatal("run preservation mismatch")
			}
			kunChatStatus(t, kunChatCall(t, testHandler, testHandler.ListTaskMessagesByUser, reader, s.workspace, "GET", "taskId", run.ID, ""), 200)
			counts.Runs++
		}
		rows, err = testPool.Query(ctx, `SELECT id::text FROM attachment WHERE workspace_id=$1 AND chat_session_id=$2`, s.workspace, s.id)
		if err != nil {
			t.Fatal("attachment inventory query failed")
		}
		var attachmentIDs []string
		for rows.Next() {
			var id string
			if rows.Scan(&id) != nil {
				rows.Close()
				t.Fatal("attachment inventory decode failed")
			}
			attachmentIDs = append(attachmentIDs, id)
		}
		rowsErr = rows.Err()
		rows.Close()
		if rowsErr != nil {
			t.Fatal("attachment inventory read failed")
		}
		if sample.attachment == "" && len(attachmentIDs) > 0 {
			sample.attachment = attachmentIDs[0]
		}
		for _, id := range attachmentIDs {
			// Resolve metadata and the durable download gate, but never fetch object bytes.
			for _, download := range []bool{false, true} {
				fn := func(w http.ResponseWriter, r *http.Request) {
					var ok bool
					if download {
						_, ok = testHandler.loadAttachmentForDownload(w, r)
					} else {
						_, ok = testHandler.loadAttachmentForRequest(w, r)
					}
					if ok {
						w.WriteHeader(200)
					}
				}
				kunChatStatus(t, kunChatCall(t, testHandler, fn, reader, s.workspace, "GET", "id", id, ""), 200)
			}
			counts.Attachments++
		}
		kunChatStatus(t, kunChatCall(t, testHandler, testHandler.GetChatSession, "", s.workspace, "GET", "sessionId", s.id, ""), 401)
		crossSamples[s.workspace] = sample
	}
	for targetWS, sample := range crossSamples {
		crossCounts.Workspaces++
		if sample.run == "" {
			crossCounts.MissingRuns++
		}
		if sample.attachment == "" {
			crossCounts.MissingAttachments++
		}
		var outsider, otherWS string
		err := testPool.QueryRow(ctx, `SELECT m.user_id::text,m.workspace_id::text FROM member m
 WHERE m.workspace_id<>$1 AND m.role IN ('member','admin','owner')
 AND NOT EXISTS (SELECT 1 FROM member target WHERE target.workspace_id=$1 AND target.user_id=m.user_id)
 ORDER BY m.workspace_id,m.user_id LIMIT 1`, targetWS).Scan(&outsider, &otherWS)
		if errors.Is(err, pgx.ErrNoRows) {
			crossCounts.MissingOutsiders++
			continue
		}
		if err != nil {
			t.Fatal("cross-workspace member inventory failed")
		}
		if sample.run != "" {
			crossCounts.RunSamples++
		}
		if sample.attachment != "" {
			crossCounts.AttachmentSamples++
		}
		// One existing run and attachment per workspace, using the same genuine
		// outsider with both its own workspace and a forged target workspace.
		for _, ws := range []string{otherWS, targetWS} {
			kunChatStatus(t, kunChatCall(t, testHandler, testHandler.GetChatSession, outsider, ws, "GET", "sessionId", sample.session, ""), 404)
			counts.CrossDenials++
			if sample.run != "" {
				for _, fn := range []http.HandlerFunc{testHandler.ListTaskMessagesByUser, testHandler.GetTaskContextReceipt, testHandler.KunExportTaskLogs} {
					kunChatStatus(t, kunChatCall(t, testHandler, fn, outsider, ws, "GET", "taskId", sample.run, ""), 404)
					crossCounts.RunDenials++
				}
			}
			if sample.attachment != "" {
				download := func(w http.ResponseWriter, r *http.Request) {
					if _, ok := testHandler.loadAttachmentForDownload(w, r); ok {
						w.WriteHeader(200)
					}
				}
				kunChatStatus(t, kunChatCall(t, testHandler, download, outsider, ws, "GET", "id", sample.attachment, ""), 404)
				crossCounts.AttachmentDenials++
			}
		}
	}
	t.Logf("cross-workspace counts workspaces=%d run_samples=%d run_denials=%d attachment_samples=%d attachment_denials=%d missing_outsiders=%d missing_runs=%d missing_attachments=%d", crossCounts.Workspaces, crossCounts.RunSamples, crossCounts.RunDenials, crossCounts.AttachmentSamples, crossCounts.AttachmentDenials, crossCounts.MissingOutsiders, crossCounts.MissingRuns, crossCounts.MissingAttachments)
	if crossCounts.MissingOutsiders+crossCounts.MissingRuns+crossCounts.MissingAttachments > 0 {
		t.Log("cross-workspace coverage incomplete: missing counts identify workspaces without a non-member outsider, an existing chat run, or a chat attachment; no fixtures were substituted")
	}
	if counts.ForeignChecks == 0 || counts.CrossDenials == 0 {
		t.Fatal("insufficient real members/workspaces for permission matrix")
	}
	t.Logf("PASS counts sessions=%d members=%d lists=%d reads=%d foreign=%d write_denials=%d messages=%d runs=%d attachments=%d cross_denials=%d", counts.Sessions, counts.Members, counts.ListChecks, counts.ReadChecks, counts.ForeignChecks, counts.WriteDenials, counts.Messages, counts.Runs, counts.Attachments, counts.CrossDenials)
}
