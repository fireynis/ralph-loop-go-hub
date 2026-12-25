package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/fireynis/ralph-hub/internal/events"
)

func eventHeadline(evt events.Event) string {
	scope := evt.Scope
	if scope == "" {
		scope = evt.Epic
	}
	target := evt.Repo
	if scope != "" {
		target += " (" + scope + ")"
	}
	if evt.Data != nil {
		switch evt.Type {
		case events.TypeSessionStarted:
			return fmt.Sprintf("[Ralph] %s started session", target)
		case events.TypeSessionEnded:
			if evt.Data.Reason != "" {
				return fmt.Sprintf("[Ralph] %s session ended (%s)", target, evt.Data.Reason)
			}
			return fmt.Sprintf("[Ralph] %s session ended", target)
		case events.TypeIterationCompleted:
			status := "FAILED"
			if evt.Data.Passed != nil && *evt.Data.Passed {
				status = "PASSED"
			}
			if evt.Data.TaskID != "" {
				return fmt.Sprintf("[Ralph] %s iter #%d %s (%s)", target, evt.Data.Iteration, status, evt.Data.TaskID)
			}
			return fmt.Sprintf("[Ralph] %s iter #%d %s", target, evt.Data.Iteration, status)
		case events.TypeTaskClosed:
			if evt.Data.TaskID != "" {
				return fmt.Sprintf("[Ralph] %s closed %s", target, evt.Data.TaskID)
			}
		case events.TypeTaskClaimed:
			if evt.Data.TaskID != "" {
				return fmt.Sprintf("[Ralph] %s claimed %s", target, evt.Data.TaskID)
			}
		}
	}
	return fmt.Sprintf("[Ralph] %s: %s", target, evt.Type)
}

func formatPayload(format string, evt events.Event) ([]byte, string, error) {
	headline := eventHeadline(evt)
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "slack":
		body, err := json.Marshal(map[string]any{"text": headline})
		return body, "application/json", err
	case "discord":
		color := 0x3b82f6
		if evt.Type == events.TypeIterationCompleted && evt.Data != nil && evt.Data.Passed != nil {
			if *evt.Data.Passed {
				color = 0x10b981
			} else {
				color = 0xef4444
			}
		}
		desc := ""
		if evt.Data != nil {
			desc = evt.Data.Notes
			if evt.Data.TaskURL != "" {
				if desc != "" {
					desc += "\n"
				}
				desc += evt.Data.TaskURL
			}
		}
		body, err := json.Marshal(map[string]any{
			"content": headline,
			"embeds": []map[string]any{
				{
					"title":       string(evt.Type),
					"description": desc,
					"color":       color,
				},
			},
		})
		return body, "application/json", err
	case "ntfy":
		return []byte(headline), "text/plain; charset=utf-8", nil
	default: // "raw"
		body, err := json.Marshal(evt)
		return body, "application/json", err
	}
}

func signHMAC(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}
