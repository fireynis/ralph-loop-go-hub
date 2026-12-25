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
	_ "modernc.org/sqlite"
)

// SQLiteStore implements Store using SQLite via modernc.org/sqlite.
type SQLiteStore struct {
	db *sql.DB
}

// NewSQLiteStore opens (or creates) a SQLite database at path and runs migrations.
func NewSQLiteStore(path string) (*SQLiteStore, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// Single open connection ensures session-level pragmas (busy_timeout, WAL)
	// apply to every query and prevents concurrent writer SQLITE_BUSY errors.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA journal_mode=WAL; PRAGMA busy_timeout=5000;`); err != nil {
		db.Close()
		return nil, fmt.Errorf("set pragmas: %w", err)
	}
	s := &SQLiteStore{db: db}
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

func (s *SQLiteStore) migrate() error {
	_, err := s.db.Exec(`
		CREATE TABLE IF NOT EXISTS events (
			id TEXT PRIMARY KEY,
			type TEXT NOT NULL,
			timestamp DATETIME NOT NULL,
			instance_id TEXT NOT NULL,
			repo TEXT NOT NULL,
			epic TEXT DEFAULT '',
			session_id TEXT DEFAULT '',
			data_json TEXT NOT NULL,
			context_json TEXT NOT NULL
		);

		CREATE INDEX IF NOT EXISTS idx_events_instance ON events(instance_id);
		CREATE INDEX IF NOT EXISTS idx_events_type ON events(type);
		CREATE INDEX IF NOT EXISTS idx_events_timestamp ON events(timestamp);

		CREATE TABLE IF NOT EXISTS instance_state (
			instance_id TEXT PRIMARY KEY,
			repo TEXT NOT NULL,
			epic TEXT DEFAULT '',
			status TEXT NOT NULL DEFAULT 'running',
			last_event DATETIME NOT NULL,
			context_json TEXT NOT NULL
		);
	`)
	if err != nil {
		return err
	}

	if err := s.ensureColumn("events", "session_id", "TEXT DEFAULT ''"); err != nil {
		return err
	}
	if err := s.ensureColumn("events", "tracker", "TEXT DEFAULT ''"); err != nil {
		return err
	}
	if err := s.ensureColumn("events", "scope", "TEXT DEFAULT ''"); err != nil {
		return err
	}
	if err := s.ensureColumn("instance_state", "tracker", "TEXT DEFAULT ''"); err != nil {
		return err
	}
	if err := s.ensureColumn("instance_state", "scope", "TEXT DEFAULT ''"); err != nil {
		return err
	}
	if _, err := s.db.Exec(`UPDATE events SET session_id = COALESCE(json_extract(context_json, '$.session_id'), '') WHERE session_id = ''`); err != nil {
		return err
	}
	if _, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_events_session_ts ON events(session_id, timestamp)`); err != nil {
		return err
	}
	if _, err := s.db.Exec(`
		CREATE TABLE IF NOT EXISTS instance_commands (
			id TEXT PRIMARY KEY,
			instance_id TEXT NOT NULL,
			command TEXT NOT NULL,
			payload_json TEXT NOT NULL,
			status TEXT NOT NULL DEFAULT 'pending',
			created_at DATETIME NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_commands_instance_status ON instance_commands(instance_id, status, created_at);
	`); err != nil {
		return err
	}
	return nil
}

func (s *SQLiteStore) ensureColumn(table, column, definition string) error {
	rows, err := s.db.Query(fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var cid int
		var name, ctype string
		var notNull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &ctype, &notNull, &dflt, &pk); err != nil {
			return err
		}
		if name == column {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = s.db.Exec(fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", table, column, definition))
	return err
}

// reconcileInstanceState fixes instances stuck as "running" when their
// latest session has already ended (e.g. from events ingested before the
// status-update logic existed).
func (s *SQLiteStore) reconcileInstanceState() error {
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

func (s *SQLiteStore) SaveEvent(ctx context.Context, evt events.Event) error {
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
	tsStr := evt.Timestamp.UTC().Format(time.RFC3339Nano)

	scopeVal := evt.Scope
	if scopeVal == "" {
		scopeVal = evt.Epic
	}

	res, err := tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO events (id, type, timestamp, instance_id, repo, epic, tracker, scope, session_id, data_json, context_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		evt.EventID, string(evt.Type), tsStr,
		evt.InstanceID, evt.Repo, evt.Epic, evt.Tracker, scopeVal, sessionID, string(dataJSON), string(ctxJSON))
	if err != nil {
		return fmt.Errorf("insert event: %w", err)
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		// Duplicate event_id: treat as idempotent no-op.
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
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(instance_id) DO UPDATE SET
		   repo = excluded.repo,
		   epic = excluded.epic,
		   tracker = COALESCE(NULLIF(excluded.tracker, ''), instance_state.tracker),
		   scope = COALESCE(NULLIF(excluded.scope, ''), instance_state.scope),
		   status = excluded.status,
		   last_event = excluded.last_event,
		   context_json = excluded.context_json
		 WHERE excluded.last_event >= instance_state.last_event`,
		evt.InstanceID, evt.Repo, evt.Epic, evt.Tracker, scopeVal, status,
		tsStr, string(ctxJSON))
	if err != nil {
		return fmt.Errorf("upsert instance: %w", err)
	}

	return tx.Commit()
}

func (s *SQLiteStore) GetActiveInstances(ctx context.Context) ([]InstanceState, error) {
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
		var lastEvent string
		if err := rows.Scan(&inst.InstanceID, &inst.Repo, &inst.Epic, &inst.Tracker, &inst.Scope, &inst.Status, &lastEvent, &ctxJSON); err != nil {
			return nil, err
		}
		if inst.Scope == "" {
			inst.Scope = inst.Epic
		}
		inst.LastEvent, err = time.Parse(time.RFC3339Nano, lastEvent)
		if err != nil {
			return nil, fmt.Errorf("parse last_event time: %w", err)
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

func (s *SQLiteStore) GetInstanceHistory(ctx context.Context, instanceID string, limit int) ([]IterationRecord, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT data_json, timestamp FROM events
		 WHERE instance_id = ? AND type = ?
		 ORDER BY timestamp DESC LIMIT ?`,
		instanceID, string(events.TypeIterationCompleted), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var records []IterationRecord
	for rows.Next() {
		var dataJSON string
		var tsStr string
		if err := rows.Scan(&dataJSON, &tsStr); err != nil {
			return nil, err
		}
		ts, err := time.Parse(time.RFC3339Nano, tsStr)
		if err != nil {
			return nil, fmt.Errorf("parse timestamp: %w", err)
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

func (s *SQLiteStore) GetSessions(ctx context.Context, filter SessionFilter) ([]Session, error) {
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
				ROW_NUMBER() OVER (PARTITION BY session_id ORDER BY timestamp DESC, rowid DESC) AS rn_desc,
				MIN(timestamp) OVER (PARTITION BY session_id) AS started_at
			FROM events
			WHERE session_id != ''`

	args := []any{}
	if filter.InstanceID != "" {
		query += ` AND instance_id = ?`
		args = append(args, filter.InstanceID)
	}

	query += `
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
		ORDER BY r.started_at DESC LIMIT ? OFFSET ?`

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
		var startedAtStr string
		var endedAt sql.NullString
		var endDataJSON sql.NullString

		if err := rows.Scan(&ctxJSON, &sess.InstanceID, &sess.Repo, &sess.Epic, &sess.Tracker, &sess.Scope, &startedAtStr, &endedAt, &endDataJSON); err != nil {
			return nil, err
		}
		if sess.Scope == "" {
			sess.Scope = sess.Epic
		}
		if t, err := time.Parse(time.RFC3339Nano, startedAtStr); err == nil {
			sess.StartedAt = t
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

		if endedAt.Valid && endedAt.String != "" {
			if t, err := time.Parse(time.RFC3339Nano, endedAt.String); err == nil {
				sess.EndedAt = &t
			}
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

func (s *SQLiteStore) GetSessionDetail(ctx context.Context, sessionID string) (*SessionDetail, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, type, timestamp, instance_id, repo, epic, data_json, context_json
		 FROM events
		 WHERE session_id = ?
		 ORDER BY timestamp ASC, rowid ASC`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	detail := &SessionDetail{}
	for rows.Next() {
		var evt events.Event
		var dataJSON, ctxJSON string
		var tsStr string
		if err := rows.Scan(&evt.EventID, &evt.Type, &tsStr, &evt.InstanceID, &evt.Repo, &evt.Epic, &dataJSON, &ctxJSON); err != nil {
			return nil, err
		}
		evt.Timestamp, err = time.Parse(time.RFC3339Nano, tsStr)
		if err != nil {
			return nil, fmt.Errorf("parse timestamp: %w", err)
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

func (s *SQLiteStore) GetAggregateStats(ctx context.Context) (*AggregateStats, error) {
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
		 AND json_extract(data_json, '$.passed') = true`).Scan(&passed); err != nil {
		return nil, fmt.Errorf("count passed: %w", err)
	}
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM events WHERE type = 'iteration.completed'
		 AND json_extract(data_json, '$.passed') = false`).Scan(&failed); err != nil {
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

func (s *SQLiteStore) EndSession(ctx context.Context, sessionID string, reason string) (*events.Event, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var instanceID, repo, epic, ctxJSON, lastTS string
	err = tx.QueryRowContext(ctx,
		`SELECT instance_id, repo, epic, context_json, timestamp FROM events
		 WHERE session_id = ?
		 ORDER BY timestamp DESC, rowid DESC LIMIT 1`, sessionID).Scan(&instanceID, &repo, &epic, &ctxJSON, &lastTS)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrSessionNotFound
		}
		return nil, fmt.Errorf("query session: %w", err)
	}

	var endCount int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM events
		 WHERE session_id = ? AND type = ?`,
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
	lastTime, err := time.Parse(time.RFC3339Nano, lastTS)
	if err == nil && !lastTime.Before(now) {
		now = lastTime.Add(time.Millisecond)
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
	tsStr := evt.Timestamp.UTC().Format(time.RFC3339Nano)

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO events (id, type, timestamp, instance_id, repo, epic, session_id, data_json, context_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		evt.EventID, string(evt.Type), tsStr,
		evt.InstanceID, evt.Repo, evt.Epic, sessionID, string(dataJSON), string(newCtxJSON)); err != nil {
		return nil, fmt.Errorf("insert session.ended event: %w", err)
	}

	// Only mark instance_state as ended if this session is still the instance's active session.
	var currentCtxJSON string
	err = tx.QueryRowContext(ctx,
		`SELECT context_json FROM instance_state WHERE instance_id = ?`, instanceID).Scan(&currentCtxJSON)
	if err == nil {
		var currentCtx events.Context
		if json.Unmarshal([]byte(currentCtxJSON), &currentCtx) == nil && currentCtx.SessionID == sessionID {
			if _, err := tx.ExecContext(ctx,
				`UPDATE instance_state SET status = 'ended', last_event = ?, context_json = ? WHERE instance_id = ?`,
				tsStr, string(newCtxJSON), instanceID); err != nil {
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

func (s *SQLiteStore) Close() error {
	return s.db.Close()
}

func (s *SQLiteStore) GetAllInstances(ctx context.Context, limit int) ([]InstanceState, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT instance_id, repo, epic, tracker, scope, status, last_event, context_json
		 FROM instance_state ORDER BY CASE status WHEN 'running' THEN 0 WHEN 'stale' THEN 1 ELSE 2 END, last_event DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var instances []InstanceState
	for rows.Next() {
		var inst InstanceState
		var ctxJSON, lastEvent string
		if err := rows.Scan(&inst.InstanceID, &inst.Repo, &inst.Epic, &inst.Tracker, &inst.Scope, &inst.Status, &lastEvent, &ctxJSON); err != nil {
			return nil, err
		}
		if inst.Scope == "" {
			inst.Scope = inst.Epic
		}
		inst.LastEvent, err = time.Parse(time.RFC3339Nano, lastEvent)
		if err != nil {
			return nil, fmt.Errorf("parse last_event time: %w", err)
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

func (s *SQLiteStore) MarkStaleInstances(ctx context.Context, cutoff time.Time) ([]InstanceState, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	cutoffStr := cutoff.UTC().Format(time.RFC3339Nano)
	rows, err := tx.QueryContext(ctx,
		`SELECT instance_id, repo, epic, tracker, scope, last_event, context_json
		 FROM instance_state WHERE status = 'running' AND last_event < ?`, cutoffStr)
	if err != nil {
		return nil, err
	}
	var stale []InstanceState
	for rows.Next() {
		var inst InstanceState
		var lastEvent, ctxJSON string
		if err := rows.Scan(&inst.InstanceID, &inst.Repo, &inst.Epic, &inst.Tracker, &inst.Scope, &lastEvent, &ctxJSON); err != nil {
			rows.Close()
			return nil, err
		}
		inst.Status = "stale"
		inst.LastEvent, _ = time.Parse(time.RFC3339Nano, lastEvent)
		var evtCtx events.Context
		if json.Unmarshal([]byte(ctxJSON), &evtCtx) == nil {
			evtCtx.Status = "stale"
			inst.Context = &evtCtx
		}
		stale = append(stale, inst)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(stale) == 0 {
		return nil, tx.Commit()
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE instance_state SET status = 'stale' WHERE status = 'running' AND last_event < ?`, cutoffStr); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return stale, nil
}

func (s *SQLiteStore) PruneEvents(ctx context.Context, olderThan time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM events WHERE timestamp < ?`, olderThan.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *SQLiteStore) EnqueueCommand(ctx context.Context, instanceID, command string, payload map[string]any) (*Command, error) {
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
		 VALUES (?, ?, ?, ?, 'pending', ?)`,
		cmd.ID, cmd.InstanceID, cmd.Command, string(payloadBytes), cmd.CreatedAt.Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	return cmd, nil
}

func (s *SQLiteStore) PopPendingCommands(ctx context.Context, instanceID string) ([]Command, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx,
		`SELECT id, instance_id, command, payload_json, status, created_at
		 FROM instance_commands WHERE instance_id = ? AND status = 'pending' ORDER BY created_at ASC`, instanceID)
	if err != nil {
		return nil, err
	}
	var cmds []Command
	for rows.Next() {
		var c Command
		var payloadJSON, createdStr string
		if err := rows.Scan(&c.ID, &c.InstanceID, &c.Command, &payloadJSON, &c.Status, &createdStr); err != nil {
			rows.Close()
			return nil, err
		}
		_ = json.Unmarshal([]byte(payloadJSON), &c.Payload)
		c.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdStr)
		cmds = append(cmds, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(cmds) > 0 {
		if _, err := tx.ExecContext(ctx,
			`UPDATE instance_commands SET status = 'delivered' WHERE instance_id = ? AND status = 'pending'`, instanceID); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return cmds, nil
}
