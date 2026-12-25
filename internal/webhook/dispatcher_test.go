package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fireynis/ralph-hub/internal/config"
	"github.com/fireynis/ralph-hub/internal/events"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func makeResponse(code int) *http.Response {
	return &http.Response{
		StatusCode: code,
		Body:       io.NopCloser(bytes.NewReader(nil)),
		Header:     make(http.Header),
	}
}

func boolPtr(b bool) *bool { return &b }

func makeEvent(t events.Type, passed *bool) events.Event {
	return events.Event{
		EventID:    "evt-1",
		Type:       t,
		Timestamp:  time.Now(),
		InstanceID: "inst-1",
		Repo:       "test/repo",
		Data:       &events.Data{Passed: passed},
		Context: &events.Context{
			SessionID: "sess-1",
		},
	}
}

func TestMatches_EmptyEventsMatchesAll(t *testing.T) {
	d := New(nil)
	hook := config.WebhookConfig{URL: "http://example.com"}
	for _, typ := range []events.Type{
		events.TypeSessionStarted,
		events.TypeIterationCompleted,
		events.TypeTaskClosed,
	} {
		evt := makeEvent(typ, nil)
		if !d.matches(hook, evt) {
			t.Errorf("expected empty events list to match %s", typ)
		}
	}
}

func TestMatches_EventTypeFiltering(t *testing.T) {
	d := New(nil)
	hook := config.WebhookConfig{
		URL:    "http://example.com",
		Events: []string{"session.started", "task.closed"},
	}

	tests := []struct {
		typ  events.Type
		want bool
	}{
		{events.TypeSessionStarted, true},
		{events.TypeTaskClosed, true},
		{events.TypeIterationCompleted, false},
		{events.TypePhaseChanged, false},
	}

	for _, tc := range tests {
		evt := makeEvent(tc.typ, nil)
		got := d.matches(hook, evt)
		if got != tc.want {
			t.Errorf("matches(%s) = %v, want %v", tc.typ, got, tc.want)
		}
	}
}

func TestMatches_PassedOnlyFilter(t *testing.T) {
	d := New(nil)
	hook := config.WebhookConfig{URL: "http://example.com"}
	hook.Filter.PassedOnly = true

	tests := []struct {
		name   string
		passed *bool
		want   bool
	}{
		{"passed true", boolPtr(true), true},
		{"passed false", boolPtr(false), false},
		{"passed nil", nil, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			evt := makeEvent(events.TypeIterationCompleted, tc.passed)
			got := d.matches(hook, evt)
			if got != tc.want {
				t.Errorf("matches() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestMatches_PassedOnlyWithNilData(t *testing.T) {
	d := New(nil)
	hook := config.WebhookConfig{URL: "http://example.com"}
	hook.Filter.PassedOnly = true

	evt := events.Event{
		EventID:    "evt-1",
		Type:       events.TypeSessionStarted,
		Timestamp:  time.Now(),
		InstanceID: "inst-1",
		Repo:       "test/repo",
		Data:       nil,
		Context:    &events.Context{SessionID: "sess-1"},
	}

	if d.matches(hook, evt) {
		t.Error("expected passed_only to reject event with nil Data")
	}
}

func TestMatches_EventTypeAndPassedOnlyCombined(t *testing.T) {
	d := New(nil)
	hook := config.WebhookConfig{
		URL:    "http://example.com",
		Events: []string{"iteration.completed"},
	}
	hook.Filter.PassedOnly = true

	if !d.matches(hook, makeEvent(events.TypeIterationCompleted, boolPtr(true))) {
		t.Error("expected match for correct type + passed=true")
	}
	if d.matches(hook, makeEvent(events.TypeIterationCompleted, boolPtr(false))) {
		t.Error("expected no match for correct type + passed=false")
	}
	if d.matches(hook, makeEvent(events.TypeSessionStarted, boolPtr(true))) {
		t.Error("expected no match for wrong type even with passed=true")
	}
}

func TestDeliver_PayloadArrivesCorrectly(t *testing.T) {
	var mu sync.Mutex
	var received events.Event
	called := false

	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			mu.Lock()
			defer mu.Unlock()
			called = true
			if ct := r.Header.Get("Content-Type"); ct != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", ct)
			}
			if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
				t.Errorf("failed to decode body: %v", err)
			}
			return makeResponse(http.StatusOK), nil
		}),
	}

	evt := makeEvent(events.TypeTaskClosed, boolPtr(true))
	evt.Data.TaskID = "task-42"

	hook := config.WebhookConfig{URL: "http://example.com/hook"}
	d := New([]config.WebhookConfig{hook}, WithHTTPClient(client), WithBaseBackoff(time.Millisecond))
	d.deliver(hook, evt)

	mu.Lock()
	defer mu.Unlock()
	if !called {
		t.Fatal("webhook handler was never called")
	}
	if received.EventID != evt.EventID || received.Type != evt.Type {
		t.Errorf("unexpected event: %+v", received)
	}
	if received.Data == nil || received.Data.TaskID != "task-42" {
		t.Errorf("TaskID not delivered correctly")
	}
}

func TestDeliver_RetriesOnFailure(t *testing.T) {
	var attempts atomic.Int32
	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if attempts.Add(1) < 3 {
				return makeResponse(http.StatusInternalServerError), nil
			}
			return makeResponse(http.StatusOK), nil
		}),
	}

	hook := config.WebhookConfig{URL: "http://example.com/hook"}
	d := New([]config.WebhookConfig{hook}, WithHTTPClient(client), WithBaseBackoff(time.Millisecond))
	d.deliver(hook, makeEvent(events.TypeSessionStarted, nil))

	if got := int(attempts.Load()); got != 3 {
		t.Errorf("expected 3 attempts, got %d", got)
	}
}

func TestDeliver_GivesUpAfterMaxAttempts(t *testing.T) {
	var attempts atomic.Int32
	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			attempts.Add(1)
			return makeResponse(http.StatusInternalServerError), nil
		}),
	}

	hook := config.WebhookConfig{URL: "http://example.com/hook"}
	d := New([]config.WebhookConfig{hook}, WithHTTPClient(client), WithBaseBackoff(time.Millisecond))
	d.deliver(hook, makeEvent(events.TypeSessionStarted, nil))

	if got := int(attempts.Load()); got != 3 {
		t.Errorf("expected 3 attempts (max), got %d", got)
	}
}

func TestDispatch_AsyncDeliveryAndClose(t *testing.T) {
	var received atomic.Int32
	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			received.Add(1)
			return makeResponse(http.StatusOK), nil
		}),
	}

	hooks := []config.WebhookConfig{
		{URL: "http://example.com/1"},
		{URL: "http://example.com/2"},
	}

	d := New(hooks, WithHTTPClient(client), WithBaseBackoff(time.Millisecond))
	d.Dispatch(makeEvent(events.TypeSessionStarted, nil))

	if err := d.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := int(received.Load()); got != 2 {
		t.Errorf("expected 2 deliveries, got %d", got)
	}
}

func TestDispatch_SkipsNonMatchingHooks(t *testing.T) {
	var received atomic.Int32
	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			received.Add(1)
			return makeResponse(http.StatusOK), nil
		}),
	}

	hooks := []config.WebhookConfig{
		{URL: "http://example.com/1", Events: []string{"task.closed"}},
	}

	d := New(hooks, WithHTTPClient(client), WithBaseBackoff(time.Millisecond))
	d.Dispatch(makeEvent(events.TypeSessionStarted, nil))
	_ = d.Close(context.Background())

	if got := int(received.Load()); got != 0 {
		t.Errorf("expected 0 deliveries for non-matching event, got %d", got)
	}
}

func TestFormatPayloadAndHMAC(t *testing.T) {
	evt := makeEvent(events.TypeIterationCompleted, boolPtr(true))
	evt.Data.Iteration = 2
	evt.Data.TaskID = "ENG-9"

	slackBody, slackCT, err := formatPayload("slack", evt)
	if err != nil || slackCT != "application/json" || !bytes.Contains(slackBody, []byte(`"text"`)) {
		t.Errorf("unexpected slack payload: ct=%s err=%v body=%s", slackCT, err, slackBody)
	}
	discordBody, _, err := formatPayload("discord", evt)
	if err != nil || !bytes.Contains(discordBody, []byte(`"content"`)) || !bytes.Contains(discordBody, []byte(`"embeds"`)) {
		t.Errorf("unexpected discord payload: err=%v body=%s", err, discordBody)
	}
	ntfyBody, ntfyCT, err := formatPayload("ntfy", evt)
	if err != nil || !bytes.Contains([]byte(ntfyCT), []byte("text/plain")) || len(ntfyBody) == 0 {
		t.Errorf("unexpected ntfy payload: ct=%s err=%v body=%s", ntfyCT, err, ntfyBody)
	}

	var gotSig string
	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			gotSig = r.Header.Get("X-Ralph-Signature-256")
			return makeResponse(http.StatusOK), nil
		}),
	}
	hook := config.WebhookConfig{URL: "http://example.com/hook", Format: "slack", Secret: "my-secret"}
	d := New([]config.WebhookConfig{hook}, WithHTTPClient(client), WithBaseBackoff(time.Millisecond))
	d.deliver(hook, evt)
	if len(gotSig) < 10 || gotSig[:7] != "sha256=" {
		t.Errorf("expected sha256= signature header, got %q", gotSig)
	}
}
