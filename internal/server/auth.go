package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"missioncontrol/internal/store"
)

const (
	cookieName  = "amc_session"
	sessionLife = 30 * 24 * time.Hour
	codeLife    = 5 * time.Minute
)

type principalKey struct{}

type Principal struct {
	Role      string
	Name      string
	TokenID   uuid.UUID
	Machine   *uuid.UUID
	Workspace *uuid.UUID
	Local     bool // nobody signed in; the server trusts this machine
}

func who(ctx context.Context) Principal {
	p, _ := ctx.Value(principalKey{}).(Principal)
	return p
}

func allowed(a access, role string) bool {
	switch a {
	case readers:
		return role == "admin" || role == "viewer"
	case admins:
		return role == "admin"
	case collectors:
		return role == "collector"
	case mcpClients:
		return role == "mcp"
	}
	return a == public
}

func NewSecret(prefix string) (string, []byte) {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	s := prefix + base64.RawURLEncoding.EncodeToString(b)
	return s, hash(s)
}

func hash(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:]
}

var errUnauthorized = &apiError{Status: 401, Code: "unauthorized", Message: "Sign in, or send a valid token."}

// local is the caller without a login, if the server allows that. A page of another
// site or another local port is refused: it must not read or change anything here.
func (s *Server) local(r *http.Request, a access) (Principal, error) {
	if site := r.Header.Get("Sec-Fetch-Site"); !s.cfg.NoLogin || site != "" && site != "same-origin" && site != "none" {
		return Principal{}, errUnauthorized
	}
	switch a {
	case readers, admins:
		return Principal{Role: "admin", Name: "Local user", Local: true}, nil
	case mcpClients:
		return Principal{Role: "mcp", Name: "Local MCP client", Workspace: &store.Inbox}, nil
	}
	return Principal{}, errUnauthorized // collectors identify their machine with a token
}

func (s *Server) authenticate(r *http.Request, a access) (Principal, error) {
	if h := r.Header.Get("Authorization"); h != "" {
		token, ok := strings.CutPrefix(h, "Bearer ")
		if !ok {
			return Principal{}, errUnauthorized
		}
		return s.tokenPrincipal(r.Context(), token)
	}
	if s.cfg.NoLogin {
		return s.local(r, a)
	}
	c, err := r.Cookie(cookieName)
	if err != nil {
		return Principal{}, errUnauthorized
	}
	var p Principal
	err = s.pool.QueryRow(r.Context(), `SELECT w.role, w.name FROM web_sessions w LEFT JOIN api_tokens t ON t.id = w.token_id
WHERE w.hash = $1 AND w.expires_at > now() AND t.revoked_at IS NULL`, hash(c.Value)).Scan(&p.Role, &p.Name)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, errUnauthorized
	}
	return p, err
}

func (s *Server) tokenPrincipal(ctx context.Context, token string) (Principal, error) {
	var p Principal
	err := s.pool.QueryRow(ctx, `SELECT id, role, name, machine_id, workspace_id FROM api_tokens WHERE hash = $1 AND revoked_at IS NULL`, hash(token)).
		Scan(&p.TokenID, &p.Role, &p.Name, &p.Machine, &p.Workspace)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, errUnauthorized
	}
	if err != nil {
		return p, err
	}
	_, err = s.pool.Exec(ctx, `UPDATE api_tokens SET last_used_at = now() WHERE id = $1 AND (last_used_at IS NULL OR last_used_at < now() - interval '1 minute')`, p.TokenID)
	return p, err
}

// sameOrigin protects cookie requests that change something. A request with a bearer
// token cannot be made by another site, because browsers do not add that header.
func (s *Server) sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		site := r.Header.Get("Sec-Fetch-Site")
		return site == "" && (s.cfg.NoLogin || r.Header.Get("Authorization") != "") || site == "same-origin" || site == "none"
	}
	u, err := url.Parse(origin)
	return err == nil && s.hosts[strings.ToLower(u.Host)]
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) error {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if !s.loginRate.allow(host) {
		return &apiError{Status: 429, Code: "rate_limited", Message: "Too many attempts. Wait a minute."}
	}
	var in struct {
		Secret string `json:"secret"`
	}
	if err := readJSON(r, 4096, &in); err != nil {
		return err
	}
	in.Secret = strings.TrimSpace(in.Secret)
	var p Principal
	var tokenID *uuid.UUID
	tag, err := s.pool.Exec(r.Context(), `DELETE FROM login_codes WHERE hash = $1 AND expires_at > now()`, hash(in.Secret))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 1 {
		p = Principal{Role: "admin", Name: "Local admin"}
	} else {
		if p, err = s.tokenPrincipal(r.Context(), in.Secret); err != nil {
			return err
		}
		if !allowed(readers, p.Role) {
			return &apiError{Status: 403, Code: "forbidden", Message: "This token is not for people. Use an admin or viewer token."}
		}
		tokenID = &p.TokenID
	}
	secret, h := NewSecret("")
	if _, err := s.pool.Exec(r.Context(), `INSERT INTO web_sessions (hash, role, name, token_id, expires_at) VALUES ($1, $2, $3, $4, $5)`,
		h, p.Role, p.Name, tokenID, time.Now().Add(sessionLife)); err != nil {
		return err
	}
	http.SetCookie(w, s.cookie(secret, int(sessionLife.Seconds())))
	s.audit(r.Context(), p.Name, "login", "session", "", nil)
	writeJSON(w, 200, map[string]any{"role": p.Role, "name": p.Name, "login_required": !s.cfg.NoLogin, "max_upload_bytes": s.cfg.MaxUploadSize})
	return nil
}

func (s *Server) cookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{Name: cookieName, Value: value, Path: "/", MaxAge: maxAge, HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: s.cfg.PublicURL.Scheme == "https"}
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) error {
	if c, err := r.Cookie(cookieName); err == nil {
		if _, err := s.pool.Exec(r.Context(), `DELETE FROM web_sessions WHERE hash = $1`, hash(c.Value)); err != nil {
			return err
		}
	}
	http.SetCookie(w, s.cookie("", -1))
	w.WriteHeader(204)
	return nil
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) error {
	p := who(r.Context())
	writeJSON(w, 200, map[string]any{"role": p.Role, "name": p.Name, "login_required": !s.cfg.NoLogin, "max_upload_bytes": s.cfg.MaxUploadSize})
	return nil
}

// CreateLoginCode is also used by the server command "login-link".
func CreateLoginCode(ctx context.Context, pool *pgxpool.Pool, publicURL string) (code, link string, expires time.Time, err error) {
	code, h := NewSecret("")
	code, h = code[:24], hash(code[:24]) // 144 bits; short-lived and single use
	expires = time.Now().UTC().Add(codeLife)
	_, err = pool.Exec(ctx, `INSERT INTO login_codes (hash, expires_at) VALUES ($1, $2)`, h, expires)
	return code, strings.TrimSuffix(publicURL, "/") + "/login#code=" + code, expires, err
}

func (s *Server) createLoginCode(w http.ResponseWriter, r *http.Request) error {
	if err := personGuard(r, "Only a person creates a login. Use the app or an admin token."); err != nil {
		return err
	}
	code, link, exp, err := CreateLoginCode(r.Context(), s.pool, s.cfg.PublicURL.String())
	if err != nil {
		return err
	}
	writeJSON(w, 201, map[string]any{"code": code, "url": link, "expires_at": exp})
	return nil
}

func (s *Server) audit(ctx context.Context, actor, action, targetType, targetID string, detail map[string]any) {
	var d any
	if detail != nil {
		d = detail
	}
	if _, err := s.pool.Exec(context.WithoutCancel(ctx), `INSERT INTO audit_log (id, actor, action, target_type, target_id, detail) VALUES ($1, $2, $3, $4, nullif($5, ''), $6)`,
		uuid.New(), actor, action, targetType, targetID, d); err != nil {
		s.log.Error("cannot write the audit log", "action", action, "error", err)
	}
}

func (s *Server) auditRequest(r *http.Request, action, targetType string, id uuid.UUID, detail map[string]any) {
	p := who(r.Context())
	s.audit(r.Context(), p.Name+" ("+p.Role+")", action, targetType, id.String(), detail)
}

type limiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	hits   map[string][]time.Time
}

func newLimiter(max int, window time.Duration) *limiter {
	return &limiter{max: max, window: window, hits: map[string][]time.Time{}}
}

func (l *limiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	kept := l.hits[key][:0]
	for _, t := range l.hits[key] {
		if now.Sub(t) < l.window {
			kept = append(kept, t)
		}
	}
	if len(kept) >= l.max {
		l.hits[key] = kept
		return false
	}
	if len(l.hits) > 10000 {
		l.hits = map[string][]time.Time{}
	}
	l.hits[key] = append(kept, now)
	return true
}
