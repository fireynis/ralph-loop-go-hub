package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/fireynis/ralph-hub/internal/config"
	"github.com/fireynis/ralph-hub/internal/events"
)

const defaultMaxWorkers = 16

// Option configures a Dispatcher.
type Option func(*Dispatcher)

// WithBaseBackoff overrides the initial retry backoff duration.
func WithBaseBackoff(d time.Duration) Option {
	return func(disp *Dispatcher) {
		disp.baseBackoff = d
	}
}

// WithHTTPClient overrides the HTTP client used for deliveries.
func WithHTTPClient(c *http.Client) Option {
	return func(disp *Dispatcher) {
		disp.client = c
	}
}

// Dispatcher fans out events to configured webhook endpoints.
type Dispatcher struct {
	hooks       []config.WebhookConfig
	client      *http.Client
	baseBackoff time.Duration
	sem         chan struct{}
	wg          sync.WaitGroup
}

// New creates a Dispatcher for the given webhook configurations.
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

// Dispatch sends the event to every matching webhook asynchronously.
// It never blocks the caller indefinitely when workers are saturated: if the
// worker pool is full, the delivery is dropped with a warning log.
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

// Close waits for in-flight webhook deliveries to complete or until ctx expires.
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

// matches returns true if the event should be delivered to the given hook.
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

// deliver JSON-marshals the event and POSTs it to the hook URL.
// On failure it retries with exponential backoff up to 3 attempts total.
func (d *Dispatcher) deliver(hook config.WebhookConfig, evt events.Event) {
	body, err := json.Marshal(evt)
	if err != nil {
		log.Printf("webhook: failed to marshal event %s: %v", evt.EventID, err)
		return
	}

	backoff := d.baseBackoff
	const maxAttempts = 3

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		resp, err := d.client.Post(hook.URL, "application/json", bytes.NewReader(body))
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				return
			}
			err = &httpError{statusCode: resp.StatusCode}
		}

		log.Printf("webhook: delivery attempt %d/%d to %s failed: %v", attempt, maxAttempts, hook.URL, err)

		if attempt < maxAttempts && backoff > 0 {
			time.Sleep(backoff)
			backoff *= 2
		}
	}
}

// httpError represents a non-2xx HTTP response.
type httpError struct {
	statusCode int
}

func (e *httpError) Error() string {
	return http.StatusText(e.statusCode)
}
