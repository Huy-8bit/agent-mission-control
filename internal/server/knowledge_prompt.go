package server

import (
	"cmp"
	"path"
	"slices"
	"strings"
	"time"

	kb "missioncontrol/internal/knowledge"
)

// What a run is told about its sources: where they are and what is in them, never the
// content. The agent then opens only what its work needs.

const (
	outlineLines = 30     // documents that are named per source
	outlineChars = 3_000  // per source
	outlineTotal = 12_000 // of all sources of a run
)

// inOrder puts the sources that agents read first at the top, and keeps groups together.
func inOrder(l []knowledge) []knowledge {
	l = slices.Clone(l)
	slices.SortStableFunc(l, func(a, b knowledge) int {
		if a.First != b.First {
			if a.First {
				return -1
			}
			return 1
		}
		return cmp.Compare(strings.ToLower(a.Group), strings.ToLower(b.Group))
	})
	return l
}

// heading is the line above a source, if it begins a new part of the list.
func heading(before *knowledge, k knowledge) string {
	switch {
	case k.First && before == nil:
		return "Read first:\n"
	case k.First || before != nil && !before.First && strings.EqualFold(before.Group, k.Group):
		return ""
	case k.Group != "" && before == nil:
		return k.Group + ":\n"
	case k.Group != "":
		return "\n" + k.Group + ":\n"
	case before != nil:
		return "\nMore:\n"
	}
	return ""
}

type outline struct {
	checks map[string][]*knowledgeCheck
	used   int
}

func (o *outline) check(at string) *knowledgeCheck {
	if l := o.checks[path.Clean(at)]; len(l) > 0 {
		return l[0]
	}
	return nil
}

// goneFor is how long "missing" counts. After that the source may well be back.
const goneFor = 15 * time.Minute

// gone says that the source was not usable on this machine a moment ago.
func (o *outline) gone(at string) bool {
	c := o.check(at)
	return c != nil && (c.Status == kb.CheckMissing || c.Status == kb.CheckOutside) && time.Since(c.CheckedAt) < goneFor
}

// isDir goes by the last look, else by the name.
func (o *outline) isDir(at string) bool {
	if c := o.check(at); c != nil && c.Kind != nil {
		return *c.Kind == kb.KindDirectory
	}
	return path.Ext(at) == ""
}

// about names the table of contents of a source, or its documents if there is none.
func (o *outline) about(at string) string {
	c := o.check(at)
	if c == nil {
		return ""
	}
	switch c.Status {
	case kb.CheckOK:
	case kb.CheckMissing:
		return "  MISSING on this machine at the last look. Say so if the work needs it.\n"
	case kb.CheckEmpty:
		return "  It was empty at the last look.\n"
	default:
		return "  It could not be read at the last look. Say so if the work needs it.\n"
	}
	if deref(c.Kind) != kb.KindDirectory {
		return ""
	}
	if c.Index != nil {
		return "  Start with its index: " + path.Join(at, clean(*c.Index, 500)) + "\n"
	}
	most := min(outlineChars, outlineTotal-o.used)
	var b strings.Builder
	n := 0
	for _, d := range c.Outline {
		line := "    " + clean(d.Path, 300)
		if t := clean(d.Title, 120); t != "" {
			line += ": " + t
		}
		if line += "\n"; n == outlineLines || b.Len()+len(line) > most {
			break
		}
		b.WriteString(line)
		n++
	}
	if n == 0 {
		return "" // no room, or nothing known
	}
	o.used += b.Len()
	out := "  It has no index. Documents:\n" + b.String()
	if left := max(c.Documents, len(c.Outline)) - n; left > 0 {
		out += "    and " + itoa(left) + " more\n"
	}
	return out
}
