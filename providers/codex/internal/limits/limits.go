// Package limits asks the installed Codex program for the limits of the account's plan.
package limits

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"missioncontrol/providers/contracts"
)

// method is documented for "codex app-server". It reads the account and needs no thread
// and no model.
const method = "account/rateLimits/read"

// The handshake and the one question, each message on one line.
const (
	hello    = `{"method":"initialize","id":1,"params":{"clientInfo":{"name":"agent-mission-control","version":"1"}}}` + "\n"
	question = `{"method":"initialized"}` + "\n" + `{"method":"` + method + `","id":2}` + "\n"
)

const (
	maxOutput = 4 << 20
	maxLine   = 1 << 20
)

var timeout = 20 * time.Second

// Read runs program as an app server and asks it for the limits. The login stays inside
// that program. reason is one of the Plan reasons of contracts; nothing that the program
// prints gets out another way.
func Read(ctx context.Context, program string, env []string) (limits []contracts.PlanLimit, reason string) {
	dir, err := os.MkdirTemp("", "amc-codex-limits-") // no project, so no project instructions
	if err != nil {
		return nil, contracts.PlanFailed
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.Command(program, "app-server")
	cmd.Dir, cmd.Env, cmd.WaitDelay = dir, env, time.Second
	ownGroup(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, contracts.PlanFailed
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, contracts.PlanFailed
	}
	if err := cmd.Start(); err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, exec.ErrNotFound) {
			return nil, contracts.PlanNotInstalled
		}
		return nil, contracts.PlanFailed
	}
	killed := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(killed)
		killTree(cmd)
		_ = stdout.Close() // ends a read that waits, also when a child still holds the pipe
	})
	defer func() {
		// The tree is ended before Wait, so its process ID is still ours.
		if stop() {
			killTree(cmd)
		} else {
			<-killed
		}
		_ = cmd.Wait()
	}()
	return converse(stdin, stdout)
}

type message struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func converse(in io.Writer, out io.Reader) ([]contracts.PlanLimit, string) {
	if _, err := io.WriteString(in, hello); err != nil {
		return nil, contracts.PlanFailed
	}
	sc := bufio.NewScanner(io.LimitReader(out, maxOutput))
	sc.Buffer(nil, maxLine)
	initialized := false
	for sc.Scan() {
		var m message
		// A line with a method is a notification or a request of the server, not an answer.
		if json.Unmarshal(sc.Bytes(), &m) != nil || m.Method != "" {
			continue
		}
		switch id := string(m.ID); {
		case id == "1" && !initialized:
			if m.Error != nil {
				return nil, contracts.PlanFailed
			}
			initialized = true
			if _, err := io.WriteString(in, question); err != nil {
				return nil, contracts.PlanFailed
			}
		case id == "2" && initialized:
			if m.Error != nil {
				// JSON-RPC has -32601 for this. Codex answers that it does not know the variant.
				if m.Error.Code == -32601 || strings.Contains(m.Error.Message, "unknown variant `"+method+"`") {
					return nil, contracts.PlanOldVersion
				}
				return nil, contracts.PlanFailed
			}
			return parse(m.Result)
		}
	}
	return nil, contracts.PlanFailed
}

type window struct {
	UsedPercent *float64 `json:"usedPercent"`
	Minutes     *int64   `json:"windowDurationMins"`
	ResetsAt    *int64   `json:"resetsAt"` // Unix seconds
}

type snapshot struct {
	ID        string  `json:"limitId"`
	Name      string  `json:"limitName"`
	Primary   *window `json:"primary"`
	Secondary *window `json:"secondary"`
}

// mainLimit is the ID of the limit of Codex itself. Others are for one model or feature.
const mainLimit = "codex"

func parse(result []byte) ([]contracts.PlanLimit, string) {
	var r struct {
		One  *snapshot            `json:"rateLimits"`
		ByID map[string]*snapshot `json:"rateLimitsByLimitId"`
	}
	if json.Unmarshal(result, &r) != nil {
		return nil, contracts.PlanFailed
	}
	var limits []contracts.PlanLimit
	switch {
	case len(r.ByID) > 0:
		ids := slices.Sorted(maps.Keys(r.ByID))
		// The main limit comes first: a reader takes the first session and week.
		if i := slices.Index(ids, mainLimit); i > 0 {
			ids = slices.Insert(slices.Delete(ids, i, i+1), 0, mainLimit)
		}
		for _, id := range ids {
			if s := r.ByID[id]; s != nil {
				limits = append(limits, convert(s, id, id == mainLimit)...)
			}
		}
	case r.One != nil:
		limits = convert(r.One, mainLimit, r.One.ID == "" || r.One.ID == mainLimit)
	}
	if len(limits) == 0 {
		return nil, contracts.PlanNoLimits
	}
	return limits, ""
}

// convert gives the windows of one limit, the shortest first. Only the main limit is a
// session or a week: those kinds have no scope, so another limit would pass for it.
func convert(s *snapshot, id string, main bool) (limits []contracts.PlanLimit) {
	var windows []*window
	for _, w := range []*window{s.Primary, s.Secondary} {
		if w != nil {
			windows = append(windows, w)
		}
	}
	slices.SortStableFunc(windows, func(a, b *window) int { return int(a.minutes() - b.minutes()) })
	name := s.Name
	if name == "" {
		name = s.ID
	}
	if name == "" {
		name = id
	}
	for _, w := range windows {
		p := contracts.PlanLimit{Kind: "other", Scope: name, UsedPercent: w.UsedPercent}
		switch m := w.minutes(); {
		case main && m == 300:
			p.Kind, p.Scope = "session", ""
		case main && m == 10080:
			p.Kind, p.Scope = "weekly", ""
		case m > 0:
			p.Scope += " (" + span(m) + ")"
		}
		if w.ResetsAt != nil && *w.ResetsAt > 0 {
			t := time.Unix(*w.ResetsAt, 0).UTC()
			p.ResetsAt = &t
		}
		limits = append(limits, p)
	}
	return limits
}

// minutes is 0 when the length of the window is not known.
func (w *window) minutes() int64 {
	if w.Minutes == nil {
		return 0
	}
	return *w.Minutes
}

func span(minutes int64) string {
	switch {
	case minutes%1440 == 0:
		return strconv.FormatInt(minutes/1440, 10) + " d"
	case minutes%60 == 0:
		return strconv.FormatInt(minutes/60, 10) + " h"
	}
	return strconv.FormatInt(minutes, 10) + " min"
}
