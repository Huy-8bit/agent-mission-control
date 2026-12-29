// Package server is the HTTP API, the event stream and the background workers.
package server

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"path"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"missioncontrol/internal/config"
	"missioncontrol/internal/ingest"
	"missioncontrol/internal/live"
	"missioncontrol/internal/webui"
)

type Server struct {
	cfg        config.Server
	pool       *pgxpool.Pool
	in         *ingest.Ingestor
	hub        *live.Hub
	log        *slog.Logger
	started    time.Time
	process    uuid.UUID // of this start; see power.go
	schema     int
	hosts      map[string]bool
	workers    workerStates
	loginRate  *limiter
	settings   settingsCache
	pickers    pickers
	scans      scans
	asks       asks
	plugins    pluginJobs
	repo       repoCache
	packing    chan struct{}                   // see large
	changing   sync.Map                        // changes of knowledge that somebody works on, by ID
	fileJobs   sync.Map                        // *fileJob by the ID of an upload or export
	diskFree   func(dir string) (int64, error) // instead of asking the system; for tests
	lookFailed sync.Map                        // when a machine did not answer a look at its knowledge
	updating   updateRequests
	captures   captures
	bot        atomic.Pointer[telegram] // set while it works
	blobs      blobs
	delivering sync.Mutex      // one delivery of messages at a time
	closing    context.Context // ends long polls and streams at shutdown
}

func New(closing context.Context, cfg config.Server, pool *pgxpool.Pool, in *ingest.Ingestor, hub *live.Hub, log *slog.Logger, schema int) *Server {
	s := &Server{cfg: cfg, pool: pool, in: in, hub: hub, log: log, started: time.Now().UTC(), process: uuid.New(), schema: schema,
		hosts: map[string]bool{}, loginRate: newLimiter(10, time.Minute), closing: closing, packing: make(chan struct{}, 1)}
	s.blobs.root = cfg.DataDir
	s.workers.m = map[string]*workerState{}
	add := func(h string) { s.hosts[strings.ToLower(h)] = true }
	add(cfg.PublicURL.Host)
	for _, h := range cfg.AllowedHosts {
		add(h)
	}
	if _, port, err := net.SplitHostPort(cfg.Addr); err == nil {
		for _, h := range []string{"localhost", "127.0.0.1", "[::1]"} {
			add(h + ":" + port)
		}
	}
	return s
}

// Role groups. A route lists who may call it.
type access int

const (
	public access = iota
	readers
	admins
	collectors
	mcpClients
)

type handler func(w http.ResponseWriter, r *http.Request) error

type Route struct {
	Method, Path string
	access       access
	h            handler
}

// Routes returns all API routes. A test compares them with api/openapi.yaml.
func (s *Server) Routes() []Route {
	return slices.Concat([]Route{
		{"POST", "/auth/login", public, s.login},
		{"POST", "/auth/logout", public, s.logout},
		{"GET", "/auth/me", readers, s.me},
		{"POST", "/auth/login-codes", admins, s.createLoginCode},
		{"GET", "/overview", readers, s.overview},
		{"GET", "/analytics", readers, s.analytics},
		{"GET", "/usage", readers, s.usage},
		{"GET", "/inbox", readers, s.inbox},
		{"POST", "/inbox/dismiss", admins, s.dismissInbox},
		{"GET", "/activity", readers, s.activity},
		{"GET", "/channel", readers, s.getChannel},
		{"GET", "/attachments", readers, s.listAttachments},
		{"POST", "/attachments", admins, s.uploadAttachment},
		{"GET", "/attachments/{id}", readers, s.getAttachment},
		{"DELETE", "/attachments/{id}", admins, s.deleteAttachment},
		{"GET", "/attachments/{id}/content", readers, s.attachmentContent},
		{"GET", "/attachments/{id}/text", readers, s.attachmentText},
		{"POST", "/attachments/{id}/links", admins, s.linkAttachment},
		{"DELETE", "/attachments/{id}/links", admins, s.unlinkAttachment},
		{"GET", "/workspaces", readers, s.listWorkspaces},
		{"POST", "/workspaces", admins, s.createWorkspace},
		{"GET", "/workspaces/{id}", readers, s.getWorkspace},
		{"PATCH", "/workspaces/{id}", admins, s.patchWorkspace},
		{"DELETE", "/workspaces/{id}", admins, s.archiveWorkspace},
		{"GET", "/projects", readers, s.listProjects},
		{"PUT", "/projects/{id}", admins, s.putProject},
		{"DELETE", "/projects/{id}", admins, s.deleteProject},
		{"GET", "/repositories", readers, s.listRepositories},
		{"PATCH", "/repositories/{id}", admins, s.patchRepository},
		{"GET", "/machines", readers, s.listMachines},
		{"PATCH", "/machines/{id}", admins, s.patchMachine},
		{"POST", "/machines/{id}/choose-directory", admins, s.chooseDirectory},
		{"POST", "/machines/{id}/scan-directory", admins, s.scanDirectory},
		{"GET", "/machines/{id}/power", readers, s.getPower},
		{"POST", "/machines/{id}/power", admins, s.postPower},
		{"POST", "/machines/{id}/power/{request_id}/cancel", admins, s.postPowerCancel},
		{"GET", "/factory", readers, s.getFactory},
		{"PUT", "/factory/roles/{id}", admins, s.putRole},
		{"DELETE", "/factory/roles/{id}", admins, s.deleteRole},
		{"PUT", "/factory/workflows/{id}", admins, s.putWorkflow},
		{"DELETE", "/factory/workflows/{id}", admins, s.deleteWorkflow},
		{"POST", "/tasks/{id}/messages", admins, s.sendMessage},
		{"DELETE", "/tasks/{id}/messages/{message_id}", admins, s.deleteMessage},
		{"POST", "/tasks/{id}/permission-mode", admins, s.setPermission},
		{"POST", "/tasks/{id}/send-back", admins, s.sendBack},
		{"GET", "/sessions", readers, s.listSessions},
		{"GET", "/sessions/{id}", readers, s.getSession},
		{"POST", "/sessions/{id}/resume", admins, s.resumeSession},
		{"GET", "/graph", readers, s.graph},
		{"GET", "/agents/{id}", readers, s.getAgent},
		{"GET", "/tool-calls", readers, s.listToolCalls},
		{"GET", "/timeline", readers, s.timeline},
		{"GET", "/tasks", readers, s.listTasks},
		{"POST", "/tasks", admins, s.createTask},
		{"GET", "/task-views", readers, s.countViews},
		{"POST", "/tasks/bulk", admins, s.bulkTasks},
		{"GET", "/tasks/{id}/revisions", readers, s.listRevisions},
		{"GET", "/tasks/{id}", readers, s.getTask},
		{"PATCH", "/tasks/{id}", admins, s.patchTask},
		{"POST", "/tasks/{id}/status", admins, s.setTaskStatus},
		{"POST", "/tasks/{id}/dependencies", admins, s.addDependency},
		{"DELETE", "/tasks/{id}/dependencies/{dep_id}", admins, s.removeDependency},
		{"POST", "/tasks/{id}/sessions", admins, s.linkSession},
		{"POST", "/tasks/{id}/merge", admins, s.mergeTask},
		{"POST", "/tasks/{id}/run", admins, s.runTask},
		{"GET", "/task-graph", readers, s.taskGraph},
		{"GET", "/executions/{id}", readers, s.getExecution},
		{"POST", "/executions/{id}/cancel", admins, s.cancelExecution},
		{"GET", "/execution-targets", readers, s.executionTargets},
		{"GET", "/events", readers, s.listEvents},
		{"GET", "/events/{event_id}", readers, s.getEvent},
		{"GET", "/stream", readers, s.stream},
		{"GET", "/changes", readers, s.listChanges},
		{"GET", "/artifacts", readers, s.listArtifacts},
		{"GET", "/artifacts/{id}", readers, s.getArtifact},
		{"GET", "/approvals", readers, s.listApprovals},
		{"GET", "/approvals/{id}/change", readers, s.approvalChange},
		{"POST", "/approvals/{id}/decision", admins, s.decideApproval},
		{"GET", "/providers", readers, s.listProviders},
		{"GET", "/notifications", readers, s.listNotifications},
		{"POST", "/notifications/read", admins, s.readNotifications},
		{"GET", "/settings", readers, s.getSettings},
		{"PUT", "/settings", admins, s.putSettings},
		{"GET", "/tokens", admins, s.listTokens},
		{"POST", "/tokens", admins, s.createToken},
		{"DELETE", "/tokens/{id}", admins, s.revokeToken},
		{"GET", "/audit", admins, s.listAudit},
		{"GET", "/system", readers, s.system},
		{"GET", "/app", readers, s.appInfo},
		{"POST", "/app/update", admins, s.updateApp},
		{"POST", "/app/improve", admins, s.improve},
		{"GET", "/dead-letters", admins, s.listDeadLetters},
		{"POST", "/dead-letters/{id}/retry", admins, s.retryDeadLetter},
		{"POST", "/collector/register", collectors, s.collectorRegister},
		{"POST", "/collector/events", collectors, s.collectorEvents},
		{"POST", "/collector/heartbeat", collectors, s.collectorHeartbeat},
		{"GET", "/collector/commands", collectors, s.collectorCommands},
		{"POST", "/collector/commands/{id}/ack", collectors, s.collectorAck},
		{"POST", "/collector/power/{id}/begin", collectors, s.collectorPowerBegin},
		{"POST", "/collector/power/{id}/result", collectors, s.collectorPowerResult},
		{"GET", "/collector/approvals/{id}", collectors, s.collectorApproval},
		{"GET", "/collector/attachments/{id}", collectors, s.collectorAttachment},
		{"POST", "/collector/pictures", collectors, s.collectorPicture},
		{"POST", "/mcp/call", mcpClients, s.mcpCall},
		{"GET", "/assistant/conversations", readers, s.listConversations},
		{"POST", "/assistant/conversations", admins, s.startConversation},
		{"POST", "/assistant/call", collectors, s.assistantCall},
	}, s.knowledgeRoutes(), s.knowledgeSearchRoutes(), s.pluginRoutes(), s.skillRoutes(), s.profileRoutes())
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	for _, rt := range s.Routes() {
		mux.Handle(rt.Method+" /api/v1"+rt.Path, s.wrap(rt))
	}
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { writeError(w, notFound("route")) })
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := s.pool.Ping(ctx); err != nil {
			http.Error(w, "database is not reachable", http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, "ok\n")
	})
	mux.Handle("/", s.web())
	return s.guard(mux)
}

// guard applies to every request, API or not.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				s.log.Error("panic", "path", r.URL.Path, "error", v, "stack", string(debug.Stack()))
				writeError(w, errors.New("panic"))
			}
		}()
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		if !s.hosts[strings.ToLower(r.Host)] && r.URL.Path != "/healthz" {
			writeError(w, &apiError{Status: http.StatusMisdirectedRequest, Code: "bad_host", Message: "This host name is not allowed. Set AMC_PUBLIC_URL or AMC_ALLOWED_HOSTS."})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) wrap(rt Route) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		w.Header().Set("Cache-Control", "no-store")
		err := func() error {
			if rt.access != public {
				p, err := s.authenticate(r, rt.access)
				if err != nil {
					return err
				}
				if !allowed(rt.access, p.Role) {
					return &apiError{Status: 403, Code: "forbidden", Message: "Your role does not allow this."}
				}
				r = r.WithContext(context.WithValue(r.Context(), principalKey{}, p))
			}
			if r.Method != http.MethodGet && !s.sameOrigin(r) {
				return &apiError{Status: 403, Code: "cross_origin", Message: "Cross-origin requests are not allowed."}
			}
			return rt.h(w, r)
		}()
		if err != nil {
			if status(err) == 500 && r.Context().Err() == nil {
				s.log.Error("request failed", "method", r.Method, "path", rt.Path, "error", err)
			}
			writeError(w, err)
		}
		if d := time.Since(start); d > time.Second && rt.access != collectors && rt.Path != "/stream" {
			s.log.Warn("slow request", "method", r.Method, "path", rt.Path, "ms", d.Milliseconds())
		}
	})
}

func (s *Server) web() http.Handler {
	files, ok := webui.FS()
	if !ok {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "The web app is not part of this build. Run \"make web\" and build again.", http.StatusNotFound)
		})
	}
	server := http.FileServerFS(files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if st, err := fs.Stat(files, name); err == nil && !st.IsDir() && name != "index.html" {
			if strings.HasPrefix(name, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			server.ServeHTTP(w, r)
			return
		}
		// Client-side routes get the app itself.
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, files, "index.html")
	})
}

// --- errors ---

type apiError struct {
	Status  int               `json:"-"`
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
	Needed  int64             `json:"needed,omitempty"` // bytes, with no_space
	Free    int64             `json:"free,omitempty"`
}

func (e *apiError) Error() string { return e.Code + ": " + e.Message }

func badRequest(format string, a ...any) error {
	return &apiError{Status: 400, Code: "invalid", Message: fmt.Sprintf(format, a...)}
}
func invalidField(name, message string) error {
	return &apiError{Status: 400, Code: "invalid", Message: message, Fields: map[string]string{name: message}}
}
func conflict(format string, a ...any) error {
	return &apiError{Status: 409, Code: "conflict", Message: fmt.Sprintf(format, a...)}
}
func notFound(what string) error {
	return &apiError{Status: 404, Code: "not_found", Message: "This " + what + " does not exist."}
}

func status(err error) int {
	var e *apiError
	if errors.As(err, &e) {
		return e.Status
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return 404
	}
	if noSpace(err) != nil {
		return 507
	}
	return 500
}

func writeError(w http.ResponseWriter, err error) {
	var e *apiError
	var pg *pgconn.PgError
	switch full := noSpace(err); {
	case full != nil:
		e = full
	case errors.As(err, &e):
	case errors.Is(err, pgx.ErrNoRows):
		e = &apiError{Status: 404, Code: "not_found", Message: "This item does not exist."}
	case errors.Is(err, ingest.ErrBusy):
		w.Header().Set("Retry-After", "1")
		e = &apiError{Status: 429, Code: "busy", Message: "The ingest queue is full. Try again."}
	case errors.As(err, &pg) && pg.Code == "23503":
		e = &apiError{Status: 400, Code: "invalid", Message: "A referenced item does not exist."}
	case errors.As(err, &pg) && pg.Code == "23505":
		e = &apiError{Status: 409, Code: "conflict", Message: "This already exists."}
	default:
		e = &apiError{Status: 500, Code: "internal", Message: "Internal error. See the server log."}
	}
	writeJSON(w, e.Status, map[string]any{"error": e})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// --- input ---

func readJSON(r *http.Request, limit int64, v any) error {
	var body io.Reader = http.MaxBytesReader(nil, r.Body, limit)
	if r.Header.Get("Content-Encoding") == "gzip" {
		z, err := gzip.NewReader(body)
		if err != nil {
			return badRequest("The body is not valid gzip.")
		}
		body = io.LimitReader(z, limit+1)
	}
	b, err := io.ReadAll(body)
	if err != nil || int64(len(b)) > limit {
		return &apiError{Status: 413, Code: "too_large", Message: "The body is too large or incomplete."}
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	if err := dec.Decode(v); err != nil {
		return badRequest("The body is not valid JSON for this request: %s", err)
	}
	return nil
}

const smallBody = 1 << 20

func pathID(r *http.Request, name string) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue(name))
	if err != nil {
		return id, notFound("item")
	}
	return id, nil
}

func pageLimit(q url.Values, def int) (int, error) {
	v := q.Get("limit")
	if v == "" {
		return def, nil
	}
	var n int
	if _, err := fmt.Sscanf(v, "%d", &n); err != nil || n < 1 || n > 500 {
		return 0, invalidField("limit", "limit must be from 1 to 500")
	}
	return n, nil
}
