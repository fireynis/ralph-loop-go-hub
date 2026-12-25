package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/fireynis/ralph-hub/internal/events"
	"github.com/google/uuid"
	_ "github.com/lib/pq"
)

// PostgresStore implements Store using PostgreSQL via lib/pq.
type PostgresStore struct {
	db *sql.DB
}

// NewPostgresStore opens a PostgreSQL connection using the provided DSN,
// verifies connectivity, and runs schema migrations.
func NewPostgresStore(dsn string) (*PostgresStore, error) {
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, fmt.Errorf("open postgres: %w", err)
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}
	s := &PostgresStore{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if err := s.reconcileInstanceState(); err != nil {
		db.Close()
		return nil, fmt.Errorf("reconcile: %w", err)
	}
	return s, nil
}

func (s *PostgresStore) migrate() error {
	_, err := s.db.Exec(`
		CREATE TABLE IF NOT EXISTS events (
			id TEXT PRIMARY KEY,
			type TEXT NOT NULL,
			timestamp TIMESTAMPTZ NOT NULL,
			instance_id TEXT NOT NULL,
			repo TEXT NOT NULL,
			epic TEXT DEFAULT '',
			session_id TEXT DEFAULT '',
			data_json JSONB NOT NULL,
			context_json JSONB NOT NULL
		);

		ALTER TABLE events ADD COLUMN IF NOT EXISTS session_id TEXT DEFAULT '';
		ALTER TABLE events ADD COLUMN IF NOT EXISTS tracker TEXT DEFAULT '';
		ALTER TABLE events ADD COLUMN IF NOT EXISTS scope TEXT DEFAULT '';
		UPDATE events SET session_id = COALESCE(context_json->>'session_id', '') WHERE session_id = '';

		CREATE INDEX IF NOT EXISTS idx_events_instance ON events(instance_id);
		CREATE INDEX IF NOT EXISTS idx_events_type ON events(type);
		CREATE INDEX IF NOT EXISTS idx_events_timestamp ON events(timestamp);
		CREATE INDEX IF NOT EXISTS idx_events_session_ts ON events(session_id, timestamp);

		CREATE TABLE IF NOT EXISTS instance_state (
			instance_id TEXT PRIMARY KEY,
			repo TEXT NOT NULL,
			epic TEXT DEFAULT '',
			tracker TEXT DEFAULT '',
			scope TEXT DEFAULT '',
			status TEXT NOT NULL DEFAULT 'running',
			last_event TIMESTAMPTZ NOT NULL,
			context_json JSONB NOT NULL
		);
		ALTER TABLE instance_state ADD COLUMN IF NOT EXISTS tracker TEXT DEFAULT '';
		ALTER TABLE instance_state ADD COLUMN IF NOT EXISTS scope TEXT DEFAULT '';

		CREATE TABLE IF NOT EXISTS instance_commands (
			id TEXT PRIMARY KEY,
			instance_id TEXT NOT NULL,
			command TEXT NOT NULL,
			payload_json JSONB NOT NULL,
			status TEXT NOT NULL DEFAULT 'pending',
			created_at TIMESTAMPTZ NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_commands_instance_status ON instance_commands(instance_id, status, created_at);
	`)
	return err
}

// reconcileInstanceState fixes instances stuck as "running" when their
// latest session has already ended.
func (s *PostgresStore) reconcileInstanceState() error {
	_, err := s.db.Exec(`
		UPDATE instance_state SET status = 'ended'
		WHERE status = 'running'
		AND instance_id IN (
			SELECT e.instance_id FROM events e
			WHERE e.type = 'session.ended'
			AND NOT EXISTS (
				SELECT 1 FROM events e2
				WHERE e2.instance_id = e.instance_id
				AND e2.type = 'session.started'
				AND e2.timestamp > e.timestamp
			)
		)`)
	return err
}

func (s *PostgresStore) SaveEvent(ctx context.Context, evt events.Event) error {
	dataJSON, err := json.Marshal(evt.Data)
	if err != nil {
		return fmt.Errorf("marshal data: %w", err)
	}
	ctxJSON, err := json.Marshal(evt.Context)
	if err != nil {
		return fmt.Errorf("marshal context: %w", err)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	sessionID := ""
	if evt.Context != nil {
		sessionID = evt.Context.SessionID
	}

	scopeVal := evt.Scope
	if scopeVal == "" {
		scopeVal = evt.Epic
	}

	res, err := tx.ExecContext(ctx,
		`INSERT INTO events (id, type, timestamp, instance_id, repo, epic, tracker, scope, session_id, data_json, context_json)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		 ON CONFLICT (id) DO NOTHING`,
		evt.EventID, string(evt.Type), evt.Timestamp.UTC(),
		evt.InstanceID, evt.Repo, evt.Epic, evt.Tracker, scopeVal, sessionID, string(dataJSON), string(ctxJSON))
	if err != nil {
		return fmt.Errorf("insert event: %w", err)
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return tx.Commit()
	}

	status := "running"
	if evt.Context != nil && evt.Context.Status != "" {
		status = evt.Context.Status
	}
	if evt.Type == events.TypeSessionEnded {
		status = "ended"
	}

	_, err = tx.ExecContext(ctx,
		`INSERT INTO instance_state (instance_id, repo, epic, tracker, scope, status, last_event, context_json)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		 ON CONFLICT(instance_id) DO UPDATE SET
		   repo = EXCLUDED.repo,
		   epic = EXCLUDED.epic,
		   tracker = COALESCE(NULLIF(EXCLUDED.tracker, ''), instance_state.tracker),
		   scope = COALESCE(NULLIF(EXCLUDED.scope, ''), instance_state.scope),
		   status = EXCLUDED.status,
		   last_event = EXCLUDED.last_event,
		   context_json = EXCLUDED.context_json
		 WHERE EXCLUDED.last_event >= instance_state.last_event`,
		evt.InstanceID, evt.Repo, evt.Epic, evt.Tracker, scopeVal, status,
		evt.Timestamp.UTC(), string(ctxJSON))
	if err != nil {
		return fmt.Errorf("upsert instance: %w", err)
	}

	return tx.Commit()
}

func (s *PostgresStore) GetActiveInstances(ctx context.Context) ([]InstanceState, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT instance_id, repo, epic, tracker, scope, status, last_event, context_json
		 FROM instance_state WHERE status = 'running' ORDER BY last_event DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var instances []InstanceState
	for rows.Next() {
		var inst InstanceState
		var ctxJSON string
		if err := rows.Scan(&inst.InstanceID, &inst.Repo, &inst.Epic, &inst.Tracker, &inst.Scope, &inst.Status, &inst.LastEvent, &ctxJSON); err != nil {
			return nil, err
		}
		if inst.Scope == "" {
			inst.Scope = inst.Epic
		}
		var evtCtx events.Context
		if err := json.Unmarshal([]byte(ctxJSON), &evtCtx); err != nil {
			return nil, fmt.Errorf("unmarshal context: %w", err)
		}
		inst.Context = &evtCtx
		instances = append(instances, inst)
	}
	return instances, rows.Err()
}

func (s *PostgresStore) GetInstanceHistory(ctx context.Context, instanceID string, limit int) ([]IterationRecord, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT data_json, timestamp FROM events
		 WHERE instance_id = $1 AND type = $2
		 ORDER BY timestamp DESC LIMIT $3`,
		instanceID, string(events.TypeIterationCompleted), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var records []IterationRecord
	for rows.Next() {
		var dataJSON string
		var ts time.Time
		if err := rows.Scan(&dataJSON, &ts); err != nil {
			return nil, err
		}

		var data events.Data
		if err := json.Unmarshal([]byte(dataJSON), &data); err != nil {
			return nil, fmt.Errorf("unmarshal data: %w", err)
		}

		rec := IterationRecord{
			Timestamp:    ts,
			Iteration:    data.Iteration,
			DurationMs:   data.DurationMs,
			TaskID:       data.TaskID,
			TaskTitle:    data.TaskTitle,
			TaskURL:      data.TaskURL,
			BranchName:   data.BranchName,
			CostUSD:      data.CostUSD,
			Notes:        data.Notes,
			ReviewCycles: data.ReviewCycles,
			FinalVerdict: data.FinalVerdict,
		}
		if data.Passed != nil {
			rec.Passed = *data.Passed
		}
		records = append(records, rec)
	}
	return records, rows.Err()
}

func (s *PostgresStore) GetSessions(ctx context.Context, filter SessionFilter) ([]Session, error) {
	query := `
		WITH ranked AS (
			SELECT
				session_id,
				instance_id,
				repo,
				epic,
				tracker,
				scope,
				timestamp,
				type,
				data_json,
				context_json,
				ROW_NUMBER() OVER (PARTITION BY session_id ORDER BY timestamp DESC, id DESC) AS rn_desc,
				MIN(timestamp) OVER (PARTITION BY session_id) AS started_at
			FROM events
			WHERE session_id != ''`

	args := []any{}
	paramIdx := 1
	if filter.InstanceID != "" {
		query += fmt.Sprintf(` AND instance_id = $%d`, paramIdx)
		args = append(args, filter.InstanceID)
		paramIdx++
	}

	query += fmt.Sprintf(`
		),
		ended AS (
			SELECT
				session_id,
				MAX(timestamp) AS ended_at,
				(SELECT d.data_json FROM ranked d
				 WHERE d.session_id = r.session_id AND d.type = 'session.ended'
				 ORDER BY d.timestamp DESC LIMIT 1) AS end_data
			FROM ranked r
			WHERE type = 'session.ended'
			GROUP BY session_id
		)
		SELECT
			r.context_json,
			r.instance_id,
			r.repo,
			r.epic,
			r.tracker,
			r.scope,
			r.started_at,
			e.ended_at,
			e.end_data
		FROM ranked r
		LEFT JOIN ended e ON e.session_id = r.session_id
		WHERE r.rn_desc = 1
		ORDER BY r.started_at DESC LIMIT $%d OFFSET $%d`, paramIdx, paramIdx+1)

	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	args = append(args, limit, offset)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var sessions []Session
	for rows.Next() {
		var sess Session
		var ctxJSON string
		var endedAt *time.Time
		var endDataJSON sql.NullString

		if err := rows.Scan(&ctxJSON, &sess.InstanceID, &sess.Repo, &sess.Epic, &sess.Tracker, &sess.Scope, &sess.StartedAt, &endedAt, &endDataJSON); err != nil {
			return nil, err
		}
		if sess.Scope == "" {
			sess.Scope = sess.Epic
		}

		var evtCtx events.Context
		if err := json.Unmarshal([]byte(ctxJSON), &evtCtx); err != nil {
			return nil, fmt.Errorf("unmarshal context: %w", err)
		}
		sess.SessionID = evtCtx.SessionID
		sess.Iterations = evtCtx.CurrentIteration
		if evtCtx.Analytics != nil {
			sess.TasksClosed = evtCtx.Analytics.TasksClosed
			total := evtCtx.Analytics.PassedCount + evtCtx.Analytics.FailedCount
			if total > 0 {
				sess.PassRate = float64(evtCtx.Analytics.PassedCount) / float64(total)
			}
		}

		if endedAt != nil {
			sess.EndedAt = endedAt
		}
		if endDataJSON.Valid && endDataJSON.String != "" {
			var endData events.Data
			if err := json.Unmarshal([]byte(endDataJSON.String), &endData); err != nil {
				return nil, fmt.Errorf("unmarshal end data: %w", err)
			}
			sess.EndReason = endData.Reason
		}

		sessions = append(sessions, sess)
	}
	return sessions, rows.Err()
}

func (s *PostgresStore) GetSessionDetail(ctx context.Context, sessionID string) (*SessionDetail, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, type, timestamp, instance_id, repo, epic, data_json, context_json
		 FROM events
		 WHERE session_id = $1
		 ORDER BY timestamp ASC, id ASC`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	detail := &SessionDetail{}
	for rows.Next() {
		var evt events.Event
		var dataJSON, ctxJSON string
		if err := rows.Scan(&evt.EventID, &evt.Type, &evt.Timestamp, &evt.InstanceID, &evt.Repo, &evt.Epic, &dataJSON, &ctxJSON); err != nil {
			return nil, err
		}
		var data events.Data
		if err := json.Unmarshal([]byte(dataJSON), &data); err != nil {
			return nil, fmt.Errorf("unmarshal data: %w", err)
		}
		evt.Data = &data
		var evtCtx events.Context
		if err := json.Unmarshal([]byte(ctxJSON), &evtCtx); err != nil {
			return nil, fmt.Errorf("unmarshal context: %w", err)
		}
		evt.Context = &evtCtx
		detail.Events = append(detail.Events, evt)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if len(detail.Events) == 0 {
		return nil, ErrSessionNotFound
	}

	first := detail.Events[0]
	last := detail.Events[len(detail.Events)-1]
	detail.Session = Session{
		SessionID:  sessionID,
		InstanceID: first.InstanceID,
		Repo:       first.Repo,
		Epic:       first.Epic,
		StartedAt:  first.Timestamp,
	}
	if last.Context != nil {
		detail.Session.Iterations = last.Context.CurrentIteration
		if last.Context.Analytics != nil {
			detail.Session.TasksClosed = last.Context.Analytics.TasksClosed
			total := last.Context.Analytics.PassedCount + last.Context.Analytics.FailedCount
			if total > 0 {
				detail.Session.PassRate = float64(last.Context.Analytics.PassedCount) / float64(total)
			}
		}
	}
	for i := len(detail.Events) - 1; i >= 0; i-- {
		if detail.Events[i].Type == events.TypeSessionEnded {
			ts := detail.Events[i].Timestamp
			detail.Session.EndedAt = &ts
			if detail.Events[i].Data != nil {
				detail.Session.EndReason = detail.Events[i].Data.Reason
			}
			break
		}
	}

	return detail, nil
}

func (s *PostgresStore) GetAggregateStats(ctx context.Context) (*AggregateStats, error) {
	stats := &AggregateStats{}

	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM events WHERE type = 'session.started'`).Scan(&stats.TotalSessions); err != nil {
		return nil, fmt.Errorf("count sessions: %w", err)
	}

	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM instance_state WHERE status = 'running'`).Scan(&stats.ActiveInstances); err != nil {
		return nil, fmt.Errorf("count active instances: %w", err)
	}

	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM events WHERE type = 'iteration.completed'`).Scan(&stats.TotalIterations); err != nil {
		return nil, fmt.Errorf("count iterations: %w", err)
	}

	var passed, failed int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM events WHERE type = 'iteration.completed'
		 AND (data_json->>'passed')::boolean = true`).Scan(&passed); err != nil {
		return nil, fmt.Errorf("count passed: %w", err)
	}
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM events WHERE type = 'iteration.completed'
		 AND (data_json->>'passed')::boolean = false`).Scan(&failed); err != nil {
		return nil, fmt.Errorf("count failed: %w", err)
	}

	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM events WHERE type = 'task.closed'`).Scan(&stats.TotalTasksClosed); err != nil {
		return nil, fmt.Errorf("count tasks closed: %w", err)
	}

	if passed+failed > 0 {
		stats.OverallPassRate = float64(passed) / float64(passed+failed)
	}

	return stats, nil
}

func (s *PostgresStore) EndSession(ctx context.Context, sessionID string, reason string) (*events.Event, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var instanceID, repo, epic, ctxJSON string
	var lastTS time.Time
	err = tx.QueryRowContext(ctx,
		`SELECT instance_id, repo, epic, context_json, timestamp FROM events
		 WHERE session_id = $1
		 ORDER BY timestamp DESC, id DESC LIMIT 1`, sessionID).Scan(&instanceID, &repo, &epic, &ctxJSON, &lastTS)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrSessionNotFound
		}
		return nil, fmt.Errorf("query session: %w", err)
	}

	var endCount int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM events
		 WHERE session_id = $1 AND type = $2`,
		sessionID, string(events.TypeSessionEnded)).Scan(&endCount); err != nil {
		return nil, fmt.Errorf("check ended: %w", err)
	}
	if endCount > 0 {
		return nil, ErrSessionAlreadyEnded
	}

	var evtCtx events.Context
	if err := json.Unmarshal([]byte(ctxJSON), &evtCtx); err != nil {
		return nil, fmt.Errorf("unmarshal context: %w", err)
	}
	evtCtx.Status = "ended"

	if reason == "" {
		reason = "manual_close"
	}

	// Use whichever is later: now or the last event's timestamp + 1ms,
	// so the synthesized event is guaranteed to sort after all existing events.
	now := time.Now().UTC()
	if !lastTS.Before(now) {
		now = lastTS.Add(time.Millisecond)
	}

	evt := events.Event{
		EventID:    uuid.NewString(),
		Type:       events.TypeSessionEnded,
		Timestamp:  now,
		InstanceID: instanceID,
		Repo:       repo,
		Epic:       epic,
		Data:       &events.Data{Reason: reason},
		Context:    &evtCtx,
	}

	dataJSON, err := json.Marshal(evt.Data)
	if err != nil {
		return nil, fmt.Errorf("marshal data: %w", err)
	}
	newCtxJSON, err := json.Marshal(evt.Context)
	if err != nil {
		return nil, fmt.Errorf("marshal context: %w", err)
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO events (id, type, timestamp, instance_id, repo, epic, session_id, data_json, context_json)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		evt.EventID, string(evt.Type), evt.Timestamp.UTC(),
		evt.InstanceID, evt.Repo, evt.Epic, sessionID, string(dataJSON), string(newCtxJSON)); err != nil {
		return nil, fmt.Errorf("insert session.ended event: %w", err)
	}

	var currentCtxJSON string
	err = tx.QueryRowContext(ctx,
		`SELECT context_json FROM instance_state WHERE instance_id = $1`, instanceID).Scan(&currentCtxJSON)
	if err == nil {
		var currentCtx events.Context
		if json.Unmarshal([]byte(currentCtxJSON), &currentCtx) == nil && currentCtx.SessionID == sessionID {
			if _, err := tx.ExecContext(ctx,
				`UPDATE instance_state SET status = 'ended', last_event = $1, context_json = $2 WHERE instance_id = $3`,
				evt.Timestamp.UTC(), string(newCtxJSON), instanceID); err != nil {
				return nil, fmt.Errorf("update instance state: %w", err)
			}
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("query instance state: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &evt, nil
}

func (s *PostgresStore) Close() error {
	return s.db.Close()
}

func (s *PostgresStore) GetAllInstances(ctx context.Context, limit int) ([]InstanceState, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT instance_id, repo, epic, tracker, scope, status, last_event, context_json
		 FROM instance_state ORDER BY CASE status WHEN 'running' THEN 0 WHEN 'stale' THEN 1 ELSE 2 END, last_event DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var instances []InstanceState
	for rows.Next() {
		var inst InstanceState
		var ctxJSON string
		if err := rows.Scan(&inst.InstanceID, &inst.Repo, &inst.Epic, &inst.Tracker, &inst.Scope, &inst.Status, &inst.LastEvent, &ctxJSON); err != nil {
			return nil, err
		}
		if inst.Scope == "" {
			inst.Scope = inst.Epic
		}
		var evtCtx events.Context
		if err := json.Unmarshal([]byte(ctxJSON), &evtCtx); err != nil {
			return nil, fmt.Errorf("unmarshal context: %w", err)
		}
		inst.Context = &evtCtx
		instances = append(instances, inst)
	}
	return instances, rows.Err()
}

func (s *PostgresStore) MarkStaleInstances(ctx context.Context, cutoff time.Time) ([]InstanceState, error) {
	rows, err := s.db.QueryContext(ctx,
		`UPDATE instance_state SET status = 'stale'
		 WHERE status = 'running' AND last_event < $1
		 RETURNING instance_id, repo, epic, tracker, scope, last_event, context_json`, cutoff.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var stale []InstanceState
	for rows.Next() {
		var inst InstanceState
		var ctxJSON string
		if err := rows.Scan(&inst.InstanceID, &inst.Repo, &inst.Epic, &inst.Tracker, &inst.Scope, &inst.LastEvent, &ctxJSON); err != nil {
			return nil, err
		}
		inst.Status = "stale"
		var evtCtx events.Context
		if json.Unmarshal([]byte(ctxJSON), &evtCtx) == nil {
			evtCtx.Status = "stale"
			inst.Context = &evtCtx
		}
		stale = append(stale, inst)
	}
	return stale, rows.Err()
}

func (s *PostgresStore) PruneEvents(ctx context.Context, olderThan time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM events WHERE timestamp < $1`, olderThan.UTC())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *PostgresStore) EnqueueCommand(ctx context.Context, instanceID, command string, payload map[string]any) (*Command, error) {
	if payload == nil {
		payload = map[string]any{}
	}
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	cmd := &Command{
		ID:         uuid.NewString(),
		InstanceID: instanceID,
		Command:    command,
		Payload:    payload,
		Status:     "pending",
		CreatedAt:  time.Now().UTC(),
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO instance_commands (id, instance_id, command, payload_json, status, created_at)
		 VALUES ($1, $2, $3, $4, 'pending', $5)`,
		cmd.ID, cmd.InstanceID, cmd.Command, string(payloadBytes), cmd.CreatedAt)
	if err != nil {
		return nil, err
	}
	return cmd, nil
}

func (s *PostgresStore) PopPendingCommands(ctx context.Context, instanceID string) ([]Command, error) {
	rows, err := s.db.QueryContext(ctx,
		`UPDATE instance_commands SET status = 'delivered'
		 WHERE id IN (
			SELECT id FROM instance_commands WHERE instance_id = $1 AND status = 'pending' ORDER BY created_at ASC
		 )
		 RETURNING id, instance_id, command, payload_json, status, created_at`, instanceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var cmds []Command
	for rows.Next() {
		var c Command
		var payloadJSON string
		if err := rows.Scan(&c.ID, &c.InstanceID, &c.Command, &payloadJSON, &c.Status, &c.CreatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(payloadJSON), &c.Payload)
		cmds = append(cmds, c)
	}
	return cmds, rows.Err()
}
