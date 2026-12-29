package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"missioncontrol/internal/plugin"
)

// Plugins live on the machines and their collectors decide about them. The server asks with
// one command at a time and copies the full list that comes with each answer. A command can
// hold secrets: it stays in memory, and nothing of it is logged.

type pluginJobs struct {
	mu       sync.Mutex
	m        map[uuid.UUID]*pluginJob
	answered map[uuid.UUID]int // answers by machine
	copying  sync.Mutex        // one answer at a time reaches the database
}

type pluginJob struct {
	machine uuid.UUID
	cmd     plugin.Command
	bundle  string // the zip that the machine may fetch
	source  string // where an import comes from, for plugins.source
	by      string // the name of who asked; empty: nobody, the server itself
	actor   string // the same for the audit log
	detail  map[string]any
	sent    bool
	mark    int // answers of the machine when it got the command
	done    chan pluginResult
}

type pluginResult struct {
	ack *plugin.Ack
	err error
}

const codeUpdateCollector = "update_collector"

// pluginTime is how long somebody waits. A window on the machine is open for three minutes.
var pluginTime = map[string]time.Duration{plugin.OpList: 20 * time.Second, plugin.OpScan: time.Minute, plugin.OpDocs: 20 * time.Second, plugin.OpImport: 2 * time.Minute, plugin.OpChoose: chooseWait, plugin.OpCopy: time.Minute, plugin.OpConfigure: 30 * time.Second,
	plugin.OpApprove: chooseWait, plugin.OpTest: time.Minute, plugin.OpRemove: time.Minute}

// pluginLate is how long an answer still counts after nobody waits for it any more.
const pluginLate = 15 * time.Minute

func (p *pluginJobs) open(x *pluginJob) uuid.UUID {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.add(x)
}

func (p *pluginJobs) add(x *pluginJob) uuid.UUID {
	if p.m == nil {
		p.m, p.answered = map[uuid.UUID]*pluginJob{}, map[uuid.UUID]int{}
	}
	id := uuid.New()
	x.done = make(chan pluginResult, 1)
	p.m[id] = x
	return id
}

// refresh asks for the list without waiting for it.
func (p *pluginJobs) refresh(machine uuid.UUID) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, x := range p.m {
		if x.machine == machine && !x.sent && x.by == "" {
			return
		}
	}
	p.add(&pluginJob{machine: machine, cmd: plugin.Command{Op: plugin.OpList}})
}

// leave ends the waiting and says whether the machine got the command. If it did, its
// answer still updates the copy.
func (p *pluginJobs) leave(id uuid.UUID) (sent bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	x := p.m[id]
	if x == nil {
		return true
	}
	if !x.sent {
		delete(p.m, id)
		return false
	}
	x.bundle = ""
	p.forgetLater(id)
	return true
}

func (p *pluginJobs) forgetLater(id uuid.UUID) {
	time.AfterFunc(pluginLate, func() { p.forget(id) })
}

func (p *pluginJobs) forget(id uuid.UUID) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.m, id)
}

func (p *pluginJobs) take(machine uuid.UUID) (out []map[string]any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for id, x := range p.m {
		if x.machine == machine && !x.sent {
			x.sent, x.mark = true, p.answered[machine]
			if x.by == "" {
				p.forgetLater(id)
			}
			out = append(out, map[string]any{"id": id, "type": "plugin", "plugin": x.cmd})
		}
	}
	return out
}

func (p *pluginJobs) of(machine, id uuid.UUID) *pluginJob {
	p.mu.Lock()
	defer p.mu.Unlock()
	if x := p.m[id]; x != nil && x.machine == machine && x.sent {
		return x
	}
	return nil
}

func (p *pluginJobs) bundleOf(machine, id uuid.UUID) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if x := p.m[id]; x != nil && x.machine == machine && x.sent {
		return x.bundle
	}
	return ""
}

// settle ends a command. If the machine answered another one in the meantime, nobody knows
// which of the two lists is the newer one, so stale is true.
func (p *pluginJobs) settle(id uuid.UUID, x *pluginJob, res pluginResult) (stale bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.m, id)
	stale = p.answered[x.machine] != x.mark
	p.answered[x.machine]++
	x.done <- res // the only one, and there is room for it
	return stale
}

// askPlugin sends a command to a machine and waits for the answer. The copy is up to date
// when it returns. The caller removes the bundle.
func (s *Server) askPlugin(ctx context.Context, x *pluginJob) (*plugin.Ack, error) {
	if err := s.online(ctx, x.machine); err != nil {
		if codeOf(err) == "invalid" {
			return nil, notFound("machine")
		}
		return nil, err
	}
	id := s.plugins.open(x)
	defer s.plugins.leave(id)
	s.hub.Wake("commands")
	deadline := time.NewTimer(pluginTime[x.cmd.Op])
	defer deadline.Stop()
	silent := func(why string) error {
		if s.plugins.leave(id) {
			return askFailed(codeSilent, why)
		}
		return askFailed(codeOffline, "The machine did not take the request. Is its collector running?")
	}
	select {
	case a := <-x.done:
		return a.ack, a.err
	case <-deadline.C:
		return nil, silent("The machine did not answer. The change may still happen.")
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.closing.Done():
		return nil, silent("The server is stopping.")
	}
}

// pluginAck takes the answer of a machine. ok is false if it is not for a plugin command.
// After an error the machine can send the same answer again.
func (s *Server) pluginAck(ctx context.Context, machine, id uuid.UUID, accepted bool, reason string, raw json.RawMessage) (ok bool, err error) {
	if s.plugins.of(machine, id) == nil {
		return false, nil
	}
	s.plugins.copying.Lock()
	defer s.plugins.copying.Unlock()
	x := s.plugins.of(machine, id)
	if x == nil {
		return true, nil // the same answer twice
	}
	var ack plugin.Ack
	bad := json.Unmarshal(raw, &ack) != nil // also when there is none
	hide := secretHider(x.cmd.Secrets)
	res := pluginResult{ack: &ack}
	if !bad && ack.Installed != nil { // without the list nothing is known, which is not an empty list
		for i := range ack.Installed {
			ack.Installed[i].Reason = hide(ack.Installed[i].Reason, 500)
		}
		created := ""
		if !x.cmd.Replace && (x.cmd.Op == plugin.OpImport || x.cmd.Op == plugin.OpChoose || x.cmd.Op == plugin.OpCopy) {
			created = x.by
		}
		if err := s.copyPlugins(ctx, machine, ack.Installed, x.cmd.ID, created); err != nil {
			return true, err
		}
	}
	for i, y := range ack.Issues {
		ack.Issues[i].Path, ack.Issues[i].Message = hide(y.Path, 300), hide(y.Message, 500)
	}
	for i, y := range ack.Ignored {
		ack.Ignored[i] = hide(y, 300)
	}
	ack.TestError = hide(ack.TestError, 1000)
	if len(ack.Docs) > plugin.MaxDocs {
		ack.Docs = ack.Docs[:plugin.MaxDocs]
	}
	for i, y := range ack.Docs {
		text := strings.ReplaceAll(y.Text, "\x00", "")
		if len(text) > plugin.MaxDocBytes {
			text = strings.ToValidUTF8(text[:plugin.MaxDocBytes], "")
		}
		ack.Docs[i] = plugin.Doc{Path: hide(y.Path, 300), Text: text}
	}
	switch {
	case !bad && ack.Code != "":
		res = pluginResult{err: pluginRefusal(ack.Code, hide(reason, 500))}
	case !accepted && (strings.Contains(reason, "unknown command type") || strings.Contains(reason, "unknown command about plugins")):
		res = pluginResult{err: askFailed(codeUpdateCollector, "The collector of this machine is too old for plugins. Update it.")}
	case !accepted:
		res = pluginResult{err: askFailed(codeRefused, "The machine refused: "+first(hide(reason, 500), "it gave no reason"))}
	case bad || ack.Installed == nil:
		res = pluginResult{err: askFailed(codeSilent, "The answer of the machine cannot be read. Is its collector up to date?")}
	case x.by != "" && x.detail != nil && !ack.Cancelled && len(ack.Issues) == 0:
		s.auditPlugin(ctx, x, &ack)
	}
	if s.plugins.settle(id, x, res) {
		s.plugins.refresh(machine)
		s.hub.Wake("commands")
	}
	return true, nil
}

// secretHider returns a function that cuts a text of the machine and takes out the secrets that
// were sent to it. Collectors do not repeat them; this makes sure.
func secretHider(secrets plugin.Secrets) func(string, int) string {
	var l []string
	for _, v := range secrets {
		if v != nil && *v != "" {
			l = append(l, *v)
			if c := clean(*v, len(*v)); c != "" && c != *v { // the form after clean
				l = append(l, c)
			}
		}
	}
	slices.SortFunc(l, func(a, b string) int { return len(b) - len(a) }) // one can be part of another
	return func(text string, n int) string {
		for _, v := range l {
			text = strings.ReplaceAll(text, v, "[secret]")
		}
		return clean(strings.ReplaceAll(text, "\x00", ""), n)
	}
}

var pluginCodes = map[string]string{
	plugin.CodeDeclined:      "The person at the machine did not agree.",
	plugin.CodeDigestChanged: "The plugin is not the one that the page showed. Look at it again.",
	plugin.CodeNoWindow:      "The machine cannot show a window. Use amc-collector there.",
	plugin.CodeNeedsConfig:   "A required value is missing.",
	plugin.CodeNeedsApproval: "The plugin is not approved.",
	plugin.CodeKeyTaken:      "Another plugin of this machine has this key.",
	plugin.CodeNameDiffers:   "This is a plugin with another name.",
	plugin.CodeInUse:         "A run uses the plugin.",
}

func pluginRefusal(code, reason string) error {
	if code == plugin.CodeNotFound {
		return notFound("plugin")
	}
	if m := pluginCodes[code]; m != "" {
		return askFailed(code, m)
	}
	return askFailed(codeRefused, "The machine refused: "+first(reason, "it gave no reason"))
}

// copyPlugins makes the rows of a machine equal to what its collector reports. created is
// the name of who made the plugin with the ID made.
func (s *Server) copyPlugins(ctx context.Context, machine uuid.UUID, l []plugin.Installed, made uuid.UUID, created string) error {
	ids, keys := []uuid.UUID{}, []string{}
	good := []plugin.Installed{}
	broken := []uuid.UUID{}
	for _, x := range l {
		b, err := json.Marshal(x)
		if x.ID == uuid.Nil || slices.Contains(ids, x.ID) {
			s.log.Warn("a machine reported a plugin without its own ID", "machine", machine)
			continue
		}
		ids = append(ids, x.ID)
		if err != nil || bytes.Contains(b, []byte(`\u0000`)) || x.Manifest == nil || x.Digest == "" || plugin.CheckKey(x.Key) != nil || slices.Contains(keys, x.Key) {
			s.log.Warn("a machine reported a plugin that cannot be read", "machine", machine, "plugin", x.ID)
			broken = append(broken, x.ID)
			continue
		}
		good, keys = append(good, x), append(keys, x.Key)
	}
	var n int64
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		n = 0
		do := func(sql string, args ...any) error {
			tag, err := tx.Exec(ctx, sql, args...)
			n += tag.RowsAffected()
			return err
		}
		if err := do(`DELETE FROM plugins WHERE machine_id = $1 AND id <> ALL($2)`, machine, ids); err != nil {
			return err
		}
		// What cannot be read must not run, but its settings stay.
		if err := do(`UPDATE plugins SET status = 'CHANGED', reason = 'The report of the machine cannot be read.', updated_at = now() WHERE machine_id = $1 AND id = ANY($2) AND status <> 'CHANGED'`, machine, broken); err != nil {
			return err
		}
		// Two plugins can have changed their keys with each other.
		for _, x := range good {
			if _, err := tx.Exec(ctx, `UPDATE plugins SET key = id::text WHERE machine_id = $1 AND (id = $2) <> (key = $3)`, machine, x.ID, x.Key); err != nil {
				return err
			}
		}
		for _, x := range good {
			status := x.Status
			if !slices.Contains([]plugin.Status{plugin.NeedsConfig, plugin.Pending, plugin.Approved}, status) {
				status = plugin.Changed
			}
			config, set := map[string]any{}, []string{}
			for name, v := range x.Config {
				if f := x.Manifest.Field(name); f != nil && !f.Sensitive {
					config[name] = v
				}
			}
			for _, name := range x.SecretsSet {
				if f := x.Manifest.Field(name); f != nil && f.Sensitive {
					set = append(set, name)
				}
			}
			slices.Sort(set)
			by := ""
			if x.ID == made {
				by = created
			}
			if err := do(`INSERT INTO plugins AS p (id, machine_id, key, name, version, digest, manifest, approved_manifest, status, reason, config, secrets_set, allow, approved_at, created_by)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, nullif($10, ''), $11, $12, $13, $14, $15)
ON CONFLICT (id) DO UPDATE SET key = excluded.key, name = excluded.name, version = excluded.version, digest = excluded.digest, manifest = excluded.manifest, approved_manifest = excluded.approved_manifest,
 status = excluded.status, reason = excluded.reason, config = excluded.config, secrets_set = excluded.secrets_set, allow = excluded.allow, approved_at = excluded.approved_at, updated_at = now()
WHERE p.machine_id = excluded.machine_id AND (p.key, p.name, p.version, p.digest, p.manifest, p.approved_manifest, p.status, p.reason, p.config, p.secrets_set, p.allow, p.approved_at)
 IS DISTINCT FROM (excluded.key, excluded.name, excluded.version, excluded.digest, excluded.manifest, excluded.approved_manifest, excluded.status, excluded.reason, excluded.config, excluded.secrets_set, excluded.allow, excluded.approved_at)`,
				x.ID, machine, x.Key, x.Name, x.Version, x.Digest, x.Manifest, x.ApprovedManifest, status, x.Reason, config, set, orEmpty(x.Allow), x.ApprovedAt, by); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil && n > 0 {
		s.changed("plugins")
	}
	return err
}

func (s *Server) auditPlugin(ctx context.Context, x *pluginJob, ack *plugin.Ack) {
	d := x.detail
	d["machine_id"] = x.machine
	for _, y := range ack.Installed {
		if y.ID == x.cmd.ID {
			d["key"], d["name"], d["version"] = y.Key, y.Name, y.Version
		}
	}
	s.audit(ctx, x.actor, "plugin."+x.cmd.Op, "plugin", x.cmd.ID.String(), d)
}

func (s *Server) pluginBundle(w http.ResponseWriter, r *http.Request) error {
	machine, err := machineOf(r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "command_id")
	if err != nil {
		return err
	}
	name := s.plugins.bundleOf(machine, id)
	if name == "" {
		return notFound("command")
	}
	f, err := os.Open(name)
	if errors.Is(err, os.ErrNotExist) {
		return notFound("command")
	}
	if err != nil {
		return err
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/zip")
	_, _ = io.Copy(w, f)
	return nil
}
