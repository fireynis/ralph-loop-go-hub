package events

import (
	"errors"
	"fmt"
	"time"
)

// Type represents an event type emitted by the Ralph Loop.
type Type string

const (
	TypeSessionStarted     Type = "session.started"
	TypeSessionEnded       Type = "session.ended"
	TypeIterationStarted   Type = "iteration.started"
	TypeIterationCompleted Type = "iteration.completed"
	TypePhaseChanged       Type = "phase.changed"
	TypeTaskClaimed        Type = "task.claimed"
	TypeTaskClosed         Type = "task.closed"
	TypeHeartbeat          Type = "heartbeat"
)

var knownTypes = map[Type]bool{
	TypeSessionStarted:     true,
	TypeSessionEnded:       true,
	TypeIterationStarted:   true,
	TypeIterationCompleted: true,
	TypePhaseChanged:       true,
	TypeTaskClaimed:        true,
	TypeTaskClosed:         true,
	TypeHeartbeat:          true,
}

// Event is the top-level envelope for all Ralph Loop events.
type Event struct {
	EventID    string    `json:"event_id"`
	Type       Type      `json:"type"`
	Timestamp  time.Time `json:"timestamp"`
	InstanceID string    `json:"instance_id"`
	Repo       string    `json:"repo"`
	Epic       string    `json:"epic"`
	Tracker    string    `json:"tracker,omitempty"`
	Scope      string    `json:"scope,omitempty"`
	Data       *Data     `json:"data,omitempty"`
	Context    *Context  `json:"context,omitempty"`
}

// Data carries the event-specific payload fields. Fields are a union
// across all event types; irrelevant fields are left at zero/omitted.
type Data struct {
	Iteration       int     `json:"iteration,omitempty"`
	DurationMs      int64   `json:"duration_ms,omitempty"`
	TaskID          string  `json:"task_id,omitempty"`
	TaskTitle       string  `json:"task_title,omitempty"`
	TaskURL         string  `json:"task_url,omitempty"`
	BranchName      string  `json:"branch_name,omitempty"`
	Passed          *bool   `json:"passed,omitempty"`
	Notes           string  `json:"notes,omitempty"`
	ReviewCycles    int     `json:"review_cycles,omitempty"`
	FinalVerdict    string  `json:"final_verdict,omitempty"`
	Phase           string  `json:"phase,omitempty"`
	From            string  `json:"from,omitempty"`
	To              string  `json:"to,omitempty"`
	Reason          string  `json:"reason,omitempty"`
	Description     string  `json:"description,omitempty"`
	CommitHash      string  `json:"commit_hash,omitempty"`
	Priority        int     `json:"priority,omitempty"`
	Model           string  `json:"model,omitempty"`
	CostUSD         float64 `json:"cost_usd,omitempty"`
	InputTokens     int     `json:"input_tokens,omitempty"`
	OutputTokens    int     `json:"output_tokens,omitempty"`
	MaxIterations   int     `json:"max_iterations,omitempty"`
	SleepSeconds    int     `json:"sleep_seconds,omitempty"`
	MaxReviewCycles int     `json:"max_review_cycles,omitempty"`
}

// Context carries a snapshot of the session state at the time the event
// was emitted, so any single event can reconstruct dashboard state.
type Context struct {
	SessionID        string     `json:"session_id"`
	SessionStart     time.Time  `json:"session_start"`
	MaxIterations    int        `json:"max_iterations"`
	CurrentIteration int        `json:"current_iteration"`
	Status           string     `json:"status"`
	CurrentPhase     string     `json:"current_phase"`
	Analytics        *Analytics `json:"analytics,omitempty"`
}

// Analytics holds aggregated metrics for the session so far.
type Analytics struct {
	PassedCount     int     `json:"passed_count"`
	FailedCount     int     `json:"failed_count"`
	TasksClosed     int     `json:"tasks_closed"`
	InitialReady    int     `json:"initial_ready"`
	CurrentReady    int     `json:"current_ready"`
	TotalTasks      int     `json:"total_tasks,omitempty"`
	BlockedCount    int     `json:"blocked_count,omitempty"`
	AvgDurationMs   int64   `json:"avg_duration_ms"`
	TotalDurationMs int64   `json:"total_duration_ms"`
	TotalCostUSD    float64 `json:"total_cost_usd,omitempty"`
	TotalTokens     int     `json:"total_tokens,omitempty"`
}

// Validate checks that all required fields are present and the event type
// is one of the known constants.
func (e *Event) Validate() error {
	if e.EventID == "" {
		return errors.New("event_id is required")
	}
	if e.Type == "" {
		return errors.New("type is required")
	}
	if !knownTypes[e.Type] {
		return fmt.Errorf("unknown event type: %q", e.Type)
	}
	if e.Timestamp.IsZero() {
		return errors.New("timestamp is required")
	}
	if e.InstanceID == "" {
		return errors.New("instance_id is required")
	}
	if e.Repo == "" {
		return errors.New("repo is required")
	}
	if e.Context == nil {
		return errors.New("context is required")
	}
	if e.Context.SessionID == "" {
		return errors.New("context.session_id is required")
	}
	return nil
}
