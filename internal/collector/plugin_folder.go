package collector

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/plugin"
)

// People put plugins and skills into one folder. The collector looks at it when it starts and
// when somebody asks, installs what is new and takes over what changed. It never changes the
// folder. What it installs waits for the approval of the person, as anything that can write
// to the folder could have put it there.

const pluginFolderReadme = `# Plugins and skills

Copy the folder of a plugin or of a skill to here, one folder for each. Then restart
Mission Control, or press "Look again" on the page "Plugins & skills".

- A plugin has .claude-plugin/plugin.json and .mcp.json.
- A skill has SKILL.md.

Passwords do not belong here. Enter them on the page Config.
`

// readPluginFolder finds the plugins and skills in a folder.
func readPluginFolder(dir string) (r plugin.Folder, found map[string]*plugin.Bundle) {
	r = plugin.Folder{Path: dir, ScannedAt: time.Now().UTC(), Found: []plugin.Found{}, Problems: []plugin.Problem{}, Skipped: []string{}}
	found = map[string]*plugin.Bundle{}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		if err = os.MkdirAll(dir, 0o755); err == nil {
			_ = os.WriteFile(filepath.Join(dir, "README.md"), []byte(pluginFolderReadme), 0o644)
		}
	}
	if err != nil {
		r.Error = "The folder of the plugins cannot be read."
		return r, found
	}
	folder := map[string]string{} // by name of the plugin
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || !e.IsDir() && e.Type()&fs.ModeSymlink == 0 {
			continue
		}
		p := filepath.Join(dir, name)
		if e.IsDir() && !looksLikePlugin(p) {
			r.Skipped = append(r.Skipped, plain(name, 100))
			continue
		}
		if len(r.Found)+len(r.Problems) >= maxPlugins {
			r.Error = fmt.Sprintf("The folder has more than %d plugins. The others were left out.", maxPlugins)
			break
		}
		b, err := plugin.ReadFolder(p)
		switch {
		case err != nil:
			r.Problems = append(r.Problems, plugin.Problem{Folder: name, Issues: []plugin.Issue{{Code: plugin.ManifestInvalid, Message: "The folder cannot be read. Look at it again when nothing writes to it."}}})
		case !b.OK():
			r.Problems = append(r.Problems, plugin.Problem{Folder: name, Issues: b.Issues[:min(len(b.Issues), 20)]})
		case folder[b.Manifest.Name] != "":
			r.Problems = append(r.Problems, plugin.Problem{Folder: name, Name: b.Manifest.Name, Issues: []plugin.Issue{{Code: plugin.DuplicateName, Path: "name",
				Message: fmt.Sprintf("The folder %s has a plugin with the same name. Keep one, or give this one another name.", plain(folder[b.Manifest.Name], 100))}}})
		default:
			folder[b.Manifest.Name], found[b.Manifest.Name] = name, b
			r.Found = append(r.Found, plugin.Found{Folder: name, Name: b.Manifest.Name, Digest: b.Digest})
		}
	}
	return r, found
}

// looksLikePlugin says whether a folder, or the only folder in it, wants to be a plugin or a
// skill. Others, such as tests, are no mistake.
func looksLikePlugin(dir string) bool {
	marked := func(d string) bool {
		return fileExists(filepath.Join(d, filepath.FromSlash(plugin.ManifestFile))) || fileExists(filepath.Join(d, plugin.ServerFile)) || fileExists(filepath.Join(d, plugin.SkillFile))
	}
	if marked(dir) {
		return true
	}
	l, err := os.ReadDir(dir)
	l = slices.DeleteFunc(l, func(e os.DirEntry) bool { return e.Name() == ".DS_Store" })
	return err == nil && len(l) == 1 && l[0].IsDir() && marked(filepath.Join(dir, l[0].Name()))
}

// scanPlugins makes the installed plugins equal to those in the folder. A new one gets one
// connection without settings; a changed one is replaced in each of its connections and keeps
// their settings. One whose folder is gone stays, because its settings would be lost.
func (d *Daemon) scanPlugins() {
	dir := d.opt.PluginFolder
	if dir == "" {
		return
	}
	d.plugins.scan.Lock()
	defer d.plugins.scan.Unlock()
	r, found := readPluginFolder(dir)
	installed, err := d.plugins.store.list()
	if err != nil {
		d.log.Error("cannot read the installed plugins", "error", err)
		r.Error = "The installed plugins cannot be read."
		found = nil
	}
	problem := func(f plugin.Found, issues ...plugin.Issue) {
		r.Problems = append(r.Problems, plugin.Problem{Folder: f.Folder, Name: f.Name, Issues: issues})
	}
	for _, f := range r.Found {
		b := found[f.Name]
		if b == nil {
			continue
		}
		there := false
		keys := []string{}
		for _, x := range installed {
			keys = append(keys, x.Key)
			if x.Name != f.Name {
				continue
			}
			there = true
			if x.Digest == f.Digest {
				continue
			}
			if d.pluginInUse(x.ID) {
				problem(f, plugin.Issue{Code: plugin.CodeInUse, Path: x.Key, Message: "A run uses the old version. Look again when it has ended."})
				continue
			}
			code, issues, err := d.plugins.store.install(x.ID, true, "", b, d.pluginInUse)
			d.scanned(f, x.Key, code, issues, err, problem)
		}
		if !there {
			key := f.Name
			for i := 2; slices.Contains(keys, key); i++ {
				key = fmt.Sprintf("%s-%d", f.Name[:min(len(f.Name), 36)], i)
			}
			code, issues, err := d.plugins.store.install(uuid.New(), false, key, b, d.pluginInUse)
			d.scanned(f, key, code, issues, err, problem)
		}
	}
	d.mu.Lock()
	d.inFolder = &r
	d.mu.Unlock()
}

func (d *Daemon) scanned(f plugin.Found, key, code string, issues []plugin.Issue, err error, problem func(plugin.Found, ...plugin.Issue)) {
	switch {
	case err != nil:
		d.log.Error("cannot install a plugin from the folder", "plugin", f.Name, "error", err)
		problem(f, plugin.Issue{Code: plugin.ManifestInvalid, Path: key, Message: "The plugin could not be installed. The log of the collector says why."})
	case len(issues) > 0:
		problem(f, issues...)
	case code != "":
		problem(f, plugin.Issue{Code: code, Path: key, Message: "The plugin could not be installed."})
	default:
		d.log.Info("took a plugin from the folder", "plugin", f.Name, "key", key, "digest", f.Digest[:12])
	}
}

// docs returns the documents of an installed plugin, also of one that waits for approval: the
// person reads them before the decision.
func (s *pluginStore) docs(id uuid.UUID) (out []plugin.Doc, code string, err error) {
	err = s.locked(func(list []pluginEntry) error {
		e := findPlugin(list, id)
		if e == nil {
			code = plugin.CodeNotFound
			return nil
		}
		b, err := plugin.ReadFolder(s.content(e.ID, e.Digest))
		if err != nil {
			return errors.New("the files of the plugin cannot be read")
		}
		if b.Digest != e.Digest {
			code = plugin.CodeDigestChanged
			return nil
		}
		out = b.Docs()
		return nil
	})
	return out, code, err
}
