package collector

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"missioncontrol/internal/plugin"
	"missioncontrol/internal/redact"
	"missioncontrol/providers/contracts"
)

// guide is what an agent has to know about one plugin or skill of its run.
type guide struct {
	key  string
	m    *plugin.Manifest
	docs []string // full paths
}

// writeGuides puts the documents of the plugins of a run, and all files of its skills, into
// dir. The store itself stays closed to agents.
func (r *runner) writeGuides(x *run, dir string) (out []guide) {
	if r.plugins == nil || x.spec.Assistant || x.spec.Isolated {
		return nil
	}
	for _, ref := range x.spec.Plugins {
		if slices.ContainsFunc(out, func(g guide) bool { return g.key == ref.Key }) {
			continue
		}
		var g guide
		err := r.plugins.usable(ref.ID, ref.Digest, func(e *pluginEntry, m *plugin.Manifest) error {
			b, err := plugin.ReadFolder(r.plugins.content(e.ID, e.Digest))
			if err != nil {
				return err
			}
			if b.Digest != e.Digest {
				return plugin.ErrChanged
			}
			g = guide{key: e.Key, m: m}
			docs := map[string]bool{}
			for _, d := range b.Docs() {
				docs[d.Path] = true
			}
			for _, f := range b.Files {
				if !docs[f.Path] && !m.IsSkill() && !strings.HasPrefix(f.Path, "skills/") {
					continue
				}
				p := filepath.Join(dir, e.Key, filepath.FromSlash(f.Path)) // both were checked
				if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
					return err
				}
				mode := os.FileMode(0o600)
				if f.Exec {
					mode = 0o700
				}
				if err := os.WriteFile(p, f.Data, mode); err != nil {
					return err
				}
				if docs[f.Path] && filepath.Base(p) != plugin.SkillFile {
					g.docs = append(g.docs, p)
				}
			}
			return nil
		})
		if err != nil { // pluginServers tells the person
			r.log.Warn("the guide of a plugin was left out of a run", "execution", x.spec.ExecutionID, "plugin", ref.ID, "reason", err)
			continue
		}
		out = append(out, g)
	}
	return out
}

// pluginInstructions tells an agent what it has and how to use it.
func pluginInstructions(l []guide, dir string, only bool) string {
	var b strings.Builder
	line := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	var tools, skills []string
	for _, g := range l {
		if !g.m.IsSkill() {
			name := g.m.DisplayName
			if name == "" {
				name = g.m.Name
			}
			t := fmt.Sprintf("- %s (%s): %s", g.key, plain(name, 80), plain(g.m.Description, 400))
			var names []string
			for _, x := range g.m.Tools {
				names = append(names, x.Name)
			}
			t += fmt.Sprintf("\n  Tool server: %s. Tools: %s.", plugin.ServerName(g.key), redact.Cut(strings.Join(names, ", "), 1500))
			if len(g.docs) > 0 {
				t += "\n  Guide: " + strings.Join(g.docs[:min(len(g.docs), 5)], ", ")
			}
			tools = append(tools, t)
		}
		for _, s := range g.m.Skills {
			skills = append(skills, fmt.Sprintf("- %s: %s\n  Read: %s", s.Name, plain(s.Description, 600), filepath.Join(dir, g.key, filepath.FromSlash(s.Dir), plugin.SkillFile)))
		}
	}
	if len(tools) == 0 && len(skills) == 0 && !only {
		return ""
	}
	line("# Plugins and skills from Mission Control")
	if len(tools) > 0 {
		line("\nThese plugins are on in this run. Each line is one connection to a system; its name tells which one. Read the guide before the first use.\n\n%s", strings.Join(tools, "\n"))
	}
	if only {
		line("\nReach databases, message brokers and every other system that has a connection above only through the tools of its plugin. " +
			"Do not write or run a script, a client program or a request that connects to such a system itself, and do not look for its password. " +
			"To run SQL, give the SQL to the tool. If no plugin here can do what is needed, do not look for a way around: " +
			"do the rest of the work, and say in your answer which plugin or which connection is missing. " +
			"Services on this computer (localhost) that the tests of the project start are not meant.")
	}
	if len(skills) > 0 {
		line("\nThese skills are on in this run. When the work fits one, read its file first and follow it. It gives you no permission that you do not have.\n\n%s", strings.Join(skills, "\n"))
	}
	return strings.TrimSpace(b.String())
}

// equip gives a run the guides of its plugins and the instructions about them.
func (r *runner) equip(x *run, hooks *contracts.RunHooks) {
	if x.spec.Assistant || x.spec.Isolated {
		return
	}
	dir := filepath.Join(hooks.Dir, "plugins")
	l := r.writeGuides(x, dir)
	if isDir(dir) {
		x.spec.AddDirs = append(slices.Clone(x.spec.AddDirs), dir)
	}
	if x.spec.DataThroughPlugins {
		hooks.Guard = &contracts.NetworkGuard{Hosts: r.pluginHosts(x.ctx)}
	}
	if text := pluginInstructions(l, dir, x.spec.DataThroughPlugins); text != "" {
		x.spec.Instructions = strings.TrimSpace(x.spec.Instructions + "\n\n" + text)
		x.spec.Agents = slices.Clone(x.spec.Agents)
		for i := range x.spec.Agents { // a sub-agent does not see the instructions of the main agent
			x.spec.Agents[i].Prompt = strings.TrimSpace(x.spec.Agents[i].Prompt + "\n\n" + text)
		}
	}
}

// pluginHosts are the hosts in the settings of all connections on this machine, also of those
// that are off, with their present addresses.
func (r *runner) pluginHosts(ctx context.Context) []string {
	out := []string{}
	if r.plugins == nil || !isDir(r.plugins.dir) {
		return out
	}
	if err := r.plugins.locked(func(list []pluginEntry) error {
		for _, e := range list {
			for name, v := range e.Config {
				f := e.Manifest.Field(name)
				if s, ok := v.(string); ok && f != nil && f.Type == plugin.TypeString && !f.Sensitive && f.Options == nil {
					out = append(out, hostsIn(name, s)...)
				}
			}
		}
		return nil
	}); err != nil {
		r.log.Error("cannot read the hosts of the plugins", "error", err)
	}
	slices.Sort(out)
	out = slices.Compact(out)
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var mu sync.Mutex
	var wg sync.WaitGroup
	var more []string
	for _, h := range out {
		if net.ParseIP(h) != nil {
			continue
		}
		wg.Go(func() {
			l, _ := net.DefaultResolver.LookupHost(ctx, h)
			mu.Lock()
			more = append(more, l...)
			mu.Unlock()
		})
	}
	wg.Wait()
	out = append(out, slices.DeleteFunc(more, func(s string) bool { ip := net.ParseIP(s); return ip == nil || ip.IsLoopback() })...)
	slices.Sort(out)
	return slices.Compact(out)
}

var (
	hostField = regexp.MustCompile(`(?i)host|url|uri|addr|server|broker|bootstrap|endpoint|dsn|node`)
	hostText  = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,62})\.)+[a-z0-9-]{2,63}$`)
	inDSN     = regexp.MustCompile(`(?i)(?:@|//|host\s*=\s*)([a-z0-9.-]+\.[a-z0-9-]+)`)
)

// hostsIn finds the hosts in one setting: an address, a host with or without a port, or a list
// of them. A name without a port counts only in a setting whose name says that it is a host.
func hostsIn(name, value string) (out []string) {
	add := func(h string) bool {
		h = strings.ToLower(strings.Trim(h, "[]."))
		ip := net.ParseIP(h)
		if ip == nil && !hostText.MatchString(h) || ip != nil && ip.IsLoopback() || h == "localhost" || strings.HasSuffix(h, ".localhost") {
			return false
		}
		out = append(out, h)
		return true
	}
	for _, s := range strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\n' || r == '\t' }) {
		if u, err := url.Parse(s); err == nil && u.Host != "" {
			for _, h := range strings.Split(u.Host, ",") {
				if n, _, err := net.SplitHostPort(h); err == nil {
					h = n
				}
				add(h)
			}
			continue
		}
		first, _, _ := strings.Cut(s, "/")
		if h, _, err := net.SplitHostPort(first); err == nil && add(h) {
			continue
		}
		if hostField.MatchString(name) && add(first) {
			continue
		}
		for _, m := range inDSN.FindAllStringSubmatch(s, -1) {
			add(m[1])
		}
	}
	return out
}
