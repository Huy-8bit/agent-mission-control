// Package redact removes secrets from events, shortens long text and applies the
// capture level. It runs before anything is written to disk.
package redact

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"missioncontrol/internal/event"
)

// Limits of the stored text, in bytes.
const (
	MaxCommand = 4 << 10
	MaxOutput  = 16 << 10
	MaxMessage = 16 << 10
	// MaxResult is for the result of a run. Only an isolated run uses all of it.
	MaxResult = 64 << 10
	MaxPatch  = 32 << 10
	MaxField  = 4 << 10
	// MaxAsked is for a text in a request for approval. The person has to see all of what they
	// allow, and the server compares it with what is done. It is maxInput, so nothing is lost before.
	MaxAsked   = 64 << 10
	MaxContent = 200 << 10
	maxSummary = 300
	// maxInput bounds the text the patterns run on. It is larger than every limit
	// except the one of artifacts, so a secret cut in two is always cut off later.
	maxInput = 64 << 10
)

const Metadata = "metadata"

type pattern struct {
	kind string
	re   *regexp.Regexp
	repl string   // put before the mark
	need []string // lower-case texts; without one of them the pattern cannot match
}

// names are the parts that make a name look secret. Everything before them may stay.
var names = []string{"passw", "passphrase", "pwd", "secret", "token", "key", "credential"}

const secretName = `(?:passw(?:or)?d|passphrase|pwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|credentials?|auth[_-]?key)[\w.-]*`

// The order matters: exact forms first, NAME=value last.
var builtin = []pattern{
	{"private-key", regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----[\s\S]*?(?:-----END [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----|\z)`), "", []string{"private key"}},
	{"aws-key", regexp.MustCompile(`\b(?:AKIA|ASIA|AROA|AIDA)[A-Z0-9]{16}\b`), "", []string{"akia", "asia", "aroa", "aida"}},
	{"github-token", regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{30,})`), "", []string{"ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_"}},
	{"gitlab-token", regexp.MustCompile(`\bgl(?:pat|dt|rt|cbt|ptt|ft|soat)-[A-Za-z0-9_-]{16,}`), "", []string{"glpat-", "gldt-", "glrt-", "glcbt-", "glptt-", "glft-", "glsoat-"}},
	{"slack-token", regexp.MustCompile(`\bxox[abeoprs]-[A-Za-z0-9-]{10,}|https://hooks\.slack\.com/services/[A-Za-z0-9/]+`), "", []string{"xox", "hooks.slack.com"}},
	{"google-key", regexp.MustCompile(`\bAIza[A-Za-z0-9_-]{35}|\bya29\.[A-Za-z0-9_-]{20,}`), "", []string{"aiza", "ya29."}},
	{"api-key", regexp.MustCompile(`\b(?:sk|pk|rk)[-_](?:ant|proj|live|test|svcacct|admin|or)?[-_A-Za-z0-9]{20,}`), "", []string{"sk-", "sk_", "pk-", "pk_", "rk-", "rk_"}},
	{"npm-token", regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}\b`), "", []string{"npm_"}},
	{"mission-control-token", regexp.MustCompile(`\bamc_[A-Za-z0-9_-]{20,}`), "", []string{"amc_"}},
	{"jwt", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]*`), "", []string{"eyj"}},
	{"auth-header", regexp.MustCompile(`(?i)\b((?:proxy-)?authorization["']?\s*[:=]\s*["']?(?:(?:bearer|basic|token|digest|apikey)\s+)?)[^\s"',;\[]{7,}`), "${1}", []string{"authorization"}},
	{"bearer", regexp.MustCompile(`(?i)\b(bearer\s+)[A-Za-z0-9._~+/=-]{16,}`), "${1}", []string{"bearer"}},
	{"cookie", regexp.MustCompile(`(?i)\b((?:set-)?cookie["']?\s*:\s*["']?)[^\r\n"'\[]{8,}`), "${1}", []string{"cookie"}},
	{"url-credentials", regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]{1,30}://)[^\s/@:"'<>]*:[^\s/@"'<>]+@`), "${1}", []string{"://"}},
	{"url-credentials", regexp.MustCompile(`(?i)\b(https?://)[^\s/@:"'<>]{8,}@`), "${1}", []string{"://"}},
	{"secret", regexp.MustCompile(`(?i)(` + secretName + `["']\s*:\s*")(?:[^"\\\[]|\\.)(?:[^"\\]|\\.)*`), "${1}", names},
	{"secret", regexp.MustCompile(`(?i)(` + secretName + `["']\s*:\s*')[^'\[][^']*`), "${1}", names},
	{"secret", regexp.MustCompile(`(?i)(` + secretName + `\s*=\s*)(?:"[^"\n]+"|'[^'\n]+'|[^\s"'\[&;,)]+)`), "${1}", names},
	{"secret", regexp.MustCompile(`(?i)(--[\w-]*` + secretName + `\s+)(?:"[^"\n]+"|'[^'\n]+'|[^\s"'\[-][^\s"']*)`), "${1}", names},
	{"secret", regexp.MustCompile(`(?im)(^\s*[\w.-]*` + secretName + `:\s+)[^\s"'\[{|>][^\s]{5,}\s*$`), "${1}", names},
}

var secretKey = regexp.MustCompile(`(?i)^[\w.-]*` + secretName + `$`)

// notSecret are names that look like secrets and are counters or references.
var notSecret = regexp.MustCompile(`(?i)(?:_|^)tokens$|^max_?tokens|token_?(?:count|limit|type|usage)|_tokens_|tokens?_details|_path$|_file$`)

// Redactor is safe for concurrent use.
type Redactor struct {
	capture string
	extra   []pattern

	mu     sync.RWMutex
	hidden []string // exact secrets and their usual encodings, the longest first
}

// minHidden keeps a very short secret from blanking out ordinary text.
const minHidden = 4

// Hide replaces these exact values from now on, also when they are encoded. They stay
// hidden after a change, because an old value may still be in use.
func (r *Redactor) Hide(values ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	list := slices.Clone(r.hidden)
	for _, v := range values {
		if v = strings.TrimSpace(v); len(v) < minHidden {
			continue
		}
		quoted, _ := encode(v)
		html, _ := json.Marshal(v)
		list = append(list, v, string(quoted[1:len(quoted)-1]), string(html[1:len(html)-1]), url.QueryEscape(v), url.PathEscape(v),
			strings.TrimRight(base64.StdEncoding.EncodeToString([]byte(v)), "="), strings.TrimRight(base64.URLEncoding.EncodeToString([]byte(v)), "="))
	}
	slices.SortFunc(list, func(a, b string) int { return cmp.Or(len(b)-len(a), strings.Compare(a, b)) })
	r.hidden = slices.Compact(list)
}

func (r *Redactor) hide(s string) string {
	r.mu.RLock()
	list := r.hidden // never changed in place
	r.mu.RUnlock()
	for _, v := range list {
		s = strings.ReplaceAll(s, v, "[REDACTED:plugin-secret]")
	}
	return s
}

// New compiles the user's own patterns.
func New(capture string, userPatterns []string) (*Redactor, error) {
	r := &Redactor{capture: capture}
	for _, p := range userPatterns {
		re, err := regexp.Compile(p)
		if err != nil {
			return nil, fmt.Errorf("redact_patterns: %w", err)
		}
		if re.MatchString("") {
			return nil, fmt.Errorf("redact_patterns: %q matches the empty string", p)
		}
		r.extra = append(r.extra, pattern{kind: "custom", re: re})
	}
	return r, nil
}

// Text replaces the secrets in a string.
func (r *Redactor) Text(s string) string {
	if s == "" {
		return s
	}
	s = r.hide(s)
	low := strings.ToLower(s)
	for _, set := range [][]pattern{r.extra, builtin} {
		for _, p := range set {
			if p.need != nil && !slices.ContainsFunc(p.need, func(n string) bool { return strings.Contains(low, n) }) {
				continue
			}
			s = p.re.ReplaceAllString(s, p.repl+"[REDACTED:"+p.kind+"]")
		}
	}
	return s
}

// Match is a place that a built-in pattern takes for a secret.
type Match struct {
	Kind       string
	Start, End int
	Name       string // what stands before the value, such as "password="
	Value      string // never show it
}

// Find lists what the built-in patterns match, for callers that decide themselves.
func Find(s string) (out []Match) {
	low := strings.ToLower(s)
	for _, p := range builtin {
		if p.need != nil && !slices.ContainsFunc(p.need, func(n string) bool { return strings.Contains(low, n) }) {
			continue
		}
		for _, m := range p.re.FindAllStringSubmatchIndex(s, -1) {
			x := Match{Kind: p.kind, Start: m[0], End: m[1], Value: s[m[0]:m[1]]}
			if p.repl != "" {
				x.Name, x.Value = s[m[2]:m[3]], s[m[3]:m[1]]
			}
			out = append(out, x)
		}
	}
	return out
}

// Hints are lower-case texts. Find has no match in a text without any of them.
func Hints() (out []string) {
	for _, p := range builtin {
		out = append(out, p.need...)
	}
	return out
}

// HasCustom says whether the person has patterns of their own.
func (r *Redactor) HasCustom() bool { return len(r.extra) > 0 }

// Custom finds the first match of the person's own patterns, or -1.
func (r *Redactor) Custom(s string) int {
	first := -1
	for _, p := range r.extra {
		if m := p.re.FindStringIndex(s); m != nil && (first < 0 || m[0] < first) {
			first = m[0]
		}
	}
	return first
}

// value redacts every string in a decoded JSON value.
func (r *Redactor) value(v any) any {
	switch x := v.(type) {
	case string:
		return r.Text(Cut(x, MaxContent+maxInput))
	case []any:
		for i := range x {
			x[i] = r.value(x[i])
		}
	case map[string]any:
		for k, y := range x {
			if s, ok := y.(string); ok && s != "" && secretKey.MatchString(k) && !notSecret.MatchString(k) {
				x[k] = "[REDACTED:secret]"
				continue
			}
			nk := r.Text(k)
			if nk != k {
				delete(x, k)
			}
			x[nk] = r.value(y)
		}
	}
	return v
}

// Event cleans an event in place: secrets, capture level, limits and total size.
func (r *Redactor) Event(e *event.Event) error {
	if r.capture == Metadata {
		if err := strip(e); err != nil {
			return err
		}
		e.Raw = nil
	}
	e.Summary = Cut(r.Text(Cut(e.Summary, maxInput)), maxSummary)
	for _, p := range []*json.RawMessage{&e.Payload, &e.Raw} {
		if len(*p) == 0 {
			continue
		}
		v, err := decode(*p)
		if err != nil {
			return err
		}
		v = r.value(v)
		if p == &e.Payload {
			if m, ok := v.(map[string]any); ok {
				limit(e.Type, m)
			}
		}
		if *p, err = encode(v); err != nil {
			return err
		}
	}
	return shrink(e)
}

func decode(b []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, fmt.Errorf("payload: %w", err)
	}
	return v, nil
}

func encode(v any) (json.RawMessage, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSpace(b.Bytes()), nil
}

// limit shortens the known long fields and sets "truncated" where the type has it.
func limit(t event.Type, m map[string]any) {
	cut := func(m map[string]any, key string, n int) bool {
		s, ok := m[key].(string)
		if !ok || len(s) <= n {
			return false
		}
		m[key] = Cut(s, n)
		return true
	}
	switch t {
	case event.MessageUser, event.MessageAssistant:
		if cut(m, "text", MaxMessage) {
			m["truncated"] = true
		}
	case event.ArtifactCreated:
		if cut(m, "content", MaxContent) {
			m["truncated"] = true
		}
	case event.FileModified, event.FileRead:
		cut(m, "patch", MaxPatch)
	case event.ToolStarted, event.ToolCompleted, event.ToolFailed, event.CommandStarted, event.CommandCompleted:
		if c, ok := m["command"].(map[string]any); ok {
			cut(c, "command", MaxCommand)
		}
		if cut(m, "output_excerpt", MaxOutput) {
			m["truncated"] = true
		}
	}
	result := MaxMessage
	if t == event.ExecutionUpdated {
		result = MaxResult
	}
	long := map[string]int{"text": MaxMessage, "content": MaxContent, "patch": MaxPatch, "output_excerpt": MaxOutput, "result": result, "description": MaxMessage}
	if t == event.ApprovalRequested {
		long["input"] = MaxAsked
	}
	for k, v := range m {
		n, ok := long[k]
		if !ok {
			n = MaxField
		}
		m[k] = cutAll(v, n, 0)
	}
}

func cutAll(v any, n, depth int) any {
	switch x := v.(type) {
	case string:
		return Cut(x, n)
	case []any:
		if len(x) > 200 {
			x = x[:200]
		}
		if depth > 12 {
			return nil
		}
		for i := range x {
			x[i] = cutAll(x[i], n, depth+1)
		}
		return x
	case map[string]any:
		if depth > 12 {
			return nil
		}
		for k, y := range x {
			x[k] = cutAll(y, n, depth+1)
		}
	}
	return v
}

// shrink makes sure that the encoded event is below the limit of the server.
func shrink(e *event.Event) error {
	const room = event.MaxSize - 4<<10
	size := func() int {
		b, err := json.Marshal(e)
		if err != nil {
			return 0
		}
		return len(b)
	}
	if size() <= room {
		return nil
	}
	e.Raw = nil
	for n := 128 << 10; size() > room; n /= 2 {
		if n < 64 {
			e.Payload = nil
			return nil
		}
		v, err := decode(e.Payload)
		if err != nil {
			return err
		}
		v = cutAll(v, n, 0)
		if m, ok := v.(map[string]any); ok {
			switch e.Type {
			case event.MessageUser, event.MessageAssistant, event.ArtifactCreated,
				event.ToolStarted, event.ToolCompleted, event.ToolFailed:
				m["truncated"] = true
			}
		}
		if e.Payload, err = encode(v); err != nil {
			return err
		}
	}
	return nil
}

// Cut shortens s to at most n bytes without breaking a character, and marks the cut.
func Cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	const mark = "…"
	n -= len(mark)
	if n <= 0 {
		return ""
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + mark
}

// FirstWord returns the program name of a command line, without its arguments.
func FirstWord(cmd string) string {
	for _, f := range strings.Fields(cmd) {
		if name, _, ok := strings.Cut(f, "="); ok && !strings.ContainsAny(name, `/"'$`) {
			continue // VAR=value before the program
		}
		return Cut(f, 100)
	}
	return ""
}

// strip removes content and keeps facts, for the capture level "metadata".
func strip(e *event.Event) error {
	set := func(p any, summary string) error {
		e.Summary = summary
		b, err := json.Marshal(p)
		e.Payload = b
		return err
	}
	switch e.Type {
	case event.MessageUser, event.MessageAssistant:
		var p event.Message
		if err := e.DecodePayload(&p); err != nil {
			return err
		}
		p.Truncated = p.Truncated || p.Text != ""
		p.Text = ""
		return set(p, "Message (content not captured)")
	case event.ToolStarted, event.ToolCompleted, event.ToolFailed, event.CommandStarted, event.CommandCompleted:
		var p event.Tool
		if err := e.DecodePayload(&p); err != nil {
			return err
		}
		p.Input, p.InputSummary, p.OutputExcerpt, p.Error = nil, "", "", ""
		if p.Command != nil {
			p.Command.Command = FirstWord(p.Command.Command)
		}
		return set(p, p.Name)
	case event.FileRead, event.FileModified:
		var p event.File
		if err := e.DecodePayload(&p); err != nil {
			return err
		}
		p.Patch = ""
		return set(p, p.Change+" "+p.Path)
	case event.AgentStarted, event.AgentUpdated, event.AgentCompleted, event.AgentFailed:
		var p event.Agent
		if err := e.DecodePayload(&p); err != nil {
			return err
		}
		p.Name, p.Description, p.Result, p.Error, p.Activity = "", "", "", "", ""
		return set(p, "")
	case event.ApprovalRequested:
		var p event.ApprovalRequest
		if err := e.DecodePayload(&p); err != nil {
			return err
		}
		p.Input, p.Reason, p.Action = nil, "", p.ToolName
		return set(p, "Approval requested: "+p.ToolName)
	case event.ApprovalResolved:
		e.Summary = ""
	case event.ArtifactCreated:
		var p event.Artifact
		if err := e.DecodePayload(&p); err != nil {
			return err
		}
		p.Truncated = p.Truncated || p.Content != ""
		p.Content = ""
		return set(p, p.Title)
	case event.ExecutionUpdated:
		var p event.Execution
		if err := e.DecodePayload(&p); err != nil {
			return err
		}
		p.Result, p.Error = "", ""
		return set(p, "Run "+strings.ToLower(p.Status))
	case event.TaskCreated, event.TaskStarted, event.TaskUpdated, event.TaskCompleted, event.TaskFailed:
		var p event.Task
		if err := e.DecodePayload(&p); err != nil {
			return err
		}
		p.Title, p.Description, p.Result, p.Error, p.ProgressNote, p.Reason = "", "", "", "", "", ""
		return set(p, "")
	case event.NotificationRaised:
		var p event.Notification
		if err := e.DecodePayload(&p); err != nil {
			return err
		}
		p.Title, p.Body = "", ""
		return set(p, "")
	case event.SessionStarted, event.SessionUpdated, event.SessionEnded:
		var p event.Session
		if err := e.DecodePayload(&p); err != nil {
			return err
		}
		p.Title = ""
		return set(p, "")
	}
	return nil
}
