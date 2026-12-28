package server

import (
	"cmp"
	"path"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// The folders of a profile are those of another machine. Nothing here may use one before a
// person, or an earlier import, has said what stands for it on this side.

// pathMap says that a folder of the file, with all below it, is another folder here.
type pathMap struct {
	From      string     `json:"from"`
	To        *string    `json:"to"` // nil: the person leaves it out, whatever is proposed
	MachineID *uuid.UUID `json:"machine_id"`
}

func isDrive(p string) bool {
	return len(p) > 1 && p[1] == ':' && (p[0]|0x20) >= 'a' && (p[0]|0x20) <= 'z'
}

func isWindows(p string) bool { return isDrive(p) || strings.HasPrefix(p, `\`) }

// isForeignAbs also knows network folders and drives, which isAbs does not on every system.
func isForeignAbs(p string) bool { return isAbs(p) || isWindows(p) }

// cleanPath is path.Clean that also knows Windows paths and keeps their separators.
func cleanPath(p string) string {
	if !isWindows(p) {
		return path.Clean(p)
	}
	q := strings.ReplaceAll(p, `\`, "/")
	share := strings.HasPrefix(q, "//")
	q = path.Clean(q)
	if share {
		q = "/" + q
	}
	if isDrive(q) && len(q) == 2 {
		q += "/"
	}
	if strings.Contains(p, `\`) {
		q = strings.ReplaceAll(q, "/", `\`)
	}
	return q
}

// pathKey makes two spellings of one path equal and has no separator at its end.
func pathKey(p string) string {
	p = cleanPath(p)
	if isWindows(p) {
		p = strings.ToLower(strings.ReplaceAll(p, `\`, "/"))
	}
	return strings.TrimRight(p, "/")
}

// below returns what of p comes after the folder dir, both cleaned.
func below(p, dir string) (rest string, ok bool) {
	k, d := pathKey(p), pathKey(dir)
	if k == d {
		return "", true
	}
	if !strings.HasPrefix(k, d+"/") {
		return "", false
	}
	// The spelling of the file counts. Lower case can have another length, so count segments.
	segments := strings.Split(strings.Trim(strings.ReplaceAll(cleanPath(p), sep(p), "/"), "/"), "/")
	n := 0
	if t := strings.Trim(d, "/"); t != "" {
		n = strings.Count(t, "/") + 1
	}
	return strings.Join(segments[n:], "/"), true
}

func sep(p string) string {
	if isWindows(p) && strings.Contains(p, `\`) {
		return `\`
	}
	return "/"
}

// around finds the longest folder of an index by pathKey that p is or lies in.
func around[T any](l map[string]T, p string) (v T, ok bool) {
	for k := pathKey(p); ; {
		if v, ok = l[k]; ok {
			return v, true
		}
		i := strings.LastIndexByte(k, '/')
		if i < 0 {
			return v, false
		}
		k = k[:i]
	}
}

// pathMaps are indexes by pathKey: what the person said, and what is only a proposal.
type pathMaps struct{ own, known map[string]pathMap }

// apply gives the place of p here. The longest folder around it wins, and any that the person
// named goes before a proposal.
func (l pathMaps) apply(p string) (to string, machine *uuid.UUID, ok bool) {
	m, ok := around(l.own, p)
	if !ok {
		m, ok = around(l.known, p)
	}
	if !ok || m.To == nil { // the person leaves this folder out
		return "", nil, false
	}
	to = *m.To
	if rest, _ := below(p, m.From); rest != "" {
		s := sep(to)
		to = strings.TrimRight(to, `/`+s) + s + strings.ReplaceAll(rest, "/", s)
	}
	return to, m.MachineID, true
}

// checkPaths tidies what the person sent.
func checkPaths(l []pathMap, machines map[uuid.UUID]*profileMachine) ([]pathMap, error) {
	if len(l) > 5000 {
		return nil, invalidField("paths", "Too many paths")
	}
	var out []pathMap
	seen := map[string]bool{}
	for _, m := range l {
		to := strings.TrimSpace(deref(m.To))
		if m.To != nil && to == "" {
			continue // nothing said yet
		}
		for _, p := range []string{m.From, first(to, m.From)} {
			if !isForeignAbs(p) || strings.ContainsAny(p, "\x00\r\n") || len(p) > 4000 {
				return nil, invalidField("paths", "Each path must be a full path")
			}
		}
		if m.To != nil && !isAbs(to) {
			return nil, invalidField("paths", "This is not a full path: "+to)
		}
		if m.MachineID != nil && machines[*m.MachineID] == nil {
			return nil, invalidField("paths", "This machine does not exist")
		}
		if k := pathKey(m.From); seen[k] {
			return nil, invalidField("paths", "This path is there twice: "+m.From)
		} else {
			seen[k] = true
		}
		if m.To == nil {
			out = append(out, pathMap{From: cleanPath(m.From)})
			continue
		}
		to = cleanPath(to)
		out = append(out, pathMap{cleanPath(m.From), &to, m.MachineID})
	}
	slices.SortFunc(out, func(a, b pathMap) int { return cmp.Compare(pathKey(a.From), pathKey(b.From)) })
	return out, nil
}

// proposals collects what is known from the items that are here already. Where two of them
// disagree, only the person can say.
type proposals struct{ m map[string]*pathMap }

func (p *proposals) add(m pathMap) {
	k := pathKey(m.From)
	old, ok := p.m[k]
	switch {
	case !ok:
		p.m[k] = &m
	case old != nil && (*old.To != *m.To || deref(old.MachineID) != deref(m.MachineID)):
		p.m[k] = nil
	}
}

func (p *proposals) with(own []pathMap) pathMaps {
	out := pathMaps{map[string]pathMap{}, map[string]pathMap{}}
	for k, m := range p.m {
		if m != nil {
			out.known[k] = *m
		}
	}
	for _, m := range own {
		out.own[pathKey(m.From)] = m
	}
	return out
}
