package webhook

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/fireynis/ralph-hub/internal/config"
	"github.com/fireynis/ralph-hub/internal/events"
)

const defaultMaxWorkers = 16

type Option func(*Dispatcher)

func WithBaseBackoff(d time.Duration) Option {
	return func(disp *Dispatcher) {
		disp.baseBackoff = d
	}
}

func WithHTTPClient(c *http.Client) Option {
	return func(disp *Dispatcher) {
		disp.client = c
	}
}

type Dispatcher struct {
	hooks       []config.WebhookConfig
	client      *http.Client
	baseBackoff time.Duration
	sem         chan struct{}
	wg          sync.WaitGroup
}

func New(hooks []config.WebhookConfig, opts ...Option) *Dispatcher {
	d := &Dispatcher{
		hooks: hooks,
		client: &http.Client{
			Timeout: 10 * time.Second,
		},
		baseBackoff: 1 * time.Second,
		sem:         make(chan struct{}, defaultMaxWorkers),
	}
	for _, opt := range opts {
		opt(d)
	}
	return d
}

func (d *Dispatcher) Dispatch(evt events.Event) {
	for _, hook := range d.hooks {
		if !d.matches(hook, evt) {
			continue
		}
		select {
		case d.sem <- struct{}{}:
			d.wg.Add(1)
			go func(h config.WebhookConfig) {
				defer d.wg.Done()
				defer func() { <-d.sem }()
				d.deliver(h, evt)
			}(hook)
		default:
			log.Printf("webhook: worker pool full, dropping event %s for %s", evt.EventID, hook.URL)
		}
	}
}

func (d *Dispatcher) Close(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		d.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// TestDeliver synchronously sends a synthetic test event to hook and returns any error.
func (d *Dispatcher) TestDeliver(ctx context.Context, hook config.WebhookConfig) error {
	passed := true
	evt := events.Event{
		EventID:    "test-" + fmt.Sprintf("%d", time.Now().UnixNano()),
		Type:       events.TypeIterationCompleted,
		Timestamp:  time.Now().UTC(),
		InstanceID: "ralph-hub/test",
		Repo:       "ralph-hub",
		Scope:      "webhook-test",
		Data: &events.Data{
			Iteration:    1,
			TaskID:       "TEST-1",
			Passed:       &passed,
			FinalVerdict: "APPROVED",
			Notes:        "Synthetic test delivery from Ralph Hub",
		},
		Context: &events.Context{
			SessionID:    "test-session",
			Status:       "running",
			CurrentPhase: "reviewer",
		},
	}
	return d.sendOnce(ctx, hook, evt)
}

func (d *Dispatcher) matches(hook config.WebhookConfig, evt events.Event) bool {
	if len(hook.Events) > 0 {
		found := false
		for _, e := range hook.Events {
			if e == string(evt.Type) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	if hook.Filter.PassedOnly {
		if evt.Data == nil || evt.Data.Passed == nil || !*evt.Data.Passed {
			return false
		}
	}
	return true
}

func (d *Dispatcher) sendOnce(ctx context.Context, hook config.WebhookConfig, evt events.Event) error {
	body, contentType, err := formatPayload(hook.Format, evt)
	if err != nil {
		return fmt.Errorf("format payload: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hook.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", contentType)
	if hook.Secret != "" {
		req.Header.Set("X-Ralph-Signature-256", signHMAC(hook.Secret, body))
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	return &httpError{statusCode: resp.StatusCode}
}

func (d *Dispatcher) deliver(hook config.WebhookConfig, evt events.Event) {
	backoff := d.baseBackoff
	const maxAttempts = 3

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		err := d.sendOnce(context.Background(), hook, evt)
		if err == nil {
			return
		}
		log.Printf("webhook: delivery attempt %d/%d to %s failed: %v", attempt, maxAttempts, hook.URL, err)
		if attempt < maxAttempts && backoff > 0 {
			time.Sleep(backoff)
			backoff *= 2
		}
	}
}

type httpError struct {
	statusCode int
}

func (e *httpError) Error() string {
	return http.StatusText(e.statusCode)
}
