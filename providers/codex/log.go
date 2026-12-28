package codex

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// tokens is a usage as Codex counts it: the input includes both cache counts.
type tokens struct {
	Input      int64 `json:"input_tokens"`
	Cached     int64 `json:"cached_input_tokens"`
	CacheWrite int64 `json:"cache_write_input_tokens"`
	Output     int64 `json:"output_tokens"`
}

func (t tokens) plus(o tokens) tokens {
	return tokens{t.Input + o.Input, t.Cached + o.Cached, t.CacheWrite + o.CacheWrite, t.Output + o.Output}
}

func (t tokens) minus(o tokens) tokens {
	return t.plus(tokens{-o.Input, -o.Cached, -o.CacheWrite, -o.Output})
}

func (t tokens) negative() bool { return min(t.Input, t.Cached, t.CacheWrite, t.Output) < 0 }

// turnSettings are the settings with which Codex really ran a turn.
type turnSettings struct {
	Approval string `json:"approval_policy"`
	Sandbox  struct {
		Type string `json:"type"`
	} `json:"sandbox_policy"` // of older versions
	Permissions *struct {
		Type       string `json:"type"`
		Network    string `json:"network"`
		FileSystem struct {
			Entries []struct {
				Access string `json:"access"`
			} `json:"entries"`
		} `json:"file_system"`
	} `json:"permission_profile"`
}

// breaks says how the settings are weaker than a managed run asks for, or "".
func (s turnSettings) breaks(mode string) string {
	if s.Approval != "never" {
		return "approval_policy is " + s.Approval
	}
	if t := s.Sandbox.Type; t != "" && t != modeRead && t != mode {
		return "the sandbox is " + t
	}
	p := s.Permissions
	if p == nil {
		return ""
	}
	if p.Type != "managed" {
		return "the sandbox is " + p.Type
	}
	if p.Network != "" && p.Network != "restricted" {
		return "the network is " + p.Network
	}
	for _, e := range p.FileSystem.Entries {
		if mode == modeRead && e.Access == "write" {
			return "the sandbox can write"
		}
	}
	return ""
}

// threadLog is what a managed run needs from the session log of its thread. nil: not found.
type threadLog struct {
	usage    *tokens       // the last total of the thread
	settings *turnSettings // of the last turn
}

const logTail = 4 << 20

// readLog reads the newest session log of a thread. The thread ID must be a UUID.
func (a *Adapter) readLog(thread string) (out threadLog) {
	var best string
	var at time.Time
	for _, dir := range []string{"sessions/*/*/*", "archived_sessions"} {
		found, _ := filepath.Glob(filepath.Join(literal(a.configDir), filepath.FromSlash(dir), "rollout-*-"+thread+".jsonl"))
		for _, p := range found {
			if st, err := os.Lstat(p); err == nil && st.Mode().IsRegular() && (best == "" || st.ModTime().After(at)) {
				best, at = p, st.ModTime()
			}
		}
	}
	if best == "" {
		return out
	}
	f, err := os.Open(best)
	if err != nil {
		return out
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > logTail {
		if _, err := f.Seek(-logTail, io.SeekEnd); err == nil {
			if out = scanLog(f); out.usage != nil && out.settings != nil {
				return out // nearly always
			}
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return threadLog{}
		}
	}
	return scanLog(f)
}

// literal keeps the characters of a directory from being a pattern.
func literal(dir string) string {
	if filepath.Separator == '\\' {
		return dir // Windows has no escapes in patterns
	}
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(dir)
}

// scanLog decodes only the two kinds of lines that it needs. A line that is still being
// written is left out.
func scanLog(src io.Reader) (out threadLog) {
	r := bufio.NewReaderSize(src, 256<<10)
	for {
		b, err := r.ReadBytes('\n')
		if err != nil {
			if !errors.Is(err, io.EOF) {
				return threadLog{}
			}
			return out
		}
		head := b[:min(len(b), 300)]
		if !bytes.Contains(head, []byte(`"token_count"`)) && !bytes.Contains(head, []byte(`"turn_context"`)) {
			continue
		}
		var l struct {
			Type    string          `json:"type"`
			Payload json.RawMessage `json:"payload"`
		}
		if json.Unmarshal(b, &l) != nil {
			continue
		}
		switch l.Type {
		case "turn_context":
			var s turnSettings
			if json.Unmarshal(l.Payload, &s) == nil {
				out.settings = &s
			}
		case "event_msg":
			var m struct {
				Type string `json:"type"`
				Info *struct {
					Total *tokens `json:"total_token_usage"`
				} `json:"info"`
			}
			if json.Unmarshal(l.Payload, &m) == nil && m.Type == "token_count" && m.Info != nil && m.Info.Total != nil {
				out.usage = m.Info.Total
			}
		}
	}
}
