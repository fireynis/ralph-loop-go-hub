package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/fireynis/ralph-hub/internal/events"
	"github.com/fireynis/ralph-hub/internal/store"
)

// writeJSON writes data as a JSON response with the given status code.
func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}

// writeError writes a JSON error response.
func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// handlePostEvent receives a new event, validates it, persists it,
// broadcasts it via WebSocket, and dispatches webhooks.
func (s *Server) handlePostEvent(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var evt events.Event
	if err := json.NewDecoder(r.Body).Decode(&evt); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}

	if err := evt.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if err := s.store.SaveEvent(r.Context(), evt); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save event")
		return
	}

	// Broadcast to WebSocket clients.
	data, err := json.Marshal(evt)
	if err == nil {
		s.hub.Broadcast(data)
	}

	// Dispatch webhooks asynchronously.
	s.dispatcher.Dispatch(evt)

	writeJSON(w, http.StatusCreated, evt)
}

// handleGetInstances returns active instances, or all (including stale/ended) when ?include_inactive=true.
func (s *Server) handleGetInstances(w http.ResponseWriter, r *http.Request) {
	var (
		instances []store.InstanceState
		err       error
	)
	if r.URL.Query().Get("include_inactive") == "true" {
		instances, err = s.store.GetAllInstances(r.Context(), 100)
	} else {
		instances, err = s.store.GetActiveInstances(r.Context())
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to get instances")
		return
	}
	if instances == nil {
		instances = []store.InstanceState{}
	}
	writeJSON(w, http.StatusOK, instances)
}

// handleGetInstanceHistory returns the iteration history for a specific instance.
func (s *Server) handleGetInstanceHistory(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "instance id is required")
		return
	}

	limit := 50
	if l := r.URL.Query().Get("limit"); l != "" {
		parsed, err := strconv.Atoi(l)
		if err == nil && parsed > 0 {
			limit = parsed
		}
	}
	if limit > 500 {
		limit = 500
	}

	records, err := s.store.GetInstanceHistory(r.Context(), id, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to get instance history")
		return
	}

	if records == nil {
		records = []store.IterationRecord{}
	}

	writeJSON(w, http.StatusOK, records)
}

// handleGetSessions returns a paginated list of sessions.
func (s *Server) handleGetSessions(w http.ResponseWriter, r *http.Request) {
	filter := store.SessionFilter{}

	if id := r.URL.Query().Get("instance_id"); id != "" {
		filter.InstanceID = id
	}

	filter.Limit = 50
	if l := r.URL.Query().Get("limit"); l != "" {
		parsed, err := strconv.Atoi(l)
		if err == nil && parsed > 0 {
			filter.Limit = parsed
		}
	}
	if filter.Limit > 500 {
		filter.Limit = 500
	}

	if o := r.URL.Query().Get("offset"); o != "" {
		parsed, err := strconv.Atoi(o)
		if err == nil && parsed >= 0 {
			filter.Offset = parsed
		}
	}

	sessions, err := s.store.GetSessions(r.Context(), filter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to get sessions")
		return
	}

	if sessions == nil {
		sessions = []store.Session{}
	}

	writeJSON(w, http.StatusOK, sessions)
}

// handleGetSessionDetail returns the full detail for a single session.
func (s *Server) handleGetSessionDetail(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	detail, err := s.store.GetSessionDetail(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrSessionNotFound) {
			writeError(w, http.StatusNotFound, "session not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to get session detail")
		return
	}

	writeJSON(w, http.StatusOK, detail)
}

// handleGetStats returns aggregate statistics across all sessions.
func (s *Server) handleGetStats(w http.ResponseWriter, r *http.Request) {
	stats, err := s.store.GetAggregateStats(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to get stats")
		return
	}

	writeJSON(w, http.StatusOK, stats)
}

// handleEndSession manually closes a running session by synthesizing
// a session.ended event.
func (s *Server) handleEndSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	var body struct {
		Reason string `json:"reason"`
	}
	// Body is optional; ignore decode errors for empty body.
	json.NewDecoder(r.Body).Decode(&body)

	ev, err := s.store.EndSession(r.Context(), id, body.Reason)
	if err != nil {
		if errors.Is(err, store.ErrSessionNotFound) {
			writeError(w, http.StatusNotFound, "session not found")
			return
		}
		if errors.Is(err, store.ErrSessionAlreadyEnded) {
			writeError(w, http.StatusConflict, "session already ended")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to end session")
		return
	}

	if ev != nil {
		if data, err := json.Marshal(ev); err == nil {
			s.hub.Broadcast(data)
		}
		s.dispatcher.Dispatch(*ev)
	}

	// Return the updated session detail.
	detail, err := s.store.GetSessionDetail(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "session ended but failed to fetch detail")
		return
	}

	writeJSON(w, http.StatusOK, detail)
}

var validCommands = map[string]bool{
	"pause":  true,
	"resume": true,
	"stop":   true,
	"skip":   true,
	"steer":  true,
}

func (s *Server) handleEnqueueCommand(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "instance id is required")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var body struct {
		Command string         `json:"command"`
		Payload map[string]any `json:"payload"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if !validCommands[body.Command] {
		writeError(w, http.StatusBadRequest, "invalid command (valid: pause, resume, stop, skip, steer)")
		return
	}
	cmd, err := s.store.EnqueueCommand(r.Context(), id, body.Command, body.Payload)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to enqueue command")
		return
	}
	if msg, err := json.Marshal(map[string]any{
		"type":        "command.queued",
		"instance_id": id,
		"command":     cmd,
	}); err == nil {
		s.hub.Broadcast(msg)
	}
	writeJSON(w, http.StatusCreated, cmd)
}

func (s *Server) handlePopCommands(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "instance id is required")
		return
	}
	cmds, err := s.store.PopPendingCommands(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to fetch commands")
		return
	}
	if cmds == nil {
		cmds = []store.Command{}
	}
	writeJSON(w, http.StatusOK, cmds)
}

func maskWebhookURL(raw string) string {
	if len(raw) <= 32 {
		return raw
	}
	return raw[:28] + "..."
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	type redactedHook struct {
		Index      int      `json:"index"`
		URL        string   `json:"url"`
		Format     string   `json:"format"`
		HasSecret  bool     `json:"has_secret"`
		Events     []string `json:"events"`
		PassedOnly bool     `json:"passed_only"`
	}
	hooks := make([]redactedHook, 0, len(s.config.Webhooks))
	for i, h := range s.config.Webhooks {
		fmtName := h.Format
		if fmtName == "" {
			fmtName = "raw"
		}
		evts := h.Events
		if evts == nil {
			evts = []string{}
		}
		hooks = append(hooks, redactedHook{
			Index:      i,
			URL:        maskWebhookURL(h.URL),
			Format:     fmtName,
			HasSecret:  h.Secret != "",
			Events:     evts,
			PassedOnly: h.Filter.PassedOnly,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"storage_driver":         s.config.Storage.Driver,
		"retention_days":         s.config.Storage.RetentionDays,
		"stale_timeout":          s.config.Server.ParsedStaleTimeout().String(),
		"api_auth_enabled":       len(s.config.Auth.APIKeys) > 0,
		"dashboard_auth_enabled": s.config.Auth.DashboardKey != "",
		"webhooks":               hooks,
	})
}

func (s *Server) handleTestWebhooks(w http.ResponseWriter, r *http.Request) {
	type testResult struct {
		Index int    `json:"index"`
		URL   string `json:"url"`
		OK    bool   `json:"ok"`
		Error string `json:"error,omitempty"`
	}
	var body struct {
		Index *int `json:"index"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)

	results := []testResult{}
	for i, h := range s.config.Webhooks {
		if body.Index != nil && *body.Index != i {
			continue
		}
		err := s.dispatcher.TestDeliver(r.Context(), h)
		tr := testResult{Index: i, URL: maskWebhookURL(h.URL), OK: err == nil}
		if err != nil {
			tr.Error = err.Error()
		}
		results = append(results, tr)
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}
