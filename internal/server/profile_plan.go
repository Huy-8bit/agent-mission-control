package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"missioncontrol/internal/redact"
	"missioncontrol/internal/store"
)

// The import of a profile. The file is not trusted: every entry goes through the checks that
// the app uses for the same thing. The preview and the import make the same plan, and the
// digest proves that a person saw this one.

const (
	choiceAdd     = "add"
	choiceSkip    = "skip"
	choiceReplace = "replace"
	choiceCopy    = "copy"

	stateNew       = "new"
	stateSame      = "same"
	stateDifferent = "different"
	stateInvalid   = "invalid"
)

type profileInput struct {
	File    json.RawMessage   `json:"file"`
	Paths   []pathMap         `json:"paths"`
	Choices map[string]string `json:"choices"`
	Digest  string            `json:"digest"`
}

type (
	planItem struct {
		Key      string       `json:"key"`
		Kind     string       `json:"kind"`
		Name     string       `json:"name"`
		State    string       `json:"state"`
		Existing *planTarget  `json:"existing"`
		SavedAs  *string      `json:"saved_as"`
		Choice   string       `json:"choice"`
		Choices  []string     `json:"choices"`
		Changes  []planChange `json:"changes"`
		Problems []string     `json:"problems"`

		origin *uuid.UUID
		link   *profileOrigin // how an earlier import knew it
		note   string         // a warning, if it is written
		hidden bool           // a text has characters that nobody sees
		taken  bool           // the item here belongs to another entry already
		id     uuid.UUID      // here, after the import; Nil: it is not here
		paths  []pathMap      // that were used for it
		save   func(ctx context.Context, tx pgx.Tx) error
	}
	planTarget struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Builtin bool   `json:"builtin"`
	}
	planChange struct {
		Field  string  `json:"field"`
		Before *string `json:"before"`
		After  *string `json:"after"`
	}
	planPath struct {
		From      string     `json:"from"`
		Kind      string     `json:"kind"`
		Machine   *string    `json:"machine_name"`
		UsedBy    []string   `json:"used_by"`
		To        *string    `json:"to"`
		MachineID *uuid.UUID `json:"machine_id"`
		Allowed   *bool      `json:"allowed"`
	}
	planPermission struct {
		Item   string  `json:"item"`
		What   string  `json:"what"`
		Detail *string `json:"detail"`
		Value  string  `json:"value"`
	}
)

type profilePlan struct {
	Digest      string           `json:"digest"`
	Version     int              `json:"format_version"`
	ExportedAt  *time.Time       `json:"exported_at"`
	Items       []*planItem      `json:"items"`
	Paths       []*planPath      `json:"paths"`
	Permissions []planPermission `json:"permissions"`
	Warnings    []string         `json:"warnings"`

	st       *profileState
	machines map[uuid.UUID]*profileMachine
	choices  map[string]string
	claimed  map[uuid.UUID]bool
	maps     pathMaps
	warned   map[string]bool
}

// profileFile is a file whose entries are not decoded yet, so that one bad entry does not
// spoil the others.
type profileFile struct {
	version    int
	exportedAt *time.Time
	machines   map[string]string // key to name
	roles, workflows, workspaces, projects,
	settings []json.RawMessage
}

func parseProfile(raw json.RawMessage) (*profileFile, error) {
	var top map[string]json.RawMessage
	if json.Unmarshal(raw, &top) != nil || top == nil {
		return nil, invalidField("file", "This is not a profile of Mission Control")
	}
	var format string
	_ = json.Unmarshal(top["format"], &format)
	if format != profileFormat && format != libraryFormat {
		return nil, invalidField("file", "This is not a profile of Mission Control")
	}
	f := &profileFile{machines: map[string]string{}}
	if json.Unmarshal(top["version"], &f.version) != nil || f.version < 1 {
		return nil, invalidField("file", "The file has no valid format version")
	}
	if f.version > profileVersion {
		return nil, invalidField("file", fmt.Sprintf("This file has the format version %d and this Mission Control knows only version %d. Update Mission Control first", f.version, profileVersion))
	}
	_ = json.Unmarshal(top["exported_at"], &f.exportedAt)
	lists := []struct {
		name string
		out  *[]json.RawMessage
		most int
	}{{"roles", &f.roles, 500}, {"workflows", &f.workflows, 500}, {"workspaces", &f.workspaces, 500}, {"projects", &f.projects, 2000}}
	if format == libraryFormat {
		lists = lists[:2]
	}
	for _, l := range lists {
		if v, ok := top[l.name]; ok && json.Unmarshal(v, l.out) != nil {
			return nil, invalidField("file", l.name+" must be a list")
		}
		if len(*l.out) > l.most {
			return nil, invalidField("file", fmt.Sprintf("The file holds more than %d %s", l.most, l.name))
		}
	}
	if format == libraryFormat {
		return f, nil
	}
	var machines []json.RawMessage
	_ = json.Unmarshal(top["machines"], &machines)
	for _, b := range machines {
		var m struct{ Key, Name string }
		if json.Unmarshal(b, &m) == nil && m.Name != "" && len(m.Name) <= 200 {
			f.machines[m.Key] = m.Name
		}
	}
	if v := top["settings"]; v != nil && string(v) != "null" {
		f.settings = []json.RawMessage{v}
	}
	return f, nil
}

// decodeEntry reads one entry. A field of the wrong type is a problem of this entry.
func decodeEntry(it *planItem, raw json.RawMessage, v any) {
	var doc any
	_ = json.Unmarshal(raw, &doc)
	it.checkCharacters("", doc)
	if _, ok := doc.(map[string]any); !ok {
		it.problem("The entry must be an object")
		return
	}
	// Of two fields with one name, the check above saw only the last. The entry is read from
	// what was checked, not from the file.
	raw, err := json.Marshal(doc)
	if err == nil {
		err = json.Unmarshal(raw, v)
	}
	var wrong *json.UnmarshalTypeError
	if errors.As(err, &wrong) {
		it.problem("%s has the wrong type (%s)", first(wrong.Field, "The entry"), wrong.Value)
	} else if err != nil {
		it.problem("The entry cannot be read: %s", err)
	}
}

// checkCharacters finds what a person who reads the preview cannot see, but an agent reads.
func (it *planItem) checkCharacters(field string, v any) {
	switch x := v.(type) {
	case string:
		for _, r := range x {
			switch hiddenCharacter(r) {
			case characterRefused:
				it.problem("%s holds the hidden character U+%04X, which is not allowed", first(field, "The entry"), r)
			case characterWarned:
				it.hidden = true
			}
		}
	case []any:
		for _, y := range x {
			it.checkCharacters(field, y)
		}
	case map[string]any:
		for k, y := range x {
			it.checkCharacters(field, k)
			it.checkCharacters(first(field, redact.Cut(strings.ToValidUTF8(k, "?"), 40)), y)
		}
	}
}

const (
	characterFine = iota
	characterWarned
	characterRefused
)

// hiddenCharacter leaves the joiners alone: emoji and several languages need them.
func hiddenCharacter(r rune) int {
	switch {
	case r == 0, r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069, // change the order in which text is shown
		r >= 0xE0000 && r <= 0xE007F: // a second alphabet that nothing shows
		return characterRefused
	case r == 0x200B, r == 0x200E, r == 0x200F, r == 0x061C, r == 0x00AD, r == 0xFEFF, r >= 0x2060 && r <= 0x2064, r >= 0xE0100 && r <= 0xE01EF:
		return characterWarned
	}
	return characterFine
}

const (
	maxProblems = 20
	maxWarnings = 300
	maxUsedBy   = 20
)

func (it *planItem) problem(format string, a ...any) {
	m := fmt.Sprintf(format, a...)
	switch {
	case slices.Contains(it.Problems, m) || len(it.Problems) > maxProblems:
	case len(it.Problems) == maxProblems:
		it.Problems = append(it.Problems, "There are more problems")
	default:
		it.Problems = append(it.Problems, m)
	}
}

// failed turns the errors of a check into problems.
func (it *planItem) failed(err error) {
	if err == nil {
		return
	}
	if l, ok := err.(interface{ Unwrap() []error }); ok {
		for _, e := range l.Unwrap() {
			it.failed(e)
		}
		return
	}
	var e *apiError
	if !errors.As(err, &e) {
		it.problem("%s", err)
		return
	}
	for k := range e.Fields {
		it.problem("%s: %s", k, e.Message)
		return
	}
	it.problem("%s", e.Message)
}

// change notes a field that differs from the item here. A new entry has nothing here, so there
// before is ignored and every field that is not empty counts.
func (it *planItem) change(field string, before, after any) {
	b := planText(after)
	if it.Existing == nil {
		if deref(b) != "" {
			it.Changes = append(it.Changes, planChange{field, nil, b})
		}
		return
	}
	a := planText(before)
	if deref(a) != deref(b) || (a == nil) != (b == nil) {
		it.Changes = append(it.Changes, planChange{field, a, b})
	}
}

// planText is a value as a person reads it. Nil stays nil.
func planText(v any) *string {
	var t string
	switch x := v.(type) {
	case nil:
		return nil
	case *string:
		return x
	case bool:
		t = strconv.FormatBool(x)
	case string:
		t = x
	case []string:
		t = strings.Join(x, "\n")
	case []knowledge:
		l := make([]string, len(x))
		for i, k := range x {
			l[i] = knowledgeText(k)
		}
		t = strings.Join(l, "\n")
	case map[string]string:
		var l []string
		for _, k := range slices.Sorted(maps.Keys(x)) {
			l = append(l, k+": "+x[k])
		}
		t = strings.Join(l, "\n")
	case *int:
		if x == nil {
			return nil
		}
		t = strconv.Itoa(*x)
	default:
		b, _ := json.MarshalIndent(v, "", "  ")
		t = string(b)
	}
	return &t
}

func knowledgeText(k knowledge) string {
	var m map[string]any
	b, _ := json.Marshal(k)
	_ = json.Unmarshal(b, &m)
	t := k.Path
	if k.About != "" {
		t += ": " + k.About
	}
	for _, f := range slices.Sorted(maps.Keys(m)) {
		if v := m[f]; f != "path" && f != "about" && v != "" && v != false {
			t += fmt.Sprintf(" [%s: %v]", f, v)
		}
	}
	return t
}

// decide sets what the entry is and what happens to it. A choice that is not possible, or
// not any more, gives the usual one: a new entry is added, all else stays as it is here.
func (p *profilePlan) decide(it *planItem, canReplace, canCopy bool) {
	usual := choiceSkip
	switch {
	case len(it.Problems) > 0:
		it.State, it.Choices, it.Changes = stateInvalid, []string{choiceSkip}, []planChange{}
	case it.Existing == nil:
		it.State, it.Choices, usual = stateNew, []string{choiceAdd, choiceSkip}, choiceAdd
	case len(it.Changes) == 0:
		// Offering no copy here is what keeps a second import from making doubles.
		it.State, it.Choices = stateSame, []string{choiceSkip}
	default:
		it.State, it.Choices = stateDifferent, []string{choiceSkip}
		if canReplace && !it.taken {
			it.Choices = append(it.Choices, choiceReplace)
		}
		if canCopy {
			it.Choices = append(it.Choices, choiceCopy)
		}
	}
	it.Choice = usual
	if c := p.choices[it.Key]; slices.Contains(it.Choices, c) {
		it.Choice = c
	}
	switch it.Choice {
	case choiceAdd, choiceCopy:
		it.id = uuid.New()
	default:
		it.id = uuid.Nil
		if it.Existing != nil {
			it.id, _ = uuid.Parse(it.Existing.ID)
		}
	}
}

func (it *planItem) writes() bool { return it.Choice != choiceSkip }

func (it *planItem) savedAs(name string) {
	if it.writes() && name != it.Name {
		it.SavedAs = &name
	}
}

func (p *profilePlan) item(kind string, n int) *planItem {
	it := &planItem{Key: fmt.Sprintf("%s:%d", kind, n+1), Kind: kind, Changes: []planChange{}, Problems: []string{}}
	p.Items = append(p.Items, it)
	return it
}

func (p *profilePlan) named(it *planItem, name string) {
	it.Name = redact.Cut(strings.TrimSpace(name), 200) // a longer one is refused by every check
	if it.Name == "" {
		it.Name = "Entry " + it.Key[strings.IndexByte(it.Key, ':')+1:]
	}
}

func (p *profilePlan) warn(format string, a ...any) {
	if m := fmt.Sprintf(format, a...); !p.warned[m] {
		p.warned[m] = true
		if len(p.Warnings) < maxWarnings {
			p.Warnings = append(p.Warnings, m)
		}
	}
}

// permit shows what an entry says about what. was is the value here: a replacement that takes
// it away is shown too, because a rule or a limit that is gone lets agents do more.
func (p *profilePlan) permit(it *planItem, what, value, was string) {
	if strings.TrimSpace(value) == "" {
		if it.Choice != choiceReplace || strings.TrimSpace(was) == "" {
			return
		}
		value = "Removed. Until now: " + was
	}
	p.Permissions = append(p.Permissions, planPermission{Item: it.Key, What: what, Value: value})
}

func yesNo(v bool) string { return map[bool]string{true: "Yes", false: "No"}[v] }

func numberText(n *int) string { return deref(planText(n)) }

// known finds the item here that an entry was before: the one that an earlier import made
// from it, or, back on the machine where it was made, itself.
func (p *profilePlan) known(kind string, id *uuid.UUID, here func(uuid.UUID) bool) (uuid.UUID, *profileOrigin) {
	if id == nil {
		return uuid.Nil, nil
	}
	for _, o := range p.st.Origins {
		if o.Kind == kind && o.OriginID == *id && here(o.LocalID) {
			return o.LocalID, o
		}
	}
	if here(*id) {
		return *id, nil
	}
	return uuid.Nil, nil
}

// match pairs the entries of one kind with what is here, first by origin, then by name. ID 0
// means that there is none.
func match[T any](p *profilePlan, kind string, items []*planItem, local []T, id func(T) uuid.UUID, names func(i int, l T) (exact, fold bool)) []*T {
	out := make([]*T, len(items))
	find := func(x uuid.UUID) *T {
		for i := range local {
			if id(local[i]) == x {
				return &local[i]
			}
		}
		return nil
	}
	seen := map[uuid.UUID]bool{}
	for i, it := range items {
		if it.origin != nil {
			if seen[*it.origin] {
				it.problem("The file holds this entry twice")
				continue
			}
			seen[*it.origin] = true
		}
		x, link := p.known(kind, it.origin, func(x uuid.UUID) bool { return find(x) != nil })
		if x == uuid.Nil || p.claimed[x] {
			continue
		}
		out[i], it.link, p.claimed[x] = find(x), link, true
	}
	for i, it := range items {
		if out[i] != nil {
			continue
		}
		var best *T
		for j := range local {
			exact, fold := names(i, local[j])
			if exact {
				best = &local[j]
				break
			}
			if fold && best == nil {
				best = &local[j]
			}
		}
		if best == nil {
			continue
		}
		out[i] = best
		if x := id(*best); p.claimed[x] {
			it.taken = true
		} else {
			p.claimed[x] = true
		}
	}
	return out
}

// nameHere is the name that a replaced item gets. A name that a person gave it here stays,
// unless the name in the file is new.
func (it *planItem) nameHere(file, here string) string {
	if it.link != nil && it.link.Name == file {
		return here
	}
	return file
}

var (
	nameNumber = regexp.MustCompile(` \d+$`)
	keyNumber  = regexp.MustCompile(`-\d+$`)
	modeName   = regexp.MustCompile(`^(?:[A-Za-z][A-Za-z0-9_.-]{0,63})?$`)
)

// nameBase is a name without its number, short enough to get another one.
func nameBase(name string, most int) string {
	base := strings.TrimSpace(nameNumber.ReplaceAllString(name, ""))
	for len(base) > most-6 {
		r := []rune(base)
		base = string(r[:len(r)-1])
	}
	return base
}

// freeName gives "Reviewer 2", "Reviewer 3": the first name from that number on that nobody has.
func freeName(name string, most, from int, taken func(string) bool) string {
	base := nameBase(name, most)
	for n := from; ; n++ {
		if s := fmt.Sprintf("%s %d", base, n); !taken(s) {
			return s
		}
	}
}

// namer gives free names to copies. It remembers where each count is, so that many copies of
// one name do not begin at 2 again and again.
type namer struct {
	fold bool
	used map[string]bool
	next map[string]int
}

func newNamer(fold bool) *namer { return &namer{fold, map[string]bool{}, map[string]int{}} }

func (n *namer) key(s string) string {
	if n.fold {
		return strings.ToLower(s)
	}
	return s
}

func (n *namer) add(s string) { n.used[n.key(s)] = true }

func (n *namer) free(name string, most int) string {
	base := nameBase(name, most)
	s := freeName(name, most, max(2, n.next[base]), func(s string) bool { return n.used[n.key(s)] })
	n.next[base], _ = strconv.Atoi(s[len(base)+1:])
	n.add(s)
	return s
}

// libraryOrigin stands for the ID that the older files do not have, so that also their copies
// are found again.
func libraryOrigin(kind, name string) *uuid.UUID {
	id := uuid.NewSHA1(store.DefaultOrg, []byte("profile\x00"+kind+"\x00"+strings.ToLower(strings.TrimSpace(name))))
	return &id
}

func orOrigin(id *uuid.UUID, kind, name string) *uuid.UUID {
	if id == nil {
		return libraryOrigin(kind, name)
	}
	return id
}

func planProfile(in *profileInput, st *profileState) (*profilePlan, error) {
	f, err := parseProfile(in.File)
	if err != nil {
		return nil, err
	}
	p := &profilePlan{Version: f.version, ExportedAt: f.exportedAt, Items: []*planItem{}, Paths: []*planPath{}, Permissions: []planPermission{}, Warnings: []string{},
		st: st, machines: map[uuid.UUID]*profileMachine{}, choices: in.Choices, claimed: map[uuid.UUID]bool{}, warned: map[string]bool{}}
	for _, m := range st.Machines {
		p.machines[m.ID] = m
	}
	own, err := checkPaths(in.Paths, p.machines)
	if err != nil {
		return nil, err
	}

	keys, roles := p.planRoles(f)
	workflows := p.planWorkflows(f, keys, roles)
	p.planPlaces(f, own, keys, roles, workflows)
	p.planSettings(f)

	there := map[string]bool{}
	for _, it := range p.Items {
		there[it.Key] = true
	}
	for k, c := range in.Choices {
		if !there[k] {
			return nil, invalidField("choices", "The file has no entry "+k)
		}
		if !slices.Contains([]string{choiceAdd, choiceSkip, choiceReplace, choiceCopy}, c) {
			return nil, invalidField("choices", "This choice does not exist: "+c)
		}
	}
	if n := len(p.warned) - len(p.Warnings); n > 0 {
		p.Warnings = append(p.Warnings, fmt.Sprintf("There are %d more warnings. Import fewer entries at a time to see them all", n))
	}
	p.Digest, err = p.digest(in.File, own)
	return p, err
}

// digest covers the file, what the person chose, and the setup here.
func (p *profilePlan) digest(file json.RawMessage, own []pathMap) (string, error) {
	var doc any
	if err := json.Unmarshal(file, &doc); err != nil {
		return "", err
	}
	choices := map[string]string{}
	for _, it := range p.Items {
		choices[it.Key] = it.Choice
	}
	b, err := json.Marshal([]any{doc, own, choices, p.st})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// planRoles returns the key here of each role of the file, and all roles after the import.
func (p *profilePlan) planRoles(f *profileFile) (keys map[string]string, after map[string]*role) {
	in, items := make([]profileRole, len(f.roles)), make([]*planItem, len(f.roles))
	keys, after = map[string]string{}, map[string]*role{}
	inFile, double := map[string]bool{}, map[int]bool{}
	for i, raw := range f.roles {
		it, x := p.item("role", i), &in[i]
		decodeEntry(it, raw, x)
		p.named(it, x.Name)
		it.origin = orOrigin(x.OriginID, "role", x.Key)
		if inFile[x.Key] {
			it.problem("The file holds this key twice")
			double[i] = true
		}
		inFile[x.Key] = true
		items[i] = it
	}
	names, nextKey := newNamer(true), map[string]int{}
	for _, l := range p.st.Roles {
		after[l.Key] = &l.role
		names.add(l.Name)
	}
	found := match(p, "role", items, p.st.Roles, func(l *localRole) uuid.UUID { return l.ID }, func(i int, l *localRole) (bool, bool) { return l.Key == in[i].Key, false })
	for i, it := range items {
		x := in[i].role
		x.Subagent = in[i].Subagent == nil || *in[i].Subagent
		fileKey := x.Key
		it.failed(x.check())
		l := &localRole{}
		if found[i] != nil {
			l = *found[i]
			it.Existing = &planTarget{l.ID.String(), l.Name, l.Builtin}
			x.Name = it.nameHere(x.Name, l.Name)
			x.Key = l.Key // agents and workflows here know it by this one
		}
		it.change("name", l.Name, x.Name)
		it.change("description", l.Description, x.Description)
		it.change("instructions", l.Instructions, x.Instructions)
		it.change("model", l.Model, x.Model)
		it.change("effort", l.Effort, x.Effort)
		it.change("read_only", l.ReadOnly, x.ReadOnly)
		it.change("subagent", l.Subagent, x.Subagent)
		it.change("tools", l.Tools, x.Tools)
		it.change("skills", l.Skills, x.Skills)
		p.decide(it, true, true)
		if it.Choice == choiceCopy {
			x.Name = names.free(it.Name, 80)
			base := keyNumber.ReplaceAllString(fileKey, "")
			base = base[:min(len(base), 34)]
			for n := max(2, nextKey[base]); ; n++ {
				if x.Key = fmt.Sprintf("%s-%d", base, n); after[x.Key] == nil && !inFile[x.Key] {
					nextKey[base] = n + 1
					break
				}
			}
		}
		if it.id != uuid.Nil && !double[i] {
			keys[fileKey] = x.Key
		}
		if !it.writes() {
			continue
		}
		it.savedAs(x.Name)
		x.ID = it.id
		after[x.Key] = &x
		it.save = func(ctx context.Context, tx pgx.Tx) error { return saveRole(ctx, tx, &x) }
		p.noted(it)
		p.marks(it, x)
		p.permit(it, "description", x.Description, "")
		p.permit(it, "instructions", x.Instructions, "")
		p.permit(it, "tools", first(strings.Join(x.Tools, "\n"), "All tools"), "")
		p.permit(it, "skills", strings.Join(x.Skills, "\n"), strings.Join(l.Skills, "\n"))
		p.permit(it, "edits_files", yesNo(!x.ReadOnly), "")
		p.permit(it, "subagent", yesNo(x.Subagent), "")
		p.permit(it, "model", x.Model, l.Model)
		p.permit(it, "effort", x.Effort, l.Effort)
	}
	return keys, after
}

func (p *profilePlan) noted(it *planItem) {
	if it.hidden {
		p.warn("%s: a text holds characters that cannot be seen, such as U+200B. Agents read them", it.label())
	}
	if it.note != "" {
		p.warn("%s %s", it.label(), it.note)
	}
}

// marks says when a text has lost a secret, so that it does not quietly replace a good one.
func (p *profilePlan) marks(it *planItem, v any) {
	if b, _ := json.Marshal(v); strings.Contains(string(b), "[REDACTED:") || strings.Contains(string(b), `"REDACTED"`) {
		p.warn("%s: a secret was hidden when the file was made. Put it in again after the import, or keep yours", it.label())
	}
}

func (it *planItem) label() string {
	return map[string]string{"role": "Role", "workflow": "Workflow", "workspace": "Workspace", "project": "Project", "settings": "Settings"}[it.Kind] + " " + it.Name
}

func (p *profilePlan) planWorkflows(f *profileFile, keys map[string]string, roles map[string]*role) []*planItem {
	in, items := make([]profileWorkflow, len(f.workflows)), make([]*planItem, len(f.workflows))
	inFile := map[string]bool{}
	for i, raw := range f.workflows {
		it, x := p.item("workflow", i), &in[i]
		decodeEntry(it, raw, x)
		p.named(it, x.Name)
		it.origin = orOrigin(x.OriginID, "workflow", x.Name)
		if inFile[it.Name] {
			it.problem("The file holds this name twice")
		}
		inFile[it.Name] = true
		items[i] = it
	}
	found := match(p, "workflow", items, p.st.Workflows, func(l *localWorkflow) uuid.UUID { return l.ID }, func(i int, l *localWorkflow) (bool, bool) {
		return l.Name == items[i].Name, strings.EqualFold(l.Name, items[i].Name)
	})
	names := newNamer(true)
	for _, l := range p.st.Workflows {
		names.add(l.Name)
	}
	for _, it := range items {
		names.add(it.Name)
	}
	for i, it := range items {
		x := in[i].workflowInput
		for j := range min(len(x.Stages), 20) { // more are refused below
			g := &x.Stages[j]
			if k, ok := keys[g.Role]; ok {
				g.Role = k
			} else if roles[g.Role] == nil && len(g.Role) < 100 {
				it.problem("Stage %d needs the role %s, which is neither here nor imported", j+1, g.Role)
			}
		}
		if len(it.Problems) == 0 {
			it.failed(x.check(roles))
		}
		l := &localWorkflow{}
		if found[i] != nil {
			l = *found[i]
			it.Existing = &planTarget{l.ID.String(), l.Name, l.Builtin}
			x.Name = it.nameHere(x.Name, l.Name)
			if x.Name != l.Name && slices.ContainsFunc(p.st.Workflows, func(o *localWorkflow) bool { return o.ID != l.ID && o.Name == x.Name }) {
				it.note = "keeps its name here, because another one has the new name"
				x.Name = l.Name
			}
		}
		it.change("name", l.Name, x.Name)
		it.change("description", l.Description, x.Description)
		it.change("stages", stageText(l.Stages), stageText(x.Stages))
		p.decide(it, !l.Builtin, true)
		if it.Choice == choiceCopy {
			x.Name = names.free(it.Name, 80)
		}
		if !it.writes() {
			continue
		}
		it.savedAs(x.Name)
		it.save = func(ctx context.Context, tx pgx.Tx) error { return saveWorkflow(ctx, tx, it.id, &x) }
		p.noted(it)
		p.marks(it, x)
		p.permit(it, "description", x.Description, l.Description)
		p.permit(it, "stages", stageList(x.Stages), "")
		for _, g := range x.Stages {
			if strings.TrimSpace(g.Instructions) != "" {
				p.Permissions = append(p.Permissions, planPermission{it.Key, "stage_instructions", &g.Name, g.Instructions})
			}
		}
	}
	return items
}

func stageText(l []stage) string {
	b, _ := json.MarshalIndent(l, "", "  ")
	return string(b)
}

// stageList says in words how a workflow goes. The instructions follow one by one.
func stageList(l []stage) string {
	var b strings.Builder
	for i, g := range l {
		after := "the stage before"
		if g.After != nil {
			after = first(strings.Join(g.After, ", "), "nothing")
		} else if i == 0 {
			after = "nothing"
		}
		fmt.Fprintf(&b, "%d. %s (%s)\n   Role: %s\n   Waits for: %s\n   Model: %s\n   Effort: %s\n   A person approves the result: %s\n   Its agent must say that it passes: %s\n",
			i+1, g.Name, g.Key, g.Role, after, first(g.Model, "that of the role"), first(g.Effort, "that of the role"), yesNo(g.Gate), yesNo(g.Verdict))
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// planPlaces plans the workspaces and projects. Both depend on the paths, and the paths that
// can be proposed depend on what is here already.
func (p *profilePlan) planPlaces(f *profileFile, own []pathMap, keys map[string]string, roles map[string]*role, workflows []*planItem) {
	ws, wsItems := make([]profileWorkspace, len(f.workspaces)), make([]*planItem, len(f.workspaces))
	byOrigin, inFile := map[uuid.UUID]int{}, map[string]bool{}
	for i, raw := range f.workspaces {
		it, x := p.item("workspace", i), &ws[i]
		decodeEntry(it, raw, x)
		p.named(it, x.Name)
		it.origin = orOrigin(x.OriginID, "workspace", x.Name)
		if k := strings.ToLower(it.Name); inFile[k] {
			it.problem("The file holds this name twice")
		} else {
			inFile[k] = true
		}
		if _, ok := byOrigin[*it.origin]; !ok {
			byOrigin[*it.origin] = i
		}
		x.Knowledge = p.sources(it, x.Knowledge, nil)
		wsItems[i] = it
	}
	wsHere := match(p, "workspace", wsItems, p.st.Workspaces, func(l *localWorkspace) uuid.UUID { return l.ID }, func(i int, l *localWorkspace) (bool, bool) {
		// Inbox is only ever itself.
		return false, *wsItems[i].origin != store.Inbox && l.ID != store.Inbox && strings.EqualFold(l.Name, wsItems[i].Name)
	})

	projects, items := make([]profileProject, len(f.projects)), make([]*planItem, len(f.projects))
	for i, raw := range f.projects {
		it, x := p.item("project", i), &projects[i]
		decodeEntry(it, raw, x)
		p.named(it, x.Name)
		it.origin = x.OriginID
		if it.origin == nil {
			it.origin = libraryOrigin("project", x.WorkspaceName+"\x00"+deref(x.WorkspaceID).String()+"\x00"+x.Name)
		}
		if strings.TrimSpace(x.Name) == "" {
			it.problem("name: This field is required")
		}
		if x.Root != nil && strings.TrimSpace(*x.Root) == "" {
			x.Root = nil
		}
		if x.Root != nil {
			if !isForeignAbs(*x.Root) || strings.ContainsAny(*x.Root, "\x00\r\n") || len(*x.Root) > 4000 {
				it.problem("root: The directory must be an absolute path")
				x.Root = nil
			} else {
				root := cleanPath(*x.Root)
				if climbs(root) {
					it.problem("root: The directory must be an absolute path")
				}
				x.Root = &root
			}
		}
		if len(x.RoleAgents) > 500 {
			it.problem("role_agents: There are too many")
			x.RoleAgents = nil
		}
		x.Knowledge = p.sources(it, x.Knowledge, x.Root)
		items[i] = it
	}
	// home is the workspace of a project as it is here now, before anything is chosen.
	home := func(x *profileProject) (item *planItem, here uuid.UUID) {
		if x.WorkspaceID != nil {
			if i, ok := byOrigin[*x.WorkspaceID]; ok {
				if wsHere[i] != nil {
					here = (*wsHere[i]).ID
				}
				return wsItems[i], here
			}
			here, _ = p.known("workspace", x.WorkspaceID, func(id uuid.UUID) bool {
				return slices.ContainsFunc(p.st.Workspaces, func(l *localWorkspace) bool { return l.ID == id })
			})
		}
		for _, l := range p.st.Workspaces {
			if here == uuid.Nil && x.WorkspaceName != "" && l.ID != store.Inbox && strings.EqualFold(l.Name, strings.TrimSpace(x.WorkspaceName)) {
				here = l.ID
			}
		}
		return nil, here
	}
	type place struct {
		item *planItem
		here uuid.UUID
	}
	homes := make([]place, len(items))
	for i := range items {
		homes[i].item, homes[i].here = home(&projects[i])
	}
	here := match(p, "project", items, p.st.Projects, func(l *project) uuid.UUID { return l.ID }, func(i int, l *project) (bool, bool) {
		at := homes[i].here
		return at == l.WorkspaceID && l.Name == items[i].Name, at == l.WorkspaceID && strings.EqualFold(l.Name, items[i].Name)
	})

	known := &proposals{m: map[string]*pathMap{}}
	propose := func(it *planItem, root *string, sources, local []knowledge) {
		if it.link != nil {
			for _, m := range it.link.Paths {
				if m.To != nil && (root == nil || pathKey(m.From) != pathKey(*root)) {
					known.add(m)
				}
			}
		}
		for _, k := range sources {
			// This very path is a source of the item here already.
			if isForeignAbs(k.Path) && slices.ContainsFunc(local, func(l knowledge) bool { return l.Path == k.Path }) && (root == nil || !isBelow(k.Path, *root)) &&
				(it.link == nil || !slices.ContainsFunc(it.link.Paths, func(m pathMap) bool { return pathKey(m.From) == pathKey(k.Path) })) {
				known.add(pathMap{From: k.Path, To: &k.Path})
			}
		}
	}
	for i, it := range items {
		if here[i] == nil {
			continue
		}
		l, x := *here[i], projects[i]
		if x.Root != nil && l.Root != nil {
			known.add(pathMap{*x.Root, l.Root, l.MachineID})
		}
		propose(it, x.Root, x.Knowledge, l.Knowledge)
	}
	for i, it := range wsItems {
		if wsHere[i] != nil {
			propose(it, nil, ws[i].Knowledge, (*wsHere[i]).Knowledge)
		}
	}
	p.maps = known.with(own)
	p.listPaths(f, ws, wsItems, projects, items)

	wsNames := newNamer(true)
	for _, l := range p.st.Workspaces {
		wsNames.add(l.Name)
	}
	for _, it := range wsItems {
		wsNames.add(it.Name)
	}
	for i, it := range wsItems {
		x := ws[i]
		lost, l := p.mapSources(it, x.Knowledge, nil, nil)
		input := &workspaceInput{Name: &x.Name, Description: &x.Description, Rules: &x.Rules, Knowledge: &l, Settings: &x.Settings}
		if len(it.Problems) == 0 {
			it.failed(input.check())
			it.failed(checkMode(deref(x.Settings.DefaultPermissionMode)))
		}
		inbox := *it.origin == store.Inbox
		o := &localWorkspace{}
		if wsHere[i] != nil {
			o = *wsHere[i]
			it.Existing = &planTarget{o.ID.String(), o.Name, o.ID == store.Inbox}
			x.Name = it.nameHere(x.Name, o.Name)
			if x.Name != o.Name && slices.ContainsFunc(p.st.Workspaces, func(w *localWorkspace) bool { return w.ID != o.ID && strings.EqualFold(w.Name, x.Name) }) {
				it.note = "keeps its name here, because another one has the new name"
				x.Name = o.Name
			}
		} else if slices.ContainsFunc(p.st.Workspaces, func(w *localWorkspace) bool { return strings.EqualFold(w.Name, it.Name) }) {
			it.problem("name: Another workspace has this name") // Inbox, which nothing else may become
		}
		it.change("name", o.Name, x.Name)
		it.change("description", o.Description, x.Description)
		it.change("rules", o.Rules, x.Rules)
		it.change("knowledge", orEmpty(o.Knowledge), *input.Knowledge)
		it.change("max_concurrent_executions", o.Settings.MaxConcurrentExecutions, x.Settings.MaxConcurrentExecutions)
		it.change("default_permission_mode", deref(o.Settings.DefaultPermissionMode), deref(x.Settings.DefaultPermissionMode))
		it.change("execution_enabled", runs(o.Settings), runs(x.Settings))
		p.decide(it, true, !inbox)
		if it.Choice == choiceCopy {
			x.Name = wsNames.free(it.Name, 100)
		}
		if !it.writes() {
			continue
		}
		it.savedAs(x.Name)
		it.save = func(ctx context.Context, tx pgx.Tx) error {
			if it.Choice == choiceReplace {
				return updateWorkspace(ctx, tx, it.id, input)
			}
			return insertWorkspace(ctx, tx, it.id, input)
		}
		p.lost(it, lost)
		p.noted(it)
		p.marks(it, input)
		p.permit(it, "description", x.Description, o.Description)
		p.permit(it, "rules", x.Rules, o.Rules)
		p.permit(it, "knowledge", *planText(*input.Knowledge), *planText(o.Knowledge))
		p.permit(it, "execution_enabled", yesNo(runs(x.Settings)), "")
		p.permit(it, "default_permission_mode", deref(x.Settings.DefaultPermissionMode), deref(o.Settings.DefaultPermissionMode))
		p.permit(it, "max_concurrent_executions", numberText(x.Settings.MaxConcurrentExecutions), numberText(o.Settings.MaxConcurrentExecutions))
	}

	type spot struct {
		ws   uuid.UUID
		name string
	}
	// used holds the names here and those that this import gives; uuid.Max stands for the latter.
	used, numbers := map[spot]uuid.UUID{}, map[spot]int{}
	for _, l := range p.st.Projects {
		used[spot{l.WorkspaceID, l.Name}] = l.ID
	}
	inFile = map[string]bool{}
	for _, it := range items {
		inFile[it.Name] = true
	}
	for i, it := range items {
		x := projects[i]
		item, at := homes[i].item, homes[i].here
		if item != nil {
			at = item.id
		}
		old := here[i]
		if old != nil && item != nil && item.Choice == choiceCopy {
			old, it.taken, it.link = nil, false, nil // the copy of the workspace gets projects of its own
		}
		if at == uuid.Nil && old != nil {
			at = (*old).WorkspaceID
		}
		if at == uuid.Nil {
			it.problem("Its workspace %s is neither here nor imported", first(strings.TrimSpace(shown(x.WorkspaceName)), "(unknown)"))
		}
		var root *string
		var machine *uuid.UUID
		if x.Root != nil {
			if to, m, ok := p.maps.apply(*x.Root); ok {
				root, machine = &to, m
			}
		}
		lost, sources := p.mapSources(it, x.Knowledge, x.Root, root)
		agents := map[string]string{}
		var strange []string
		for _, k := range slices.Sorted(maps.Keys(x.RoleAgents)) {
			to, ok := keys[k]
			if !ok {
				to = k
				if roles[k] == nil {
					strange = append(strange, k)
				}
			}
			agents[to] = x.RoleAgents[k]
		}
		flow, missing := p.workflowOf(x.Workflow, f, workflows)
		n := project{WorkspaceID: at, Name: x.Name, Description: x.Description, MachineID: machine, Root: root, Rules: x.Rules, Knowledge: sources, RoleAgents: agents,
			WorkflowID: flow, Model: x.Model, SubagentModel: x.SubagentModel}
		if len(it.Problems) == 0 {
			it.failed(n.check())
		}
		taken := func(s string, not uuid.UUID) bool {
			by, ok := used[spot{at, s}]
			return ok && by != not
		}
		o := &project{}
		if old != nil {
			o = *old
			it.Existing = &planTarget{o.ID.String(), o.Name, false}
			n.Name = it.nameHere(n.Name, o.Name)
			if !it.taken && taken(n.Name, o.ID) {
				if n.Name = o.Name; taken(n.Name, o.ID) {
					n.Name = freeName(it.Name, 120, 2, func(s string) bool { return taken(s, uuid.Nil) })
				}
				it.note = "gets the name " + n.Name + ", because another one has its name"
			}
		} else if at != uuid.Nil && len(it.Problems) == 0 && taken(n.Name, uuid.Nil) {
			it.problem("The file holds this name twice")
		}
		was, is := p.machineName(o.MachineID), p.machineName(n.MachineID)
		if was != nil && is != nil && *was == *is && *o.MachineID != *n.MachineID { // two machines of one name
			a, b := *was+" ("+o.MachineID.String()+")", *is+" ("+n.MachineID.String()+")"
			was, is = &a, &b
		}
		flowWas, flowIs := p.workflowName(o.WorkflowID, workflows), p.workflowName(n.WorkflowID, workflows)
		it.change("workspace", p.workspaceName(o.WorkspaceID, wsItems), p.workspaceName(at, wsItems))
		it.change("name", o.Name, n.Name)
		it.change("description", o.Description, n.Description)
		it.change("machine", was, is)
		it.change("root", o.Root, n.Root)
		it.change("rules", o.Rules, n.Rules)
		it.change("knowledge", orEmpty(o.Knowledge), n.Knowledge)
		it.change("role_agents", o.RoleAgents, n.RoleAgents)
		it.change("workflow", flowWas, flowIs)
		it.change("model", o.Model, n.Model)
		it.change("subagent_model", o.SubagentModel, n.SubagentModel)
		p.decide(it, true, true)
		if it.Choice == choiceCopy {
			base := spot{at, nameBase(it.Name, 120)}
			n.Name = freeName(it.Name, 120, max(2, numbers[base]), func(s string) bool { return taken(s, uuid.Nil) || inFile[s] })
			numbers[base], _ = strconv.Atoi(n.Name[len(base.name)+1:])
		}
		if !it.writes() {
			continue
		}
		used[spot{at, n.Name}] = uuid.Max
		it.savedAs(n.Name)
		n.ID = it.id
		it.save = func(ctx context.Context, tx pgx.Tx) error { return saveProject(ctx, tx, &n) }
		if x.Root != nil {
			if root == nil {
				p.warn("%s is imported without its folder %s, because no folder here stands for it", it.label(), *x.Root)
			} else {
				it.paths = append(it.paths, pathMap{*x.Root, root, machine})
			}
		}
		p.lost(it, lost)
		for _, m := range it.paths {
			if machine != nil && m.MachineID != nil && *m.MachineID != *machine {
				p.warn("%s: %s is on another machine than its folder, so its agents cannot read it", it.label(), *m.To)
			}
		}
		if missing != "" {
			p.warn("%s uses the workflow %s, which is neither here nor imported. It is imported without it", it.label(), missing)
		}
		if len(strange) > 0 {
			more := ""
			if n := len(strange) - 5; n > 0 {
				strange, more = strange[:5], fmt.Sprintf(" and %d more", n)
			}
			p.warn("%s names agents for roles that are neither here nor imported: %s%s", it.label(), strings.Join(strange, ", "), more)
		}
		p.noted(it)
		p.marks(it, n)
		p.permit(it, "root", deref(n.Root), deref(o.Root))
		p.permit(it, "description", n.Description, o.Description)
		p.permit(it, "rules", n.Rules, o.Rules)
		p.permit(it, "knowledge", *planText(n.Knowledge), *planText(o.Knowledge))
		p.permit(it, "role_agents", *planText(n.RoleAgents), *planText(o.RoleAgents))
		p.permit(it, "workflow", deref(flowIs), deref(flowWas))
		p.permit(it, "model", n.Model, o.Model)
		p.permit(it, "subagent_model", n.SubagentModel, o.SubagentModel)
	}
}

// shown keeps a name of the file out of a message when it is no name.
func shown(s string) string {
	if len(s) > 200 {
		return ""
	}
	return s
}

func runs(s workspaceSettings) bool { return s.ExecutionEnabled == nil || *s.ExecutionEnabled }

func checkMode(mode string) error {
	if !modeName.MatchString(mode) {
		return invalidField("default_permission_mode", "This permission mode is not valid")
	}
	return nil
}

// climbs finds a \.. that only becomes a way up when the path is moved to Windows.
func climbs(p string) bool {
	return slices.Contains(strings.Split(strings.ReplaceAll(p, `\`, "/"), "/"), "..")
}

func isBelow(p, dir string) bool { _, ok := below(p, dir); return ok }

// sources tidies the sources of the file, still with the paths of the other machine.
func (p *profilePlan) sources(it *planItem, l []knowledge, root *string) []knowledge {
	if len(l) > 50 {
		it.problem("knowledge: At most 50 sources")
		l = nil
	}
	out := make([]knowledge, 0, len(l))
	for i, k := range l {
		k.Path = strings.TrimSpace(k.Path)
		if k.Path == "" || strings.ContainsAny(k.Path, "\x00\r\n") || len(k.Path) > 4000 {
			it.problem("knowledge: Source %d is not valid", i+1)
			continue
		}
		if isForeignAbs(k.Path) {
			if k.Path = cleanPath(k.Path); climbs(k.Path) {
				it.problem("knowledge: Source %d is not valid", i+1)
				continue
			}
		} else {
			// Windows also takes ..\ as the way out.
			if q := path.Clean(strings.ReplaceAll(k.Path, `\`, "/")); q == ".." || strings.HasPrefix(q, "../") || root == nil {
				it.problem("knowledge: A source outside the project needs its full path")
				continue
			}
			k.Path = path.Clean(k.Path)
		}
		out = append(out, k)
	}
	return out
}

// mapSources gives the sources with the paths of this side. What has none is lost.
func (p *profilePlan) mapSources(it *planItem, l []knowledge, root, to *string) (lost []string, out []knowledge) {
	out = make([]knowledge, 0, len(l))
	for _, k := range l {
		if isForeignAbs(k.Path) {
			at, machine, ok := p.maps.apply(k.Path)
			if !ok {
				lost = append(lost, k.Path)
				continue
			}
			if root == nil || !isBelow(k.Path, *root) {
				it.paths = append(it.paths, pathMap{k.Path, &at, machine})
			}
			k.Path = at
		} else if to == nil {
			lost = append(lost, k.Path)
			continue
		} else if root != nil && isWindows(*root) && !isWindows(*to) {
			k.Path = strings.ReplaceAll(k.Path, `\`, "/")
		}
		out = append(out, k)
	}
	return lost, out
}

func (p *profilePlan) lost(it *planItem, l []string) {
	for _, s := range l {
		p.warn("%s: the source %s is left out, because no folder here stands for it", it.label(), s)
	}
}

// listPaths names each folder of the other machine once.
func (p *profilePlan) listPaths(f *profileFile, ws []profileWorkspace, wsItems []*planItem, projects []profileProject, items []*planItem) {
	byKey, users := map[string]*planPath{}, map[*planPath][]*planItem{}
	add := func(from, kind string, machine *string, it *planItem) {
		k := pathKey(from)
		x := byKey[k]
		if x == nil {
			x = &planPath{From: from, Kind: kind, Machine: machine, UsedBy: []string{}}
			if to, m, ok := p.maps.apply(from); ok {
				x.To, x.MachineID = &to, m
				if m != nil && p.machines[*m].Roots != nil {
					yes := inRoots(to, *p.machines[*m].Roots)
					x.Allowed = &yes
				}
			}
			byKey[k] = x
			p.Paths = append(p.Paths, x)
		} else if deref(x.Machine) != deref(machine) {
			x.Machine = nil // several machines have it
		}
		// The sources of one entry come together, so only the last one can be itself.
		if l := users[x]; len(l) == 0 || l[len(l)-1] != it {
			users[x] = append(l, it)
			if len(l) < maxUsedBy {
				x.UsedBy = append(x.UsedBy, it.label())
			}
		}
	}
	defer func() {
		for _, x := range p.Paths {
			if n := len(users[x]) - maxUsedBy; n > 0 {
				x.UsedBy = append(x.UsedBy, fmt.Sprintf("%d more", n))
			}
		}
	}()
	name := func(x *profileProject) *string {
		if n, ok := f.machines[deref(x.Machine)]; ok && x.Machine != nil {
			return &n
		}
		return nil
	}
	roots := map[string]bool{}
	for i := range projects {
		if x := &projects[i]; x.Root != nil {
			add(*x.Root, "root", name(x), items[i])
			roots[pathKey(*x.Root)] = true
		}
	}
	sources := func(l []knowledge, machine *string, it *planItem) {
		for _, k := range l {
			if !isForeignAbs(k.Path) {
				continue
			}
			if _, in := around(roots, k.Path); !in {
				add(k.Path, "knowledge", machine, it)
			}
		}
	}
	for i := range ws {
		sources(ws[i].Knowledge, nil, wsItems[i])
	}
	for i := range projects {
		sources(projects[i].Knowledge, name(&projects[i]), items[i])
	}
}

// workflowOf finds the workflow of a project after the import. missing names one that is not
// there.
func (p *profilePlan) workflowOf(ref *profileRef, f *profileFile, items []*planItem) (id *uuid.UUID, missing string) {
	if ref == nil {
		return nil, ""
	}
	for _, it := range items {
		if ref.OriginID != nil && *it.origin == *ref.OriginID || ref.OriginID == nil && it.Name == ref.Name {
			if it.id != uuid.Nil {
				return &it.id, ""
			}
			break
		}
	}
	x, _ := p.known("workflow", ref.OriginID, func(id uuid.UUID) bool {
		return slices.ContainsFunc(p.st.Workflows, func(l *localWorkflow) bool { return l.ID == id })
	})
	for _, l := range p.st.Workflows {
		if x == uuid.Nil && l.Name == ref.Name {
			x = l.ID
		}
	}
	if x == uuid.Nil {
		return nil, first(shown(ref.Name), "(unknown)")
	}
	return &x, ""
}

func (p *profilePlan) workflowName(id *uuid.UUID, items []*planItem) *string {
	if id == nil {
		return nil
	}
	for _, l := range p.st.Workflows {
		if l.ID == *id {
			return &l.Name
		}
	}
	return nameOf(*id, items)
}

func (p *profilePlan) workspaceName(id uuid.UUID, items []*planItem) *string {
	for _, l := range p.st.Workspaces {
		if l.ID == id {
			return &l.Name
		}
	}
	return nameOf(id, items)
}

func nameOf(id uuid.UUID, items []*planItem) *string {
	for _, it := range items {
		if it.id == id && it.writes() {
			n := first(deref(it.SavedAs), it.Name)
			return &n
		}
	}
	return nil
}

func (p *profilePlan) machineName(id *uuid.UUID) *string {
	if id == nil || p.machines[*id] == nil {
		return nil
	}
	return &p.machines[*id].Name
}

func (p *profilePlan) planSettings(f *profileFile) {
	if len(f.settings) == 0 {
		return
	}
	it := p.item("settings", 0)
	it.Name, it.Existing = "Settings", &planTarget{"settings", "Settings", true}
	var in profileSettings
	decodeEntry(it, f.settings[0], &in)
	old, n := p.st.Settings, p.st.Settings
	n.Notify = maps.Clone(old.Notify)
	for _, x := range []struct {
		field string
		from  *int
		to    *int
	}{{"max_concurrent_executions", in.MaxConcurrentExecutions, &n.MaxConcurrentExecutions}, {"approval_timeout_sec", in.ApprovalTimeoutSec, &n.ApprovalTimeoutSec}, {"stale_after_min", in.StaleAfterMin, &n.StaleAfterMin}} {
		if x.from != nil {
			it.change(x.field, x.to, x.from)
			*x.to = *x.from
		}
	}
	for k, v := range in.Notify {
		if _, ok := n.Notify[k]; ok { // a newer version may know more
			n.Notify[k] = v
		}
	}
	it.change("notify", old.Notify, n.Notify)
	it.failed(n.check())
	p.decide(it, true, false)
	if !it.writes() {
		return
	}
	it.save = func(ctx context.Context, tx pgx.Tx) error { return saveSettings(ctx, tx, &n) }
	p.permit(it, "max_concurrent_executions", strconv.Itoa(n.MaxConcurrentExecutions), "")
	p.permit(it, "approval_timeout_sec", strconv.Itoa(n.ApprovalTimeoutSec), "")
}

// --- the two calls ---

func (s *Server) previewProfile(w http.ResponseWriter, r *http.Request) error {
	var in profileInput
	if err := readJSON(r, maxProfile, &in); err != nil {
		return err
	}
	var p *profilePlan
	err := pgx.BeginTxFunc(r.Context(), s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		st, err := readProfileState(r.Context(), tx)
		if err != nil {
			return err
		}
		p, err = planProfile(&in, st)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, 200, p)
	return nil
}

// untangled runs a transaction again when PostgreSQL ended it because of a deadlock. Then
// nothing of it was kept.
func (s *Server) untangled(ctx context.Context, f func(pgx.Tx) error) error {
	for n := 1; ; n++ {
		err := pgx.BeginFunc(ctx, s.pool, f)
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != "40P01" {
			return err
		}
		if n == 3 {
			return conflict("The setup is being changed by others right now. Nothing was imported. Try again.")
		}
	}
}

func (s *Server) importProfile(w http.ResponseWriter, r *http.Request) error {
	if err := personGuard(r, "Only a person imports a profile. Use the app or an admin token."); err != nil {
		return err
	}
	var in profileInput
	if err := readJSON(r, maxProfile, &in); err != nil {
		return err
	}
	var results, done []map[string]any
	err := s.untangled(r.Context(), func(tx pgx.Tx) error {
		ctx := r.Context()
		results, done = []map[string]any{}, []map[string]any{}
		// Nobody may change the setup between the comparison and the last write. Reading goes on.
		if _, err := tx.Exec(ctx, `LOCK TABLE workspaces, agent_roles, workflows, projects, settings, profile_origins IN SHARE ROW EXCLUSIVE MODE`); err != nil {
			return err
		}
		st, err := readProfileState(ctx, tx)
		if err != nil {
			return err
		}
		p, err := planProfile(&in, st)
		if err != nil {
			return err
		}
		if p.Digest != in.Digest {
			return &apiError{Status: 409, Code: "changed", Message: "Something changed since the preview. Look at the new preview and import again."}
		}
		for _, it := range p.Items {
			state := "skipped"
			if it.save != nil {
				if err := it.save(ctx, tx); err != nil {
					return fmt.Errorf("%s: %w", it.Key, err)
				}
				state = map[bool]string{true: "replaced", false: "created"}[it.Choice == choiceReplace]
			} else if it.State == stateSame {
				state = "same"
			}
			var id *uuid.UUID
			if it.id != uuid.Nil {
				id = &it.id
			}
			x := map[string]any{"key": it.Key, "name": first(deref(it.SavedAs), it.Name), "choice": it.Choice, "id": id, "state": state}
			results = append(results, x)
			if it.save != nil {
				done = append(done, map[string]any{"kind": it.Kind, "name": x["name"], "id": id, "state": state})
			}
			if state == "skipped" || it.taken && it.save == nil || id == nil || it.origin == nil || *it.origin == *id {
				continue
			}
			if _, err := tx.Exec(ctx, `INSERT INTO profile_origins (kind, origin_id, local_id, name, paths) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (kind, origin_id) DO UPDATE SET local_id = excluded.local_id, name = excluded.name, paths = excluded.paths, imported_at = now()`, it.Kind, *it.origin, id, it.Name, orEmpty(it.paths)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.settings.mu.Lock()
	s.settings.v = nil // read again
	s.settings.mu.Unlock()
	who := who(r.Context())
	s.audit(r.Context(), who.Name+" ("+who.Role+")", "profile.import", "profile", "", map[string]any{"items": done, "digest": in.Digest})
	s.changed("factory", "projects", "workspaces", "repositories", "sessions", "tasks", "settings")
	s.hub.Wake("commands")
	writeJSON(w, 200, map[string]any{"results": results})
	return nil
}
