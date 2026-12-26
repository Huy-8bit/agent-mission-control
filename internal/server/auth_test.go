package server

import (
	"net/http/httptest"
	"net/url"
	"testing"

	"missioncontrol/internal/config"
	"missioncontrol/internal/store"
)

// The functions are called directly; no request is sent.
func TestNoLogin(t *testing.T) {
	own, _ := url.Parse("http://localhost:7410")
	s := &Server{cfg: config.Server{PublicURL: own, NoLogin: true}}
	for _, c := range []struct {
		site string
		a    access
		role string
	}{
		{"", readers, "admin"}, {"none", readers, "admin"}, {"same-origin", admins, "admin"}, {"", mcpClients, "mcp"},
		{"cross-site", readers, ""},
		{"same-site", readers, ""}, // another port of this machine
		{"same-site", mcpClients, ""},
		{"", collectors, ""}, // they identify their machine with a token
	} {
		r := httptest.NewRequest("GET", "/x", nil)
		if c.site != "" {
			r.Header.Set("Sec-Fetch-Site", c.site)
		}
		p, err := s.authenticate(r, c.a)
		if p.Role != c.role || (err == nil) != (c.role != "") {
			t.Errorf("%q, access %v: role %q, %v", c.site, c.a, p.Role, err)
		}
		if p.Role == "mcp" && (p.Workspace == nil || *p.Workspace != store.Inbox) {
			t.Error("an MCP client without a token must stay in Inbox")
		}
		if s.cfg.NoLogin = false; c.role != "" {
			if _, err := s.authenticate(r, c.a); err == nil {
				t.Errorf("%q, access %v: accepted although a login is required", c.site, c.a)
			}
		}
		s.cfg.NoLogin = true
	}
}
