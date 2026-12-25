package server

import (
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"github.com/fireynis/ralph-hub/internal/config"
	"github.com/fireynis/ralph-hub/internal/store"
	"github.com/fireynis/ralph-hub/internal/webhook"
	"github.com/fireynis/ralph-hub/internal/ws"
)

const (
	wsWriteWait  = 10 * time.Second
	wsPongWait   = 60 * time.Second
	wsPingPeriod = 30 * time.Second
)

// Server ties together the store, WebSocket hub, and webhook dispatcher
// behind an HTTP API.
type Server struct {
	store      store.Store
	hub        *ws.Hub
	dispatcher *webhook.Dispatcher
	config     config.Config
	upgrader   websocket.Upgrader
	frontendFS fs.FS // embedded frontend files, may be nil
}

// New creates a Server with all dependencies wired in.
func New(cfg config.Config, st store.Store, h *ws.Hub, d *webhook.Dispatcher) *Server {
	if len(cfg.Auth.APIKeys) == 0 {
		log.Println("WARNING: no auth.api_keys configured; POST /api/v1/events is running in open mode")
	}
	allowed := make(map[string]bool, len(cfg.CORS.AllowedOrigins))
	for _, o := range cfg.CORS.AllowedOrigins {
		allowed[o] = true
	}
	return &Server{
		store:      st,
		hub:        h,
		dispatcher: d,
		config:     cfg,
		upgrader: websocket.Upgrader{
			CheckOrigin: func(r *http.Request) bool {
				origin := r.Header.Get("Origin")
				if origin == "" {
					return true
				}
				if u, err := url.Parse(origin); err == nil && strings.EqualFold(u.Host, r.Host) {
					return true
				}
				return allowed[origin]
			},
		},
	}
}

// SetFrontendFS sets the embedded frontend filesystem for serving the SPA.
func (s *Server) SetFrontendFS(fsys fs.FS) {
	s.frontendFS = fsys
}

// Handler returns the fully wired http.Handler with all routes registered.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Health check (no auth).
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	})

	// Event ingestion & agent command polling (agent API key auth).
	mux.Handle("POST /api/v1/events",
		authMiddleware(s.config.Auth.APIKeys, http.HandlerFunc(s.handlePostEvent)))
	mux.Handle("GET /api/v1/instances/{id}/commands",
		authMiddleware(s.config.Auth.APIKeys, http.HandlerFunc(s.handlePopCommands)))

	// Read endpoints (dashboard queries).
	mux.HandleFunc("GET /api/v1/instances", s.handleGetInstances)
	mux.HandleFunc("GET /api/v1/instances/{id}/history", s.handleGetInstanceHistory)
	mux.HandleFunc("GET /api/v1/sessions", s.handleGetSessions)
	mux.HandleFunc("GET /api/v1/sessions/{id}", s.handleGetSessionDetail)
	mux.HandleFunc("GET /api/v1/stats", s.handleGetStats)
	mux.HandleFunc("GET /api/v1/settings", s.handleGetSettings)

	// Mutating dashboard endpoints (optional dashboard_key auth).
	mux.Handle("POST /api/v1/sessions/{id}/end",
		dashboardAuthMiddleware(s.config.Auth.DashboardKey, http.HandlerFunc(s.handleEndSession)))
	mux.Handle("POST /api/v1/instances/{id}/commands",
		dashboardAuthMiddleware(s.config.Auth.DashboardKey, http.HandlerFunc(s.handleEnqueueCommand)))
	mux.Handle("POST /api/v1/webhooks/test",
		dashboardAuthMiddleware(s.config.Auth.DashboardKey, http.HandlerFunc(s.handleTestWebhooks)))

	// WebSocket endpoint.
	mux.HandleFunc("GET /api/v1/ws", s.handleWS)

	if s.frontendFS != nil {
		mux.Handle("/", s.spaHandler())
	}

	return corsMiddleware(s.config.CORS.AllowedOrigins, mux)
}

func (s *Server) spaHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Use raw path to preserve percent-encoded slashes (e.g. fireynis%2Fknowledge-ingestor).
		// Go decodes %2F to / in r.URL.Path, which breaks route matching.
		rawPath := r.URL.RawPath
		if rawPath == "" {
			rawPath = r.URL.Path
		}
		path := strings.TrimPrefix(rawPath, "/")
		path = strings.TrimRight(path, "/")

		// Try exact file match first (JS, CSS, images, etc.)
		// Use the decoded path for filesystem lookups since files don't have %2F in names.
		decodedPath := strings.TrimPrefix(r.URL.Path, "/")
		decodedPath = strings.TrimRight(decodedPath, "/")
		if decodedPath != "" {
			if info, err := fs.Stat(s.frontendFS, decodedPath); err == nil && !info.IsDir() {
				http.FileServerFS(s.frontendFS).ServeHTTP(w, r)
				return
			}
		}

		// Next.js static export naming: /sessions -> sessions.html
		// Dynamic routes: /instances/abc -> instances/_.html, /sessions/abc -> sessions/_.html
		candidates := []string{"index.html"}
		if path != "" {
			candidates = []string{path + ".html"}
			candidates = append(candidates, path+"/index.html")
			// Walk up parent directories looking for _.html (dynamic route catch-all).
			remaining := path
			for {
				idx := strings.LastIndex(remaining, "/")
				if idx < 0 {
					break
				}
				candidates = append(candidates, remaining[:idx]+"/_.html")
				remaining = remaining[:idx]
			}
			candidates = append(candidates, "index.html")
		}

		for _, candidate := range candidates {
			if f, err := s.frontendFS.Open(candidate); err == nil {
				f.Close()
				data, err := fs.ReadFile(s.frontendFS, candidate)
				if err != nil {
					http.Error(w, "internal error", http.StatusInternalServerError)
					return
				}
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.Write(data)
				return
			}
		}

		http.NotFound(w, r)
	})
}

// handleWS upgrades an HTTP connection to a WebSocket, registers the client
// with the hub, and manages the read/write loops.
func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("ws upgrade: %v", err)
		return
	}

	ch := make(chan []byte, 256)
	s.hub.Register(ch)

	// Write loop: send hub broadcasts and periodic pings to the WebSocket client.
	go func() {
		ticker := time.NewTicker(wsPingPeriod)
		defer ticker.Stop()
		defer conn.Close()
		for {
			select {
			case msg, ok := <-ch:
				_ = conn.SetWriteDeadline(time.Now().Add(wsWriteWait))
				if !ok {
					_ = conn.WriteMessage(websocket.CloseMessage, []byte{})
					return
				}
				if err := conn.WriteMessage(websocket.TextMessage, msg); err != nil {
					return
				}
			case <-ticker.C:
				_ = conn.SetWriteDeadline(time.Now().Add(wsWriteWait))
				if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
					return
				}
			}
		}
	}()

	// Read loop: discard incoming messages, extend deadline on pong, detect close.
	_ = conn.SetReadDeadline(time.Now().Add(wsPongWait))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(wsPongWait))
	})
	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			break
		}
	}

	s.hub.Unregister(ch)
}
