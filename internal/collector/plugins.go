package collector

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"missioncontrol/internal/collector/ipc"
	"missioncontrol/internal/event"
	"missioncontrol/internal/plugin"
	"missioncontrol/internal/redact"
	"missioncontrol/providers/contracts"
)

const (
	pluginTestTime = 30 * time.Second
	pluginLockTime = 15 * time.Second
	maxPlugins     = 200
	maxPluginNames = 200 // tools of a test
)

// pluginEntry is a plugin in installed.json. It never holds a secret.
type pluginEntry struct {
	ID       uuid.UUID        `json:"id"`
	Key      string           `json:"key"`
	Digest   string           `json:"digest"`
	Manifest *plugin.Manifest `json:"manifest"` // for display; a start reads the files again
	Config   map[string]any   `json:"config"`
	Allow    []string         `json:"allow"`
	Grant    *plugin.Grant    `json:"grant"`
	// What the person last agreed to, to tell what is new.
	ApprovedManifest *plugin.Manifest `json:"approved_manifest"`
	ApprovedConfig   map[string]any   `json:"approved_config"`
	ApprovedAt       *time.Time       `json:"approved_at"`
}

// pluginStore is the folder with the plugins of this machine:
//
//	installed.json          what is there and what the person agreed to
//	content/<id>/<digest>/  the files, read-only
//	data/<id>/              what the plugin writes
//	secrets/<id>.json       its secrets
//
// Writing installed.json is the moment in which a change happens. Everything else is
// written before it or cleaned up after it, so a crash leaves the old or the new state.
type pluginStore struct {
	dir string
	mu  sync.Mutex
}

func newPluginStore(state string) *pluginStore {
	return &pluginStore{dir: filepath.Join(state, "plugins")}
}

func (s *pluginStore) content(id uuid.UUID, digest string) string {
	return filepath.Join(s.dir, "content", id.String(), digest)
}
func (s *pluginStore) data(id uuid.UUID) string { return filepath.Join(s.dir, "data", id.String()) }
func (s *pluginStore) secretFile(id uuid.UUID) string {
	return filepath.Join(s.dir, "secrets", id.String()+".json")
}
func (s *pluginStore) index() string { return filepath.Join(s.dir, "installed.json") }

// locked runs f alone, also between this process and "amc-collector plugin". f gets the
// present list.
func (s *pluginStore) locked(f func(list []pluginEntry) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range []string{"", "content", "data", "secrets"} {
		p := filepath.Join(s.dir, d)
		if err := os.MkdirAll(p, 0o700); err != nil {
			return err
		}
		if err := os.Chmod(p, 0o700); err != nil {
			return err
		}
	}
	var lock *lockFile
	for end := time.Now().Add(pluginLockTime); ; time.Sleep(20 * time.Millisecond) {
		var err error
		if lock, err = acquireLock(filepath.Join(s.dir, "lock")); err == nil {
			break
		}
		if time.Now().After(end) {
			return errors.New("the plugins are in use by another command; try again")
		}
	}
	defer lock.release()
	var list []pluginEntry
	b, err := os.ReadFile(s.index())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err == nil {
		if err := json.Unmarshal(b, &list); err != nil {
			return errors.New("the list of the plugins (installed.json) is not readable")
		}
		for _, e := range list {
			if !validID(e.ID) || e.Manifest == nil || !isDigest(e.Digest) {
				return errors.New("the list of the plugins (installed.json) is damaged")
			}
		}
	}
	return f(list)
}

func isDigest(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == sha256.Size
}

func (s *pluginStore) save(list []pluginEntry) error {
	b, err := json.MarshalIndent(list, "", " ")
	if err != nil {
		return err
	}
	return ipc.WriteFileAtomic(s.index(), b, 0o600)
}

func findPlugin(list []pluginEntry, id uuid.UUID) *pluginEntry {
	for i := range list {
		if list[i].ID == id {
			return &list[i]
		}
	}
	return nil
}

func (s *pluginStore) secrets(id uuid.UUID) (map[string]string, error) {
	out := map[string]string{}
	b, err := os.ReadFile(s.secretFile(id))
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(b, &out) != nil { // that error could repeat a part of the file
		return nil, errors.New("the file with the secrets of the plugin is damaged; enter them again")
	}
	return out, nil
}

func (s *pluginStore) saveSecrets(id uuid.UUID, v map[string]string) error {
	if len(v) == 0 {
		if err := os.Remove(s.secretFile(id)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return errors.New("the secrets cannot be stored")
	}
	return ipc.WriteFileAtomic(s.secretFile(id), b, 0o600)
}

func secretNames(v map[string]string) []string {
	out := []string{}
	for k, x := range v {
		if x != "" {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

// look reads the files again and says what the plugin is now. The manifest is that of the
// files, and nil if they are not the installed ones.
func (s *pluginStore) look(e *pluginEntry) (plugin.Installed, *plugin.Manifest) {
	config, allow := e.Config, e.Allow
	if config == nil {
		config = map[string]any{}
	}
	if allow == nil {
		allow = []string{}
	}
	out := plugin.Installed{ID: e.ID, Key: e.Key, Name: e.Manifest.Name, Version: e.Manifest.Version, Digest: e.Digest, Status: plugin.Changed,
		Config: config, SecretsSet: []string{}, Allow: allow, Manifest: e.Manifest, ApprovedManifest: e.ApprovedManifest, ApprovedAt: e.ApprovedAt}
	secrets, serr := s.secrets(e.ID)
	out.SecretsSet = secretNames(secrets)
	m, err := plugin.Verify(s.content(e.ID, e.Digest), e.Digest)
	switch {
	case errors.Is(err, plugin.ErrChanged):
		out.Reason = "The files on the disk are not the installed ones. Look at the plugin folder again, or remove this connection."
		return out, nil
	case err != nil:
		out.Reason = "The files of the plugin cannot be read. Look at the plugin folder again, or remove this connection."
		return out, nil
	}
	missing := m.Missing(e.Config, out.SecretsSet)
	switch {
	case serr != nil:
		out.Status, out.Reason = plugin.NeedsConfig, serr.Error()
	case len(missing) > 0:
		out.Status, out.Reason = plugin.NeedsConfig, "These settings have no value: "+strings.Join(missing, ", ")
	case e.Grant.Covers(e.Digest, e.Config, e.Allow):
		out.Status = plugin.Approved
	default:
		out.Status = plugin.Pending
	}
	return out, m
}

func (s *pluginStore) list() (out []plugin.Installed, err error) {
	out = []plugin.Installed{}
	err = s.locked(func(list []pluginEntry) error {
		for i := range list {
			x, _ := s.look(&list[i])
			out = append(out, x)
		}
		return nil
	})
	return out, err
}

// allSecrets has every value, for the redactor.
func (s *pluginStore) allSecrets() (out []string, err error) {
	err = s.locked(func(list []pluginEntry) error {
		for _, e := range list {
			v, err := s.secrets(e.ID)
			if err != nil {
				continue // look tells the person
			}
			for _, x := range v {
				out = append(out, x)
			}
		}
		return nil
	})
	return out, err
}

func checkKey(list []pluginEntry, id uuid.UUID, key string, m *plugin.Manifest) (code string, issue *plugin.Issue) {
	if err := plugin.CheckKey(key); err != nil {
		return "", &plugin.Issue{Code: plugin.FieldInvalid, Path: "key", Message: err.Error()}
	}
	if issue := m.CheckNames(key); issue != nil {
		return "", issue
	}
	if slices.ContainsFunc(list, func(e pluginEntry) bool { return e.Key == key && e.ID != id }) {
		return plugin.CodeKeyTaken, nil
	}
	return "", nil
}

// install stores a checked plugin. It is never approved afterwards, also not when the files
// are the same. inUse says whether something still works with the files of a plugin.
func (s *pluginStore) install(id uuid.UUID, replace bool, key string, b *plugin.Bundle, inUse func(uuid.UUID) bool) (code string, issues []plugin.Issue, err error) {
	if !b.OK() {
		return "", b.Issues, nil
	}
	if !validID(id) {
		return "", nil, errors.New("the plugin has no ID")
	}
	err = s.locked(func(list []pluginEntry) error {
		e := findPlugin(list, id)
		switch {
		case replace && e == nil:
			code = plugin.CodeNotFound
			return nil
		case replace && e.Manifest.Name != b.Manifest.Name:
			code = plugin.CodeNameDiffers
			return nil
		case replace && b.Manifest.CheckNames(e.Key) != nil:
			issues = []plugin.Issue{*b.Manifest.CheckNames(e.Key)}
			return nil
		case !replace && e != nil:
			return errors.New("there is already a plugin with this ID")
		case !replace && len(list) >= maxPlugins:
			return fmt.Errorf("this machine has already %d plugins", len(list))
		case !replace:
			if key == "" {
				key = b.Manifest.Name
			}
			var issue *plugin.Issue
			if code, issue = checkKey(list, id, key, b.Manifest); code != "" {
				return nil
			} else if issue != nil {
				issues = []plugin.Issue{*issue}
				return nil
			}
			list = append(list, pluginEntry{ID: id, Key: key, Config: map[string]any{}, Allow: []string{}})
			e = &list[len(list)-1]
		}
		// The old version stays beside the new one until the list names the new one.
		dir := s.content(id, b.Digest)
		if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
			return err
		}
		if _, err := plugin.Verify(dir, b.Digest); err != nil {
			if err := b.Unpack(dir); err != nil {
				return fmt.Errorf("cannot store the files of the plugin: %w", err)
			}
		}
		e.Digest, e.Manifest, e.Grant = b.Digest, b.Manifest, nil
		// Values that the new version does not take are dropped.
		for name, v := range e.Config {
			if _, bad := b.Manifest.CheckConfig(map[string]any{name: v}); len(bad) > 0 {
				delete(e.Config, name)
			}
		}
		e.Allow = slices.DeleteFunc(e.Allow, func(t string) bool { return len(b.Manifest.CheckAllow([]string{t})) > 0 })
		if err := s.save(list); err != nil {
			return err
		}
		if old, err := s.secrets(id); err == nil {
			n := len(old)
			for name := range old {
				if f := b.Manifest.Field(name); f == nil || !f.Sensitive {
					delete(old, name)
				}
			}
			if len(old) != n {
				if err := s.saveSecrets(id, old); err != nil {
					return err
				}
			}
		}
		s.sweep(list, inUse)
		return nil
	})
	return code, issues, err
}

// copy installs the files of a plugin a second time under another key, for another set of
// settings. The new one starts with the settings of the first, which are no secrets, and has
// no secrets, no approval and no tool without a question.
func (s *pluginStore) copy(from, id uuid.UUID, key string, inUse func(uuid.UUID) bool) (code string, issues []plugin.Issue, err error) {
	var b *plugin.Bundle
	var config map[string]any
	err = s.locked(func(list []pluginEntry) error {
		e := findPlugin(list, from)
		if e == nil {
			code = plugin.CodeNotFound
			return nil
		}
		dir := s.content(e.ID, e.Digest)
		_, err := plugin.Verify(dir, e.Digest)
		if err == nil {
			b, err = plugin.ReadFolder(dir)
		}
		if errors.Is(err, plugin.ErrChanged) || err == nil && b.Digest != e.Digest {
			code = plugin.CodeDigestChanged
			return nil
		}
		config = e.Config
		return err
	})
	if code != "" || err != nil {
		return code, nil, err
	}
	if key == "" { // the name of the plugin is not a choice here
		return "", nil, errors.New("the copy has no tool server name")
	}
	if code, issues, err = s.install(id, false, key, b, inUse); code != "" || err != nil || len(issues) > 0 {
		return code, issues, err
	}
	return s.configure(&plugin.Command{ID: id, Config: maps.Clone(config)})
}

// configure changes the key, the configuration or the secrets.
func (s *pluginStore) configure(c *plugin.Command) (code string, issues []plugin.Issue, err error) {
	err = s.locked(func(list []pluginEntry) error {
		e := findPlugin(list, c.ID)
		if e == nil {
			code = plugin.CodeNotFound
			return nil
		}
		if c.Key != "" && c.Key != e.Key {
			var issue *plugin.Issue
			if code, issue = checkKey(list, e.ID, c.Key, e.Manifest); code != "" {
				return nil
			} else if issue != nil {
				issues = append(issues, *issue)
			}
		}
		config := e.Config
		if c.Config != nil {
			clean, bad := e.Manifest.CheckConfig(c.Config)
			config, issues = clean, append(issues, bad...)
		}
		if issues = append(issues, e.Manifest.CheckSecrets(c.Secrets)...); len(issues) > 0 {
			return nil
		}
		was, err := plugin.ConfigHash(e.Config)
		if err != nil {
			return err
		}
		now, err := plugin.ConfigHash(config)
		if err != nil {
			return err
		}
		if was != now {
			e.Config, e.Grant = config, nil
		}
		if c.Key != "" {
			e.Key = c.Key
		}
		// First the list: after a crash here a new secret is missing, but it can never go to
		// the place of an old configuration.
		if err := s.save(list); err != nil {
			return err
		}
		if len(c.Secrets) == 0 {
			return nil
		}
		v, err := s.secrets(e.ID)
		if err != nil {
			v = map[string]string{} // damaged; look asks for what is missing
		}
		for name, x := range c.Secrets {
			if x == nil {
				delete(v, name)
			} else {
				v[name] = *x
			}
		}
		return s.saveSecrets(e.ID, v)
	})
	return code, issues, err
}

// approval is what a person is asked about.
type approval struct {
	entry    pluginEntry // a copy
	manifest *plugin.Manifest
	allow    []string
	secrets  []string // names
	done     bool     // the person agreed to exactly this before
}

// ask prepares the question. It changes nothing.
func (s *pluginStore) ask(id uuid.UUID, digest string, allow []string) (a *approval, code string, issues []plugin.Issue, err error) {
	err = s.locked(func(list []pluginEntry) error {
		e := findPlugin(list, id)
		if e == nil {
			code = plugin.CodeNotFound
			return nil
		}
		now, m := s.look(e)
		switch {
		case m == nil || digest != e.Digest:
			code = plugin.CodeDigestChanged
			return nil
		case now.Status == plugin.NeedsConfig:
			code = plugin.CodeNeedsConfig
			return nil
		}
		if issues = m.CheckAllow(allow); len(issues) > 0 {
			return nil
		}
		allow = slices.Compact(slices.Sorted(slices.Values(allow)))
		a = &approval{entry: *e, manifest: m, allow: allow, secrets: now.SecretsSet, done: e.Grant.Covers(e.Digest, e.Config, allow) && now.Status == plugin.Approved}
		return nil
	})
	return a, code, issues, err
}

// agree stores the yes, but only if the plugin is still what the person was asked about.
func (s *pluginStore) agree(a *approval) (code string, err error) {
	err = s.locked(func(list []pluginEntry) error {
		e := findPlugin(list, a.entry.ID)
		if e == nil {
			code = plugin.CodeNotFound
			return nil
		}
		was, err := plugin.ConfigHash(a.entry.Config)
		if err != nil {
			return err
		}
		now, err := plugin.ConfigHash(e.Config)
		if err != nil {
			return err
		}
		x, m := s.look(e)
		switch {
		case m == nil || e.Digest != a.entry.Digest || was != now || e.Key != a.entry.Key:
			code = plugin.CodeDigestChanged
			return nil
		case x.Status == plugin.NeedsConfig:
			code = plugin.CodeNeedsConfig
			return nil
		}
		g, err := plugin.NewGrant(e.Digest, e.Config, a.allow, time.Now())
		if err != nil {
			return err
		}
		e.Allow, e.Grant, e.ApprovedManifest, e.ApprovedConfig, e.ApprovedAt = g.Allow, g, m, e.Config, &g.At
		return s.save(list)
	})
	return code, err
}

func (s *pluginStore) remove(id uuid.UUID, inUse func(uuid.UUID) bool) (code string, err error) {
	err = s.locked(func(list []pluginEntry) error {
		if findPlugin(list, id) == nil {
			code = plugin.CodeNotFound
			return nil
		}
		if inUse(id) {
			code = plugin.CodeInUse
			return nil
		}
		// The secret goes first: a crash must not leave one that nobody can see.
		if err := s.saveSecrets(id, nil); err != nil {
			return err
		}
		list = slices.DeleteFunc(list, func(e pluginEntry) bool { return e.ID == id })
		if err := s.save(list); err != nil {
			return err
		}
		s.sweep(list, inUse)
		return nil
	})
	return code, err
}

// sweep deletes what no plugin of the list needs: old versions, and what a crash left. What
// cannot be deleted does no harm and is tried again.
func (s *pluginStore) sweep(list []pluginEntry, inUse func(uuid.UUID) bool) {
	if !fileExists(s.index()) { // without a list nothing can be judged
		return
	}
	names := func(dir string) (out []string) {
		entries, _ := os.ReadDir(filepath.Join(s.dir, dir))
		for _, e := range entries {
			out = append(out, e.Name())
		}
		return out
	}
	entry := func(name string) *pluginEntry {
		id, err := uuid.Parse(name)
		if err != nil {
			return nil
		}
		return findPlugin(list, id)
	}
	for _, n := range names("content") {
		e := entry(n)
		if e == nil {
			_ = plugin.Remove(filepath.Join(s.dir, "content", n))
			continue
		}
		if inUse(e.ID) {
			continue
		}
		for _, v := range names(filepath.Join("content", n)) {
			if v != e.Digest {
				_ = plugin.Remove(filepath.Join(s.dir, "content", n, v))
			}
		}
	}
	for _, n := range names("data") {
		if entry(n) == nil {
			_ = os.RemoveAll(filepath.Join(s.dir, "data", n))
		}
	}
	for _, n := range names("secrets") {
		if entry(strings.TrimSuffix(n, ".json")) == nil {
			_ = os.Remove(filepath.Join(s.dir, "secrets", n))
		}
	}
}

func (s *pluginStore) clean(inUse func(uuid.UUID) bool) error {
	return s.locked(func(list []pluginEntry) error { s.sweep(list, inUse); return nil })
}

// refusedPlugin is why a plugin does not start. The text is for the person.
type refusedPlugin struct{ code, why string }

func (e *refusedPlugin) Error() string { return e.why }

// usable checks a plugin before each use. digest is the version that the run was given;
// empty takes the installed one.
func (s *pluginStore) usable(id uuid.UUID, digest string, f func(e *pluginEntry, m *plugin.Manifest) error) error {
	return s.locked(func(list []pluginEntry) error {
		e := findPlugin(list, id)
		if e == nil {
			return &refusedPlugin{plugin.CodeNotFound, "it is not installed on this machine"}
		}
		now, m := s.look(e)
		switch {
		case m == nil:
			return &refusedPlugin{plugin.CodeDigestChanged, "its files on the disk were changed"}
		case digest != "" && digest != e.Digest:
			return &refusedPlugin{plugin.CodeDigestChanged, "another version was installed since this run was given out"}
		case now.Status == plugin.NeedsConfig:
			return &refusedPlugin{plugin.CodeNeedsConfig, "a setting has no value"}
		case now.Status != plugin.Approved:
			return &refusedPlugin{plugin.CodeNeedsApproval, "it waits for your approval"}
		}
		return f(e, m)
	})
}

// launch says how to start the server of an approved plugin. The result holds secrets.
func (s *pluginStore) launch(id uuid.UUID, digest string) (l *plugin.Launch, m *plugin.Manifest, err error) {
	err = s.usable(id, digest, func(e *pluginEntry, got *plugin.Manifest) error {
		secrets, err := s.secrets(id)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(s.data(id), 0o700); err != nil {
			return err
		}
		m = got
		if l, err = got.Resolve(s.content(id, e.Digest), s.data(id), e.Config, secrets); err != nil {
			return err
		}
		base := pluginEnv()
		if l.Command, err = findProgram(l.Command, base["PATH"]); err != nil {
			return err
		}
		for k, v := range base {
			if _, ok := l.Env[k]; !ok {
				l.Env[k] = v
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return l, m, nil
}

// morePath is where interpreters are when the collector was started without a shell.
var morePath = []string{"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin"}

// pluginEnv is all that a plugin gets of the environment of the collector.
func pluginEnv() plugin.Env {
	out := plugin.Env{}
	for _, kv := range os.Environ() {
		name, v, _ := strings.Cut(kv, "=")
		switch name {
		case "HOME", "USER", "LANG", "TMPDIR":
			out[name] = v
		default:
			if strings.HasPrefix(name, "LC_") {
				out[name] = v
			}
		}
	}
	var path []string
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		if filepath.IsAbs(d) && !slices.Contains(path, d) {
			path = append(path, d)
		}
	}
	if runtime.GOOS != "windows" {
		for _, d := range morePath {
			if !slices.Contains(path, d) {
				path = append(path, d)
			}
		}
	}
	out["PATH"] = strings.Join(path, string(os.PathListSeparator))
	return out
}

func findProgram(name, path string) (string, error) {
	program := func(p string) bool {
		st, err := os.Stat(p)
		return err == nil && st.Mode().IsRegular() && (runtime.GOOS == "windows" || st.Mode().Perm()&0o111 != 0)
	}
	if filepath.IsAbs(name) {
		if !program(name) {
			return "", errors.New("the program that runs the plugin is not there or cannot be run")
		}
		return name, nil
	}
	for _, d := range filepath.SplitList(path) {
		if p := filepath.Join(d, name); program(p) {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s was not found on this machine; install it", name)
}

// plugins is the part of the daemon that answers commands about plugins.
type plugins struct {
	store *pluginStore
	work  sync.WaitGroup

	mu    sync.Mutex
	asked map[uuid.UUID]*pluginAnswer // by command; nil while it works
	order []uuid.UUID
	tests map[uuid.UUID]int // by plugin

	// answers go out one by one, so that an old list never overtakes a new one.
	answers sync.Mutex
	scan    sync.Mutex // one look at the folder at a time
}

type pluginAnswer struct {
	ack plugin.Ack
	err error
}

func newPlugins(state string) *plugins {
	return &plugins{store: newPluginStore(state), asked: map[uuid.UUID]*pluginAnswer{}, tests: map[uuid.UUID]int{}}
}

func (d *Daemon) pluginInUse(id uuid.UUID) bool {
	p := d.plugins
	p.mu.Lock()
	n := p.tests[id]
	p.mu.Unlock()
	return n > 0 || d.runner.usesPlugin(id)
}

// preparePlugins cleans up after a crash and hides the known secrets.
func (d *Daemon) preparePlugins() {
	if _, err := os.Stat(d.plugins.store.dir); errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err := d.plugins.store.clean(d.pluginInUse); err != nil {
		d.log.Error("cannot look after the plugins", "error", err)
	}
	d.hidePluginSecrets()
}

func (d *Daemon) hidePluginSecrets() {
	v, err := d.plugins.store.allSecrets()
	if err != nil {
		d.log.Error("cannot read the secrets of the plugins to hide them", "error", err)
		return
	}
	d.runner.red.Hide(v...)
}

// startPlugin carries a command about plugins out. A command that comes again gets the same
// answer, so that no window opens twice.
func (d *Daemon) startPlugin(ctx context.Context, c command) {
	p := d.plugins
	if c.Plugin == nil {
		d.ack(ctx, c, errors.New("the command has no question"))
		return
	}
	p.mu.Lock()
	old, known := p.asked[c.ID]
	if known && old == nil {
		p.mu.Unlock()
		return
	}
	if !known {
		p.asked[c.ID] = nil
		p.order = append(p.order, c.ID)
		if len(p.order) > 500 && p.asked[p.order[0]] != nil {
			delete(p.asked, p.order[0])
			p.order = p.order[1:]
		}
	}
	p.mu.Unlock()
	p.work.Go(func() {
		a := old
		if a == nil {
			a = &pluginAnswer{}
			a.ack, a.err = d.askPlugin(ctx, c.ID, c.Plugin)
			p.mu.Lock()
			p.asked[c.ID] = a
			p.mu.Unlock()
			if a.err != nil {
				d.log.Warn("a command about plugins failed", "op", c.Plugin.Op, "plugin", c.Plugin.ID, "reason", a.err)
			} else if c.Plugin.Op != plugin.OpList {
				d.log.Info("a command about plugins", "op", c.Plugin.Op, "plugin", c.Plugin.ID, "code", a.ack.Code, "issues", len(a.ack.Issues))
			}
		}
		p.answers.Lock()
		defer p.answers.Unlock()
		out, err := a.ack, a.err
		installed, lerr := p.store.list()
		if err == nil {
			err = lerr
		}
		in := map[string]any{"accepted": err == nil}
		if err != nil {
			in["reason"] = err.Error()
		}
		if lerr == nil { // an unknown list must not look like an empty one
			out.Installed = installed
			in["plugin"] = out
		}
		d.answer(ctx, c, in)
	})
}

func (d *Daemon) askPlugin(ctx context.Context, command uuid.UUID, c *plugin.Command) (out plugin.Ack, err error) {
	s := d.plugins.store
	install := func(b *plugin.Bundle) error {
		out.Ignored = b.Ignored
		out.Code, out.Issues, err = s.install(c.ID, c.Replace, c.Key, b, d.pluginInUse)
		return err
	}
	switch c.Op {
	case plugin.OpList:
		return out, nil
	case plugin.OpScan:
		d.scanPlugins()
		d.heartbeat(ctx) // it carries what was found in the folder
		return out, nil
	case plugin.OpDocs:
		out.Docs, out.Code, err = s.docs(c.ID)
		return out, err
	case plugin.OpImport:
		b, err := d.api.pluginBundle(ctx, command)
		if err != nil {
			return out, fmt.Errorf("cannot get the plugin from the server: %w", err)
		}
		if sum := sha256.Sum256(b); c.Digest != hex.EncodeToString(sum[:]) {
			return out, errors.New("the plugin did not arrive whole; import it again")
		}
		return out, install(plugin.ReadZip(b))
	case plugin.OpChoose:
		dir, err := d.choosePluginFolder(ctx, c.Language)
		switch {
		case errors.Is(err, errNotChosen):
			out.Cancelled = true
			return out, nil
		case errors.Is(err, errWindowOpen):
			return out, err
		case err != nil:
			d.log.Warn("the folder window did not open", "error", err)
			out.Code = plugin.CodeNoWindow
			return out, nil
		}
		b, err := plugin.ReadFolder(dir)
		if err != nil {
			return out, fmt.Errorf("cannot read the folder: %w", err)
		}
		return out, install(b)
	case plugin.OpCopy:
		out.Code, out.Issues, err = s.copy(c.From, c.ID, c.Key, d.pluginInUse)
		return out, err
	case plugin.OpConfigure:
		// Hidden before they are stored, so that no moment is left.
		for _, v := range c.Secrets {
			if v != nil {
				d.runner.red.Hide(*v)
			}
		}
		out.Code, out.Issues, err = s.configure(c)
		return out, err
	case plugin.OpApprove:
		out.Code, out.Issues, err = d.approvePlugin(ctx, c)
		return out, err
	case plugin.OpTest:
		return d.testPlugin(ctx, c.ID)
	case plugin.OpRemove:
		if out.Code, err = s.remove(c.ID, d.pluginInUse); err == nil && out.Code == "" {
			d.scanPlugins() // the last connection of a plugin in the folder leaves an empty one
		}
		return out, err
	}
	return out, fmt.Errorf("unknown command about plugins %q", c.Op)
}

func (d *Daemon) approvePlugin(ctx context.Context, c *plugin.Command) (code string, issues []plugin.Issue, err error) {
	s := d.plugins.store
	a, code, issues, err := s.ask(c.ID, c.Digest, c.Allow)
	if a == nil || a.done || err != nil {
		return code, issues, err
	}
	windows, err := approvalWindows(a, c.Language)
	if err != nil {
		return "", nil, err
	}
	yes, err := d.confirmPlugin(ctx, windows, c.Language)
	switch {
	case errors.Is(err, errWindowOpen):
		return "", nil, err
	case err != nil:
		d.log.Warn("the window for the approval did not open", "error", err)
		return plugin.CodeNoWindow, nil, nil
	case !yes:
		return plugin.CodeDeclined, nil, nil
	}
	code, err = s.agree(a)
	return code, nil, err
}

// testPlugin starts the server once and asks for its tools. It calls none.
func (d *Daemon) testPlugin(ctx context.Context, id uuid.UUID) (out plugin.Ack, err error) {
	p := d.plugins
	p.mu.Lock()
	if p.tests[id] > 0 {
		p.mu.Unlock()
		return out, errors.New("this plugin is being tested already")
	}
	p.tests[id]++
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.tests, id)
		p.mu.Unlock()
	}()
	l, m, err := p.store.launch(id, "")
	var no *refusedPlugin
	if errors.As(err, &no) {
		out.Code = no.code
		if no.code == plugin.CodeNeedsConfig || no.code == plugin.CodeDigestChanged {
			out.Code = plugin.CodeNeedsApproval
		}
		return out, nil
	}
	if err != nil {
		out.TestError = err.Error()
		return out, nil
	}
	tools, err := pluginTools(ctx, l)
	if err != nil {
		out.TestError = redact.Cut(d.runner.red.Text(plain(err.Error(), 2000)), 2000)
		return out, nil
	}
	out.Tools = tools
	for _, t := range tools {
		if !slices.ContainsFunc(m.Tools, func(x plugin.Tool) bool { return x.Name == t }) {
			out.Undeclared = append(out.Undeclared, t)
		}
	}
	for _, x := range m.Tools {
		if !slices.Contains(tools, x.Name) {
			out.Missing = append(out.Missing, x.Name)
		}
	}
	return out, nil
}

// pluginCommand is the process of a tool server. It gets nothing but the given environment.
func pluginCommand(l *plugin.Launch) *exec.Cmd {
	cmd := exec.Command(l.Command, l.Args...)
	cmd.Dir, cmd.Env = l.Dir, l.Env.List()
	ownGroup(cmd)
	return cmd
}

func pluginTools(ctx context.Context, l *plugin.Launch) (names []string, err error) {
	ctx, cancel := context.WithTimeout(ctx, pluginTestTime)
	defer cancel()
	cmd, tail := pluginCommand(l), &tailWriter{max: stderrTail}
	cmd.Stderr, cmd.WaitDelay = tail, time.Second
	defer func() {
		if cmd.Process != nil {
			_ = killGroup(cmd.Process.Pid) // also what the server started
		}
		if err != nil {
			if ctx.Err() == context.DeadlineExceeded {
				err = fmt.Errorf("the server did not answer within %d seconds", int(pluginTestTime.Seconds()))
			}
			if t := tail.String(); t != "" {
				err = fmt.Errorf("%w\n%s", err, t)
			}
		}
	}()
	client := sdk.NewClient(&sdk.Implementation{Name: "agent-mission-control", Version: Version}, nil)
	session, err := client.Connect(ctx, &sdk.CommandTransport{Command: cmd, TerminateDuration: time.Second, MaxLineLength: 8 << 20}, nil)
	if err != nil {
		return nil, fmt.Errorf("the server did not start: %w", err)
	}
	defer func() {
		_ = killGroup(cmd.Process.Pid)
		_ = session.Close()
	}()
	for t, err := range session.Tools(ctx, nil) {
		if err != nil {
			return nil, fmt.Errorf("the server did not list its tools: %w", err)
		}
		if len(names) >= maxPluginNames {
			return nil, fmt.Errorf("the server has more than %d tools", maxPluginNames)
		}
		names = append(names, plain(t.Name, 100))
	}
	return names, nil
}

// pluginServers are the tool servers of the plugins of a run. One that may not start is
// left out, and the person is told.
func (r *runner) pluginServers(x *run, amc string) (out []contracts.ToolServer) {
	level := x.name.Capabilities[contracts.RunTools].Level
	seen := map[uuid.UUID]bool{}
	for _, ref := range x.spec.Plugins {
		if seen[ref.ID] {
			continue
		}
		seen[ref.ID] = true
		var err error
		switch {
		case level == "" || level == contracts.Unsupported:
			err = fmt.Errorf("%s takes no plugins", x.name.Name)
		case r.plugins == nil || len(out) >= maxPlugins || !isDigest(ref.Digest):
			err = errors.New("the server asked for it in a wrong way")
		default:
			err = r.plugins.usable(ref.ID, ref.Digest, func(e *pluginEntry, m *plugin.Manifest) error {
				if m.IsSkill() { // only text, see writeGuides
					return nil
				}
				if issue := m.CheckNames(e.Key); issue != nil { // installed before this was checked
					return issue
				}
				out = append(out, contracts.ToolServer{Name: plugin.ServerName(e.Key), Command: []string{amc}, AllowTools: slices.Clone(e.Allow),
					Reads: m.Reads(), Args: []string{"plugin-run", "--state", r.state, "--execution", x.spec.ExecutionID.String(), e.ID.String()}})
				return nil
			})
		}
		if err == nil {
			continue
		}
		r.log.Warn("a plugin was left out of a run", "execution", x.spec.ExecutionID, "plugin", ref.ID, "reason", err)
		text := fmt.Sprintf("The plugin %s is not in this run: %s.", plain(ref.Key, 40), plain(err.Error(), 300))
		e := r.newEvent(x, event.NotificationRaised, "plugin:"+x.spec.ExecutionID.String()+":"+ref.ID.String())
		e.Severity, e.Summary = event.Warn, text
		e.SetPayload(event.Notification{Title: "Plugin", Body: text, Kind: "warning"})
		if err := r.emit(x.ctx, e); err != nil {
			r.log.Error("cannot store an event", "error", err)
		}
	}
	return out
}

func (r *runner) usesPlugin(id uuid.UUID) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, x := range r.active {
		if slices.ContainsFunc(x.spec.Plugins, func(p contracts.PluginRef) bool { return p.ID == id }) {
			return true
		}
	}
	return false
}

// pluginProcs are the tool servers of one run, by process ID with the start time.
type pluginProcs struct {
	mu      sync.Mutex
	over    bool
	started map[int]string
}

// launchPlugin answers "amc plugin-run". Everything is checked again, because time has
// passed since the run began.
func (d *Daemon) launchPlugin(in ipc.PluginRun) (*plugin.Launch, error) {
	x := d.runner.get(in.ExecutionID)
	if x == nil {
		return nil, errors.New("this run is not active on this machine")
	}
	i := slices.IndexFunc(x.spec.Plugins, func(p contracts.PluginRef) bool { return p.ID == in.PluginID })
	if i < 0 || x.spec.Assistant || x.spec.Isolated {
		return nil, errors.New("this run has no such plugin")
	}
	d.hidePluginSecrets() // one can come from amc-collector plugin secret, which this process did not see
	l, _, err := d.plugins.store.launch(in.PluginID, x.spec.Plugins[i].Digest)
	if err != nil {
		return nil, fmt.Errorf("the plugin does not start: %w", err)
	}
	start := ""
	if in.PID > 1 {
		start = startOf(in.PID)
	}
	x.procs.mu.Lock()
	defer x.procs.mu.Unlock()
	if x.procs.over {
		return nil, errors.New("this run has ended")
	}
	if start != "" {
		if x.procs.started == nil {
			x.procs.started = map[int]string{}
		}
		x.procs.started[in.PID] = start
	}
	return l, nil
}

// startOf is processStart that tries again on a busy machine. Empty: the process is gone, or
// nothing can be known about it.
func startOf(pid int) string {
	for range 3 {
		if s := processStart(pid); s != "" {
			return s
		}
		if p, err := os.FindProcess(pid); err != nil || p.Signal(syscall.Signal(0)) != nil {
			return ""
		}
	}
	return ""
}

// endPlugins stops tool servers that outlived the provider.
func (x *run) endPlugins() {
	x.procs.mu.Lock()
	x.procs.over = true
	left := x.procs.started
	x.procs.started = nil
	x.procs.mu.Unlock()
	for _, kill := range []bool{false, true} {
		for pid, start := range left {
			if startOf(pid) != start {
				delete(left, pid)
				continue
			}
			if p, err := os.FindProcess(pid); err == nil && kill {
				_ = p.Kill()
			} else if err == nil {
				_ = p.Signal(syscall.SIGTERM)
			}
		}
		if len(left) == 0 {
			return
		}
		if !kill {
			time.Sleep(500 * time.Millisecond)
		}
	}
}
