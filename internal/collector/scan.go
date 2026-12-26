package collector

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"missioncontrol/providers/contracts"
)

const (
	scanTime    = 5 * time.Second
	scanEntries = 10000 // for each folder, so that a large one does not hide the others
	scanSources = 40
)

// source is a place that may hold knowledge: a folder with documents, or one document.
type source struct {
	Path      string `json:"path"`
	Kind      string `json:"kind"`      // "directory" or "file"
	Documents int    `json:"documents"` // number of text documents below it
	Suggested bool   `json:"suggested"`
}

type scan struct {
	Sources      []source                 `json:"sources"`
	Agents       []contracts.ProjectAgent `json:"agents"`
	Instructions []string                 `json:"instructions"`
	Truncated    bool                     `json:"truncated"`
}

var (
	documentTypes = map[string]bool{".md": true, ".mdx": true, ".rst": true, ".adoc": true, ".txt": true, ".pdf": true, ".docx": true}
	knowledgeName = map[string]bool{"docs": true, "doc": true, "documentation": true, "knowledge": true, "knowledge-base": true, "kb": true, "wiki": true, "adr": true, "handbook": true, "kien-thuc": true}
	skippedDirs   = map[string]bool{"node_modules": true, "vendor": true, "dist": true, "build": true, "target": true, "venv": true, "__pycache__": true}
)

// scanDirectory looks at names only. It opens no document, follows no link and skips
// hidden entries and separate Git checkouts.
func (d *Daemon) scanDirectory(ctx context.Context, path string) (string, *scan, error) {
	rules := d.runner.rules()
	dir, err := rules.resolve(path)
	if err != nil {
		return "", nil, err
	}
	out := &scan{Sources: []source{}, Agents: []contracts.ProjectAgent{}, Instructions: []string{}}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", nil, err
	}
	// Folders with a telling name come first, in case the time runs out.
	slices.SortStableFunc(entries, func(a, b os.DirEntry) int {
		return rank(a.Name()) - rank(b.Name())
	})
	end := time.Now().Add(scanTime)
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || ctx.Err() != nil {
			continue
		}
		if e.Type().IsRegular() {
			if strings.EqualFold(strings.TrimSuffix(name, filepath.Ext(name)), "readme") {
				out.Sources = append(out.Sources, source{Path: name, Kind: "file", Documents: 1, Suggested: true})
			}
			continue
		}
		if !e.IsDir() || skippedDirs[name] {
			continue
		}
		sub := filepath.Join(dir, name)
		if _, err := os.Lstat(filepath.Join(sub, ".git")); err == nil {
			continue
		}
		n, left := 0, scanEntries
		_ = filepath.WalkDir(sub, func(p string, x os.DirEntry, err error) error {
			left--
			if left <= 0 || time.Now().After(end) {
				out.Truncated = true
				return filepath.SkipAll
			}
			if err != nil {
				return nil
			}
			if x.IsDir() {
				if p != sub && (strings.HasPrefix(x.Name(), ".") || skippedDirs[x.Name()]) {
					return filepath.SkipDir
				}
				return nil
			}
			if x.Type().IsRegular() && documentTypes[strings.ToLower(filepath.Ext(x.Name()))] {
				n++
			}
			return nil
		})
		if n > 0 {
			out.Sources = append(out.Sources, source{Path: name, Kind: "directory", Documents: n, Suggested: rank(name) == 0})
		}
	}
	slices.SortStableFunc(out.Sources, func(a, b source) int {
		if a.Suggested != b.Suggested {
			if a.Suggested {
				return -1
			}
			return 1
		}
		return b.Documents - a.Documents
	})
	if len(out.Sources) > scanSources {
		out.Sources = out.Sources[:scanSources]
	}
	for _, id := range d.order {
		if p, ok := d.adapters[id].(contracts.ProjectInspector); ok {
			info := p.InspectProject(dir)
			out.Agents, out.Instructions = append(out.Agents, info.Agents...), append(out.Instructions, info.Instructions...)
		}
	}
	return dir, out, nil
}

func rank(name string) int {
	if knowledgeName[strings.ToLower(name)] {
		return 0
	}
	return 1
}

func (d *Daemon) scan(ctx context.Context, c command) {
	dir, res, err := d.scanDirectory(ctx, c.Directory)
	if err != nil {
		d.ack(ctx, c, err)
		return
	}
	d.answer(ctx, c, map[string]any{"accepted": true, "directory": dir, "scan": res})
}
