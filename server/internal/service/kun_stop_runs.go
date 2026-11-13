package service

import (
	"context"
	"errors"
	"sort"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
	"github.com/multica-ai/multica/server/pkg/protocol"
)

func (s *TaskService) KunStopRuns(ctx context.Context, ids []pgtype.UUID, actor TaskCancellationActor) ([]db.AgentTaskQueue, error) {
	if !actor.ID.Valid || (actor.Type != "member" && actor.Type != "agent") {
		return nil, errors.New("authenticated cancellation actor required")
	}
	tx, err := s.TxStarter.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	q := s.Queries.WithTx(tx)
	chats := map[pgtype.UUID]bool{}
	for _, id := range ids {
		t, err := q.GetAgentTask(ctx, id)
		if err != nil {
			return nil, err
		}
		if t.ChatSessionID.Valid {
			chats[t.ChatSessionID] = true
		}
	}
	ordered := []pgtype.UUID{}
	for id := range chats {
		ordered = append(ordered, id)
	}
	sort.Slice(ordered, func(i, j int) bool { return string(ordered[i].Bytes[:]) < string(ordered[j].Bytes[:]) })
	for _, id := range ordered {
		if _, err := q.LockChatSessionForDelete(ctx, id); err != nil {
			return nil, err
		}
	}
	cancelled := []db.AgentTaskQueue{}
	for _, id := range ids {
		// Failed sources must not be revived by orphan recovery after an explicit stop.
		if _, err := tx.Exec(ctx, `UPDATE agent_task_queue SET context=COALESCE(context,'{}'::jsonb)||'{"work_stopped":true}'::jsonb WHERE id=$1`, id); err != nil {
			return nil, err
		}
		task, err := q.CancelAgentTaskByUser(ctx, db.CancelAgentTaskByUserParams{ID: id, CancelledByType: pgtype.Text{String: actor.Type, Valid: true}, CancelledByID: actor.ID, CancelledByName: pgtype.Text{String: actor.Name, Valid: actor.Name != ""}})
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if err := SettleTerminalTaskState(ctx, q, task); err != nil {
			return nil, err
		}
		if task.ChatSessionID.Valid {
			if err := q.AdvanceCancelledChatSessionPointer(ctx, task.ID); err != nil {
				return nil, err
			}
		}
		cancelled = append(cancelled, task)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	for _, task := range cancelled {
		s.captureTaskCancelled(ctx, task)
		s.finalizeCancelledChatMessage(ctx, task, CancelTaskOptions{ClientSupportsDraftRestore: true, UserInitiated: true, CancelledBy: actor})
		s.broadcastTaskEvent(ctx, protocol.EventTaskCancelled, task)
	}
	for _, id := range distinctAgentIDs(cancelled) {
		s.ReconcileAgentStatus(ctx, id)
	}
	s.notifyTasksFinished(cancelled)
	return cancelled, nil
}
