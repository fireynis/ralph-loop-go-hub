package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/fireynis/ralph-hub/internal/config"
	"github.com/fireynis/ralph-hub/internal/store"
	"github.com/fireynis/ralph-hub/internal/webhook"
	"github.com/fireynis/ralph-hub/internal/ws"
)

func newTestHandler(t *testing.T) (http.Handler, *ws.Hub) {
	t.Helper()
	return newTestHandlerWithConfig(t, config.Config{
		Auth: config.AuthConfig{
			APIKeys: []config.APIKey{{Name: "test", Key: "test-key"}},
		},
		CORS: config.CORSConfig{
			AllowedOrigins: []string{"http://localhost:3000"},
		},
	})
}

func newTestHandlerWithConfig(t *testing.T, cfg config.Config) (http.Handler, *ws.Hub) {
	t.Helper()
	st, err := store.NewSQLiteStore(":memory:")
	if err != nil {
		t.Fatalf("failed to create store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	h := ws.NewHub()
	d := webhook.New(nil)
	srv := New(cfg, st, h, d)
	return srv.Handler(), h
}

func doReq(h http.Handler, method, target string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, bytes.NewReader(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func validEventJSON() []byte {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	return []byte(`{
		"event_id": "evt-001",
		"type": "session.started",
		"timestamp": "` + now + `",
		"instance_id": "inst-1",
		"repo": "my-repo",
		"epic": "epic-1",
		"context": {
			"session_id": "sess-001",
			"session_start": "` + now + `",
			"max_iterations": 10,
			"current_iteration": 0,
			"status": "running",
			"current_phase": "context-gatherer"
		}
	}`)
}

func TestPostEvent_Unauthorized(t *testing.T) {
	h, _ := newTestHandler(t)
	rec := doReq(h, "POST", "/api/v1/events", validEventJSON(), map[string]string{"Content-Type": "application/json"})
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("expected 401, got %d", rec.Code)
	}
	var body map[string]string
	json.NewDecoder(rec.Body).Decode(&body)
	if body["error"] != "unauthorized" {
		t.Errorf("expected error 'unauthorized', got %q", body["error"])
	}
}

func TestPostEvent_Success(t *testing.T) {
	h, _ := newTestHandler(t)
	rec := doReq(h, "POST", "/api/v1/events", validEventJSON(), map[string]string{
		"Content-Type":  "application/json",
		"Authorization": "Bearer test-key",
	})
	if rec.Code != http.StatusCreated {
		t.Errorf("expected 201, got %d (%s)", rec.Code, rec.Body.String())
	}
}

func TestPostEvent_InvalidJSON(t *testing.T) {
	h, _ := newTestHandler(t)
	rec := doReq(h, "POST", "/api/v1/events", []byte(`{not valid`), map[string]string{
		"Content-Type":  "application/json",
		"Authorization": "Bearer test-key",
	})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", rec.Code)
	}
}

func TestPostEvent_ValidationError(t *testing.T) {
	h, _ := newTestHandler(t)
	rec := doReq(h, "POST", "/api/v1/events", []byte(`{"repo": "test"}`), map[string]string{
		"Content-Type":  "application/json",
		"Authorization": "Bearer test-key",
	})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", rec.Code)
	}
}

func TestGetInstances_Empty(t *testing.T) {
	h, _ := newTestHandler(t)
	rec := doReq(h, "GET", "/api/v1/instances", nil, nil)
	if rec.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", rec.Code)
	}
	var instances []store.InstanceState
	json.NewDecoder(rec.Body).Decode(&instances)
	if instances == nil || len(instances) != 0 {
		t.Errorf("expected empty non-nil array, got %#v", instances)
	}
}

func TestGetInstances_WithData(t *testing.T) {
	h, _ := newTestHandler(t)
	post := doReq(h, "POST", "/api/v1/events", validEventJSON(), map[string]string{
		"Content-Type":  "application/json",
		"Authorization": "Bearer test-key",
	})
	if post.Code != http.StatusCreated {
		t.Fatalf("expected 201 on post, got %d", post.Code)
	}

	rec := doReq(h, "GET", "/api/v1/instances", nil, nil)
	if rec.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", rec.Code)
	}
	var instances []store.InstanceState
	json.NewDecoder(rec.Body).Decode(&instances)
	if len(instances) != 1 || instances[0].InstanceID != "inst-1" {
		t.Fatalf("unexpected instances: %+v", instances)
	}
}

func TestGetStats(t *testing.T) {
	h, _ := newTestHandler(t)
	doReq(h, "POST", "/api/v1/events", validEventJSON(), map[string]string{
		"Content-Type":  "application/json",
		"Authorization": "Bearer test-key",
	})

	rec := doReq(h, "GET", "/api/v1/stats", nil, nil)
	if rec.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", rec.Code)
	}
	var stats store.AggregateStats
	json.NewDecoder(rec.Body).Decode(&stats)
	if stats.TotalSessions != 1 || stats.ActiveInstances != 1 {
		t.Errorf("unexpected stats: %+v", stats)
	}
}

func TestHealthz(t *testing.T) {
	h, _ := newTestHandler(t)
	rec := doReq(h, "GET", "/healthz", nil, nil)
	if rec.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", rec.Code)
	}
}

func TestCORS_PreflightRequest(t *testing.T) {
	h, _ := newTestHandler(t)
	rec := doReq(h, "OPTIONS", "/api/v1/instances", nil, map[string]string{"Origin": "http://localhost:3000"})
	if rec.Code != http.StatusNoContent {
		t.Errorf("expected 204, got %d", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:3000" {
		t.Errorf("Allow-Origin = %q", got)
	}
}

func TestCORS_AllowedAndDisallowedOrigins(t *testing.T) {
	h, _ := newTestHandler(t)
	rec := doReq(h, "GET", "/api/v1/instances", nil, map[string]string{"Origin": "http://localhost:3000"})
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:3000" {
		t.Errorf("allowed origin header = %q", got)
	}
	rec = doReq(h, "GET", "/api/v1/instances", nil, map[string]string{"Origin": "http://evil.example.com"})
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("disallowed origin should omit header, got %q", got)
	}
}

func TestEndSession_SuccessAndBroadcasts(t *testing.T) {
	h, hub := newTestHandler(t)
	ch := make(chan []byte, 4)
	hub.Register(ch)
	defer hub.Unregister(ch)

	doReq(h, "POST", "/api/v1/events", validEventJSON(), map[string]string{
		"Content-Type":  "application/json",
		"Authorization": "Bearer test-key",
	})
	<-ch // drain session.started broadcast

	rec := doReq(h, "POST", "/api/v1/sessions/sess-001/end", []byte(`{"reason":"stale"}`), map[string]string{
		"Content-Type": "application/json",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}

	var detail store.SessionDetail
	json.NewDecoder(rec.Body).Decode(&detail)
	if detail.Session.EndedAt == nil {
		t.Error("expected ended_at set")
	}

	select {
	case msg := <-ch:
		if !bytes.Contains(msg, []byte(`"session.ended"`)) {
			t.Errorf("expected session.ended WS broadcast, got %s", string(msg))
		}
	default:
		t.Error("expected WS broadcast on EndSession")
	}
}

func TestEndSession_NotFound(t *testing.T) {
	h, _ := newTestHandler(t)
	rec := doReq(h, "POST", "/api/v1/sessions/nonexistent/end", nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d", rec.Code)
	}
}

func TestEndSession_AlreadyEnded(t *testing.T) {
	h, _ := newTestHandler(t)
	doReq(h, "POST", "/api/v1/events", validEventJSON(), map[string]string{
		"Content-Type":  "application/json",
		"Authorization": "Bearer test-key",
	})
	doReq(h, "POST", "/api/v1/sessions/sess-001/end", nil, nil)
	rec := doReq(h, "POST", "/api/v1/sessions/sess-001/end", nil, nil)
	if rec.Code != http.StatusConflict {
		t.Errorf("expected 409, got %d", rec.Code)
	}
}

func TestCommands_EnqueueAndPopAndDashboardAuth(t *testing.T) {
	h, _ := newTestHandlerWithConfig(t, config.Config{
		Auth: config.AuthConfig{
			APIKeys:      []config.APIKey{{Name: "agent", Key: "agent-key"}},
			DashboardKey: "dash-key",
		},
		Webhooks: []config.WebhookConfig{
			{URL: "https://hooks.slack.com/services/T0/B0/SECRET", Format: "slack", Secret: "shh"},
		},
	})

	// Missing dashboard key on POST command -> 401.
	rec := doReq(h, "POST", "/api/v1/instances/inst-1/commands", []byte(`{"command":"pause"}`), nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without dashboard key, got %d", rec.Code)
	}

	// Valid dashboard key -> 201.
	rec = doReq(h, "POST", "/api/v1/instances/inst-1/commands", []byte(`{"command":"steer","payload":{"note":"check tests"}}`), map[string]string{
		"X-Dashboard-Key": "dash-key",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d (%s)", rec.Code, rec.Body.String())
	}

	// GET commands requires agent API key.
	rec = doReq(h, "GET", "/api/v1/instances/inst-1/commands", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without agent key, got %d", rec.Code)
	}
	rec = doReq(h, "GET", "/api/v1/instances/inst-1/commands", nil, map[string]string{
		"Authorization": "Bearer agent-key",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var cmds []store.Command
	json.NewDecoder(rec.Body).Decode(&cmds)
	if len(cmds) != 1 || cmds[0].Command != "steer" {
		t.Fatalf("unexpected commands: %+v", cmds)
	}

	// GET /api/v1/settings redacts webhook secret and reports auth flags.
	rec = doReq(h, "GET", "/api/v1/settings", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("settings status = %d", rec.Code)
	}
	if bytes.Contains(rec.Body.Bytes(), []byte("shh")) {
		t.Error("settings endpoint must not expose webhook secret")
	}
}
