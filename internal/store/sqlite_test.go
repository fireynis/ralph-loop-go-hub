package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/fireynis/ralph-hub/internal/events"
)

func newTestSQLite(t *testing.T) *SQLiteStore {
	t.Helper()
	s, err := NewSQLiteStore(":memory:")
	if err != nil {
		t.Fatalf("new sqlite: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestSQLite_SaveAndGetActiveInstances(t *testing.T) {
	s := newTestSQLite(t)
	ctx := context.Background()

	evt := events.Event{
		EventID:    "evt_1",
		Type:       events.TypeSessionStarted,
		Timestamp:  time.Now().UTC(),
		InstanceID: "my-app/BD-42",
		Repo:       "my-app",
		Epic:       "BD-42",
		Data:       &events.Data{MaxIterations: 50},
		Context: &events.Context{
			SessionID:     "sess_1",
			MaxIterations: 50,
			Status:        "running",
			CurrentPhase:  "planner",
		},
	}

	if err := s.SaveEvent(ctx, evt); err != nil {
		t.Fatalf("save: %v", err)
	}

	instances, err := s.GetActiveInstances(ctx)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if len(instances) != 1 {
		t.Fatalf("count = %d, want 1", len(instances))
	}
	if instances[0].InstanceID != "my-app/BD-42" {
		t.Errorf("instance_id = %s, want my-app/BD-42", instances[0].InstanceID)
	}
	if instances[0].Status != "running" {
		t.Errorf("status = %s, want running", instances[0].Status)
	}
}

func TestSQLite_SessionEndedUpdatesStatus(t *testing.T) {
	s := newTestSQLite(t)
	ctx := context.Background()

	// Start session
	s.SaveEvent(ctx, events.Event{
		EventID:    "evt_1",
		Type:       events.TypeSessionStarted,
		Timestamp:  time.Now().UTC(),
		InstanceID: "my-app/BD-42",
		Repo:       "my-app",
		Context:    &events.Context{SessionID: "sess_1", Status: "running"},
	})

	// End session
	s.SaveEvent(ctx, events.Event{
		EventID:    "evt_2",
		Type:       events.TypeSessionEnded,
		Timestamp:  time.Now().UTC(),
		InstanceID: "my-app/BD-42",
		Repo:       "my-app",
		Data:       &events.Data{Reason: "complete"},
		Context:    &events.Context{SessionID: "sess_1", Status: "running"},
	})

	instances, err := s.GetActiveInstances(ctx)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if len(instances) != 0 {
		t.Fatalf("count = %d, want 0 (ended instances should not appear in active list)", len(instances))
	}
}

func TestSQLite_IterationHistory(t *testing.T) {
	s := newTestSQLite(t)
	ctx := context.Background()

	for i := 1; i <= 3; i++ {
		passed := true
		evt := events.Event{
			EventID:    fmt.Sprintf("evt_%d", i),
			Type:       events.TypeIterationCompleted,
			Timestamp:  time.Now().UTC().Add(time.Duration(i) * time.Second),
			InstanceID: "my-app",
			Repo:       "my-app",
			Data: &events.Data{
				Iteration:    i,
				DurationMs:   30000,
				TaskID:       fmt.Sprintf("BD-%d", i),
				Passed:       &passed,
				Notes:        "done",
				ReviewCycles: 1,
				FinalVerdict: "APPROVED",
			},
			Context: &events.Context{SessionID: "sess_1", Status: "running"},
		}
		if err := s.SaveEvent(ctx, evt); err != nil {
			t.Fatalf("save iteration %d: %v", i, err)
		}
	}

	history, err := s.GetInstanceHistory(ctx, "my-app", 10)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if len(history) != 3 {
		t.Fatalf("count = %d, want 3", len(history))
	}
	// Results are ordered DESC, so first is iteration 3
	if history[0].Iteration != 3 {
		t.Errorf("first iteration = %d, want 3", history[0].Iteration)
	}
	if history[0].TaskID != "BD-3" {
		t.Errorf("task_id = %s, want BD-3", history[0].TaskID)
	}
	if !history[0].Passed {
		t.Error("passed = false, want true")
	}
	if history[0].FinalVerdict != "APPROVED" {
		t.Errorf("verdict = %s, want APPROVED", history[0].FinalVerdict)
	}
}

func TestSQLite_IterationHistoryLimit(t *testing.T) {
	s := newTestSQLite(t)
	ctx := context.Background()

	for i := 1; i <= 5; i++ {
		passed := true
		s.SaveEvent(ctx, events.Event{
			EventID:    fmt.Sprintf("evt_%d", i),
			Type:       events.TypeIterationCompleted,
			Timestamp:  time.Now().UTC().Add(time.Duration(i) * time.Second),
			InstanceID: "my-app",
			Repo:       "my-app",
			Data:       &events.Data{Iteration: i, Passed: &passed},
			Context:    &events.Context{SessionID: "sess_1", Status: "running"},
		})
	}

	history, err := s.GetInstanceHistory(ctx, "my-app", 2)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if len(history) != 2 {
		t.Errorf("count = %d, want 2", len(history))
	}
}

func TestSQLite_GetSessions(t *testing.T) {
	s := newTestSQLite(t)
	ctx := context.Background()

	// Start a session
	s.SaveEvent(ctx, events.Event{
		EventID:    "evt_start",
		Type:       events.TypeSessionStarted,
		Timestamp:  time.Now().UTC(),
		InstanceID: "my-app/BD-42",
		Repo:       "my-app",
		Epic:       "BD-42",
		Context: &events.Context{
			SessionID:     "sess_1",
			MaxIterations: 50,
			Status:        "running",
			Analytics:     &events.Analytics{PassedCount: 3, FailedCount: 1, TasksClosed: 3},
		},
	})

	sessions, err := s.GetSessions(ctx, SessionFilter{})
	if err != nil {
		t.Fatalf("get sessions: %v", err)
	}
	if len(sessions) != 1 {
		t.Fatalf("count = %d, want 1", len(sessions))
	}
	if sessions[0].SessionID != "sess_1" {
		t.Errorf("session_id = %s, want sess_1", sessions[0].SessionID)
	}
	if sessions[0].TasksClosed != 3 {
		t.Errorf("tasks_closed = %d, want 3", sessions[0].TasksClosed)
	}
}

func TestSQLite_GetSessionDetail(t *testing.T) {
	s := newTestSQLite(t)
	ctx := context.Background()

	baseCtx := &events.Context{
		SessionID:     "sess_detail",
		MaxIterations: 10,
		Status:        "running",
		Analytics:     &events.Analytics{PassedCount: 1},
	}

	s.SaveEvent(ctx, events.Event{
		EventID: "evt_1", Type: events.TypeSessionStarted,
		Timestamp: time.Now().UTC(), InstanceID: "app", Repo: "app",
		Context: baseCtx,
	})
	passed := true
	s.SaveEvent(ctx, events.Event{
		EventID: "evt_2", Type: events.TypeIterationCompleted,
		Timestamp: time.Now().UTC().Add(time.Second), InstanceID: "app", Repo: "app",
		Data:    &events.Data{Iteration: 1, Passed: &passed},
		Context: baseCtx,
	})

	detail, err := s.GetSessionDetail(ctx, "sess_detail")
	if err != nil {
		t.Fatalf("get detail: %v", err)
	}
	if len(detail.Events) != 2 {
		t.Errorf("events count = %d, want 2", len(detail.Events))
	}
	if detail.Session.SessionID != "sess_detail" {
		t.Errorf("session_id = %s, want sess_detail", detail.Session.SessionID)
	}
}

func TestSQLite_GetSessionDetail_NotFound(t *testing.T) {
	s := newTestSQLite(t)
	ctx := context.Background()

	_, err := s.GetSessionDetail(ctx, "nonexistent")
	if err == nil {
		t.Error("expected error for nonexistent session")
	}
}

func TestSQLite_GetAggregateStats(t *testing.T) {
	s := newTestSQLite(t)
	ctx := context.Background()

	// Start a session
	s.SaveEvent(ctx, events.Event{
		EventID: "evt_start", Type: events.TypeSessionStarted,
		Timestamp: time.Now().UTC(), InstanceID: "app", Repo: "app",
		Context: &events.Context{SessionID: "sess_1", Status: "running"},
	})

	// Two passing iterations, one failing
	passed := true
	failed := false
	for i, p := range []*bool{&passed, &passed, &failed} {
		s.SaveEvent(ctx, events.Event{
			EventID: fmt.Sprintf("evt_iter_%d", i), Type: events.TypeIterationCompleted,
			Timestamp: time.Now().UTC().Add(time.Duration(i) * time.Second),
			InstanceID: "app", Repo: "app",
			Data:    &events.Data{Iteration: i + 1, Passed: p},
			Context: &events.Context{SessionID: "sess_1", Status: "running"},
		})
	}

	// One task closed
	s.SaveEvent(ctx, events.Event{
		EventID: "evt_task", Type: events.TypeTaskClosed,
		Timestamp: time.Now().UTC(), InstanceID: "app", Repo: "app",
		Data:    &events.Data{TaskID: "BD-1", CommitHash: "abc123"},
		Context: &events.Context{SessionID: "sess_1", Status: "running"},
	})

	stats, err := s.GetAggregateStats(ctx)
	if err != nil {
		t.Fatalf("get stats: %v", err)
	}
	if stats.TotalSessions != 1 {
		t.Errorf("total_sessions = %d, want 1", stats.TotalSessions)
	}
	if stats.ActiveInstances != 1 {
		t.Errorf("active_instances = %d, want 1", stats.ActiveInstances)
	}
	if stats.TotalIterations != 3 {
		t.Errorf("total_iterations = %d, want 3", stats.TotalIterations)
	}
	if stats.TotalTasksClosed != 1 {
		t.Errorf("total_tasks_closed = %d, want 1", stats.TotalTasksClosed)
	}
	// 2 passed out of 3 total
	expectedRate := 2.0 / 3.0
	if stats.OverallPassRate < expectedRate-0.01 || stats.OverallPassRate > expectedRate+0.01 {
		t.Errorf("pass_rate = %f, want ~%f", stats.OverallPassRate, expectedRate)
	}
}

func TestSQLite_EndSession(t *testing.T) {
	s := newTestSQLite(t)
	ctx := context.Background()

	s.SaveEvent(ctx, events.Event{
		EventID: "evt_start", Type: events.TypeSessionStarted,
		Timestamp: time.Now().UTC(), InstanceID: "app/BD-1", Repo: "app", Epic: "BD-1",
		Context: &events.Context{
			SessionID: "sess_end_test", MaxIterations: 10, Status: "running",
			Analytics: &events.Analytics{PassedCount: 2, TasksClosed: 1},
		},
	})
	passed := true
	s.SaveEvent(ctx, events.Event{
		EventID: "evt_iter", Type: events.TypeIterationCompleted,
		Timestamp: time.Now().UTC().Add(time.Second), InstanceID: "app/BD-1", Repo: "app", Epic: "BD-1",
		Data: &events.Data{Iteration: 1, Passed: &passed},
		Context: &events.Context{
			SessionID: "sess_end_test", MaxIterations: 10, Status: "running", CurrentIteration: 1,
			Analytics: &events.Analytics{PassedCount: 2, TasksClosed: 1},
		},
	})

	ev, err := s.EndSession(ctx, "sess_end_test", "stale")
	if err != nil {
		t.Fatalf("EndSession: %v", err)
	}
	if ev == nil || ev.Type != events.TypeSessionEnded {
		t.Fatalf("expected synthesized session.ended event, got %+v", ev)
	}

	detail, err := s.GetSessionDetail(ctx, "sess_end_test")
	if err != nil {
		t.Fatalf("GetSessionDetail: %v", err)
	}
	if detail.Session.EndedAt == nil {
		t.Fatal("expected session to have EndedAt set")
	}
	if detail.Session.EndReason != "stale" {
		t.Errorf("end_reason = %q, want %q", detail.Session.EndReason, "stale")
	}

	last := detail.Events[len(detail.Events)-1]
	if last.Type != events.TypeSessionEnded {
		t.Errorf("last event type = %s, want session.ended", last.Type)
	}
	if last.Data.Reason != "stale" {
		t.Errorf("last event reason = %q, want %q", last.Data.Reason, "stale")
	}

	instances, err := s.GetActiveInstances(ctx)
	if err != nil {
		t.Fatalf("GetActiveInstances: %v", err)
	}
	if len(instances) != 0 {
		t.Errorf("active instances = %d, want 0", len(instances))
	}
}

func TestSQLite_EndSession_NotFound(t *testing.T) {
	s := newTestSQLite(t)
	ctx := context.Background()

	_, err := s.EndSession(ctx, "nonexistent", "stale")
	if !errors.Is(err, ErrSessionNotFound) {
		t.Errorf("expected ErrSessionNotFound, got %v", err)
	}
}

func TestSQLite_EndSession_AlreadyEnded(t *testing.T) {
	s := newTestSQLite(t)
	ctx := context.Background()

	s.SaveEvent(ctx, events.Event{
		EventID: "evt_start", Type: events.TypeSessionStarted,
		Timestamp: time.Now().UTC(), InstanceID: "app", Repo: "app",
		Context: &events.Context{SessionID: "sess_already", Status: "running"},
	})
	s.SaveEvent(ctx, events.Event{
		EventID: "evt_end", Type: events.TypeSessionEnded,
		Timestamp: time.Now().UTC().Add(time.Second), InstanceID: "app", Repo: "app",
		Data: &events.Data{Reason: "complete"},
		Context: &events.Context{SessionID: "sess_already", Status: "running"},
	})

	_, err := s.EndSession(ctx, "sess_already", "stale")
	if !errors.Is(err, ErrSessionAlreadyEnded) {
		t.Errorf("expected ErrSessionAlreadyEnded, got %v", err)
	}
}

func TestSQLite_GetSessions_UsesLatestMetrics(t *testing.T) {
	s := newTestSQLite(t)
	ctx := context.Background()
	base := time.Now().UTC().Add(-time.Minute)

	s.SaveEvent(ctx, events.Event{
		EventID: "evt_s1", Type: events.TypeSessionStarted,
		Timestamp: base, InstanceID: "app/BD-1", Repo: "app", Epic: "BD-1",
		Context: &events.Context{
			SessionID: "sess_metrics", Status: "running", CurrentIteration: 0,
			Analytics: &events.Analytics{PassedCount: 0, FailedCount: 0, TasksClosed: 0},
		},
	})
	passed := true
	s.SaveEvent(ctx, events.Event{
		EventID: "evt_s2", Type: events.TypeIterationCompleted,
		Timestamp: base.Add(10 * time.Second), InstanceID: "app/BD-1", Repo: "app", Epic: "BD-1",
		Data: &events.Data{Iteration: 3, Passed: &passed},
		Context: &events.Context{
			SessionID: "sess_metrics", Status: "running", CurrentIteration: 3,
			Analytics: &events.Analytics{PassedCount: 2, FailedCount: 1, TasksClosed: 2},
		},
	})
	s.SaveEvent(ctx, events.Event{
		EventID: "evt_s3", Type: events.TypeSessionEnded,
		Timestamp: base.Add(20 * time.Second), InstanceID: "app/BD-1", Repo: "app", Epic: "BD-1",
		Data: &events.Data{Reason: "complete"},
		Context: &events.Context{
			SessionID: "sess_metrics", Status: "ended", CurrentIteration: 3,
			Analytics: &events.Analytics{PassedCount: 2, FailedCount: 1, TasksClosed: 2},
		},
	})

	sessions, err := s.GetSessions(ctx, SessionFilter{})
	if err != nil {
		t.Fatalf("GetSessions: %v", err)
	}
	if len(sessions) != 1 {
		t.Fatalf("count = %d, want 1", len(sessions))
	}
	sess := sessions[0]
	if sess.Iterations != 3 {
		t.Errorf("iterations = %d, want 3", sess.Iterations)
	}
	if sess.TasksClosed != 2 {
		t.Errorf("tasks_closed = %d, want 2", sess.TasksClosed)
	}
	if sess.PassRate < 0.66 || sess.PassRate > 0.67 {
		t.Errorf("pass_rate = %f, want ~0.6667", sess.PassRate)
	}
	if sess.EndReason != "complete" {
		t.Errorf("end_reason = %q, want complete", sess.EndReason)
	}
}

func TestSQLite_SaveEvent_IdempotentAndOutOfOrderGuard(t *testing.T) {
	s := newTestSQLite(t)
	ctx := context.Background()
	t1 := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)

	// Insert ended event at t2.
	endEvt := events.Event{
		EventID: "evt_end", Type: events.TypeSessionEnded,
		Timestamp: t2, InstanceID: "app", Repo: "app",
		Data:    &events.Data{Reason: "complete"},
		Context: &events.Context{SessionID: "sess_1", Status: "ended"},
	}
	if err := s.SaveEvent(ctx, endEvt); err != nil {
		t.Fatalf("save end: %v", err)
	}
	// Duplicate insert must be idempotent.
	if err := s.SaveEvent(ctx, endEvt); err != nil {
		t.Fatalf("duplicate save should not error: %v", err)
	}
	// Late-arriving older event at t1 must NOT resurrect the ended instance.
	oldEvt := events.Event{
		EventID: "evt_old", Type: events.TypeIterationStarted,
		Timestamp: t1, InstanceID: "app", Repo: "app",
		Context: &events.Context{SessionID: "sess_1", Status: "running"},
	}
	if err := s.SaveEvent(ctx, oldEvt); err != nil {
		t.Fatalf("save old: %v", err)
	}

	active, err := s.GetActiveInstances(ctx)
	if err != nil {
		t.Fatalf("GetActiveInstances: %v", err)
	}
	if len(active) != 0 {
		t.Errorf("expected 0 active instances (ended must not be resurrected), got %d", len(active))
	}
}

func TestSQLite_EndSession_DoesNotClobberNewerSession(t *testing.T) {
	s := newTestSQLite(t)
	ctx := context.Background()
	t1 := time.Now().UTC().Add(-time.Minute)
	t2 := time.Now().UTC()

	// Old orphaned session on instance "app".
	s.SaveEvent(ctx, events.Event{
		EventID: "evt_old", Type: events.TypeSessionStarted,
		Timestamp: t1, InstanceID: "app", Repo: "app",
		Context: &events.Context{SessionID: "sess_old", Status: "running"},
	})
	// Newer active session on the same instance "app".
	s.SaveEvent(ctx, events.Event{
		EventID: "evt_new", Type: events.TypeSessionStarted,
		Timestamp: t2, InstanceID: "app", Repo: "app",
		Context: &events.Context{SessionID: "sess_new", Status: "running"},
	})

	if _, err := s.EndSession(ctx, "sess_old", "cleanup"); err != nil {
		t.Fatalf("EndSession(sess_old): %v", err)
	}

	active, err := s.GetActiveInstances(ctx)
	if err != nil {
		t.Fatalf("GetActiveInstances: %v", err)
	}
	if len(active) != 1 || active[0].Context.SessionID != "sess_new" {
		t.Fatalf("expected sess_new to remain active, got %+v", active)
	}
}

func TestSQLite_StaleRetentionAndCommands(t *testing.T) {
	s := newTestSQLite(t)
	ctx := context.Background()
	old := time.Now().UTC().Add(-10 * time.Minute)
	recent := time.Now().UTC()

	s.SaveEvent(ctx, events.Event{
		EventID: "evt_old", Type: events.TypeSessionStarted, Timestamp: old,
		InstanceID: "stale-inst", Repo: "repo", Tracker: "linear", Scope: "ENG",
		Context: &events.Context{SessionID: "sess_stale", Status: "running"},
	})
	s.SaveEvent(ctx, events.Event{
		EventID: "evt_recent", Type: events.TypeSessionStarted, Timestamp: recent,
		InstanceID: "live-inst", Repo: "repo", Tracker: "local",
		Context: &events.Context{SessionID: "sess_live", Status: "running"},
	})

	stale, err := s.MarkStaleInstances(ctx, time.Now().UTC().Add(-5*time.Minute))
	if err != nil {
		t.Fatalf("MarkStaleInstances: %v", err)
	}
	if len(stale) != 1 || stale[0].InstanceID != "stale-inst" {
		t.Fatalf("expected stale-inst marked stale, got %+v", stale)
	}

	all, err := s.GetAllInstances(ctx, 10)
	if err != nil || len(all) != 2 {
		t.Fatalf("GetAllInstances: err=%v len=%d", err, len(all))
	}

	pruned, err := s.PruneEvents(ctx, time.Now().UTC().Add(-time.Minute))
	if err != nil || pruned != 1 {
		t.Fatalf("PruneEvents: pruned=%d err=%v, want 1", pruned, err)
	}

	if _, err := s.EnqueueCommand(ctx, "live-inst", "pause", map[string]any{"note": "hold"}); err != nil {
		t.Fatalf("EnqueueCommand: %v", err)
	}
	cmds, err := s.PopPendingCommands(ctx, "live-inst")
	if err != nil || len(cmds) != 1 || cmds[0].Command != "pause" {
		t.Fatalf("PopPendingCommands: cmds=%+v err=%v", cmds, err)
	}
	again, err := s.PopPendingCommands(ctx, "live-inst")
	if err != nil || len(again) != 0 {
		t.Fatalf("expected delivered commands not returned again, got %+v err=%v", again, err)
	}
}
