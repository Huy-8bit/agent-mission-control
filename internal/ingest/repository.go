package ingest

import (
	"net/url"
	"strings"

	"github.com/google/uuid"

	"missioncontrol/internal/event"
)

var repoNamespace = uuid.MustParse("5b1b8f5e-0d1c-5e0f-8f0a-2d9d3a5c7e21")

// RepositoryID is the same for every clone of one remote, on every machine. Without a
// remote, the main worktree on this machine is the identity.
func RepositoryID(machine uuid.UUID, r *event.Repository) uuid.UUID {
	key := "path\x1f" + machine.String() + "\x1f"
	if r.MainWorktree != "" {
		key += r.MainWorktree
	} else {
		key += r.Root
	}
	if n := normalizeRemote(r.Remote); n != "" {
		key = "remote\x1f" + n
	}
	return uuid.NewSHA1(repoNamespace, []byte("repository\x1f"+key))
}

// normalizeRemote maps the usual spellings of a remote to host/path. Local paths give "".
func normalizeRemote(remote string) string {
	remote = strings.TrimSpace(remote)
	if remote == "" {
		return ""
	}
	host, path := "", ""
	if strings.Contains(remote, "://") {
		u, err := url.Parse(remote)
		if err != nil || u.Host == "" {
			return ""
		}
		host, path = u.Hostname(), u.Path
	} else {
		h, p, ok := strings.Cut(remote, ":")
		if !ok || strings.ContainsAny(h, `/\`) || len(h) < 2 {
			return ""
		}
		host, path = h[strings.LastIndex(h, "@")+1:], p
	}
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	if host == "" || path == "" {
		return ""
	}
	return strings.ToLower(host) + "/" + path
}
