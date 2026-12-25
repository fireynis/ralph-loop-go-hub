package store

import (
	"context"
	"errors"
	"time"

	"github.com/fireynis/ralph-hub/internal/events"
)

var (
	ErrSessionNotFound     = errors.New("session not found")
	ErrSessionAlreadyEnded = errors.New("session already ended")
)

// InstanceState represents the current state of a Ralph instance.
type InstanceState struct {
	InstanceID string          `json:"instance_id"`
	Repo       string          `json:"repo"`
	Epic       string          `json:"epic,omitempty"`
	Tracker    string          `json:"tracker,omitempty"`
	Scope      string          `json:"scope,omitempty"`
	Status     string          `json:"status"`
	LastEvent  time.Time       `json:"last_event"`
	Context    *events.Context `json:"context"`
}

// IterationRecord represents a single completed iteration.
type IterationRecord struct {
	Iteration    int       `json:"iteration"`
	DurationMs   int64     `json:"duration_ms"`
	TaskID       string    `json:"task_id"`
	TaskTitle    string    `json:"task_title,omitempty"`
	TaskURL      string    `json:"task_url,omitempty"`
	BranchName   string    `json:"branch_name,omitempty"`
	CostUSD      float64   `json:"cost_usd,omitempty"`
	Passed       bool      `json:"passed"`
	Notes        string    `json:"notes"`
	ReviewCycles int       `json:"review_cycles"`
	FinalVerdict string    `json:"final_verdict"`
	Timestamp    time.Time `json:"timestamp"`
}

// Session represents a Ralph loop session.
type Session struct {
	SessionID   string     `json:"session_id"`
	InstanceID  string     `json:"instance_id"`
	Repo        string     `json:"repo"`
	Epic        string     `json:"epic,omitempty"`
	Tracker     string     `json:"tracker,omitempty"`
	Scope       string     `json:"scope,omitempty"`
	StartedAt   time.Time  `json:"started_at"`
	EndedAt     *time.Time `json:"ended_at,omitempty"`
	Iterations  int        `json:"iterations"`
	TasksClosed int        `json:"tasks_closed"`
	PassRate    float64    `json:"pass_rate"`
	EndReason   string     `json:"end_reason,omitempty"`
}

// SessionFilter specifies criteria for querying sessions.
type SessionFilter struct {
	InstanceID string
	Limit      int
	Offset     int
}

// SessionDetail contains a session and all its events.
type SessionDetail struct {
	Session Session        `json:"session"`
	Events  []events.Event `json:"events"`
}

// AggregateStats holds aggregate metrics across all sessions.
type AggregateStats struct {
	TotalSessions    int     `json:"total_sessions"`
	ActiveInstances  int     `json:"active_instances"`
	TotalTasksClosed int     `json:"total_tasks_closed"`
	OverallPassRate  float64 `json:"overall_pass_rate"`
	TotalIterations  int     `json:"total_iterations"`
}

// Command represents a control command queued for a running Ralph instance.
type Command struct {
	ID         string         `json:"id"`
	InstanceID string         `json:"instance_id"`
	Command    string         `json:"command"`
	Payload    map[string]any `json:"payload,omitempty"`
	Status     string         `json:"status"`
	CreatedAt  time.Time      `json:"created_at"`
}

// Store defines the persistence interface for Ralph Hub.
type Store interface {
	SaveEvent(ctx context.Context, event events.Event) error
	GetActiveInstances(ctx context.Context) ([]InstanceState, error)
	GetAllInstances(ctx context.Context, limit int) ([]InstanceState, error)
	MarkStaleInstances(ctx context.Context, cutoff time.Time) ([]InstanceState, error)
	GetInstanceHistory(ctx context.Context, instanceID string, limit int) ([]IterationRecord, error)
	GetSessions(ctx context.Context, filter SessionFilter) ([]Session, error)
	GetSessionDetail(ctx context.Context, sessionID string) (*SessionDetail, error)
	GetAggregateStats(ctx context.Context) (*AggregateStats, error)
	EndSession(ctx context.Context, sessionID string, reason string) (*events.Event, error)
	PruneEvents(ctx context.Context, olderThan time.Time) (int64, error)
	EnqueueCommand(ctx context.Context, instanceID, command string, payload map[string]any) (*Command, error)
	PopPendingCommands(ctx context.Context, instanceID string) ([]Command, error)
	Close() error
}
