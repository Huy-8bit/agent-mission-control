// Package contracttest checks what every provider adapter must keep to.
package contracttest

import (
	"bytes"
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/event"
	"missioncontrol/providers/contracts"
)

// Suite describes an adapter under test.
type Suite struct {
	// New returns a fresh adapter without memory of earlier calls.
	New func(t *testing.T) contracts.Adapter
	Env contracts.Env
	// Hooks are hook inputs in the order they happened.
	Hooks []contracts.HookInput
	// Output is provider output of one run with Spec.
	Output [][]byte
	Spec   contracts.ExecSpec
	// Forbidden are texts in the inputs that must not appear in any event, such as
	// model reasoning and the content of files that were read.
	Forbidden []string
}

// Run runs all checks.
func Run(t *testing.T, s Suite) {
	t.Run("descriptor", func(t *testing.T) { t.Parallel(); s.descriptor(t) })
	t.Run("hooks", func(t *testing.T) { t.Parallel(); s.hooks(t) })
	t.Run("execution", func(t *testing.T) { t.Parallel(); s.execution(t) })
}

func (s Suite) descriptor(t *testing.T) {
	a := s.New(t)
	d := a.Descriptor()
	if d.ID == "" || d.Name == "" {
		t.Error("the descriptor needs an ID and a name")
	}
	for _, c := range contracts.AllCapabilities {
		info, ok := d.Capabilities[c]
		if !ok {
			t.Errorf("capability %s is not declared", c)
			continue
		}
		switch info.Level {
		case contracts.Full, contracts.Partial, contracts.Experimental, contracts.Unsupported:
		default:
			t.Errorf("capability %s has the unknown level %q", c, info.Level)
		}
		if info.Level != contracts.Full && info.Note == "" {
			t.Errorf("capability %s is %s and needs a note", c, info.Level)
		}
	}
	for c := range d.Capabilities {
		if !slices.Contains(contracts.AllCapabilities, c) {
			t.Errorf("capability %s does not exist", c)
		}
	}
	supported := func(c contracts.Capability) bool { return d.Capabilities[c].Level != contracts.Unsupported }
	if _, ok := a.(contracts.Executor); ok != supported(contracts.TaskExecution) {
		t.Error("task_execution does not match the implementation")
	}
	if _, ok := a.(contracts.Approver); ok != supported(contracts.ApprovalHandling) {
		t.Error("approval_handling does not match the implementation")
	}
	if _, ok := a.(contracts.HistoryImporter); ok != supported(contracts.HistoryImport) {
		t.Error("history_import does not match the implementation")
	}
	if _, ok := a.(contracts.PlanReporter); ok != supported(contracts.PlanUsageReporting) {
		t.Error("plan_usage does not match the implementation")
	}
	for _, m := range d.ExecutionModes {
		if regexp.MustCompile(`(?i)bypass|dangerous`).MatchString(m.ID) {
			t.Errorf("mode %s must not be offered", m.ID)
		}
		if m.Name == "" || m.Description == "" {
			t.Errorf("mode %s needs a name and a description", m.ID)
		}
	}
}

// Check validates events and returns their IDs in order.
func (s Suite) Check(t *testing.T, events []event.Event) []uuid.UUID {
	t.Helper()
	a := s.New(t).Descriptor()
	ids := make([]uuid.UUID, 0, len(events))
	for _, e := range events {
		if err := e.Validate(time.Now()); err != nil {
			t.Errorf("%s: %v", e.Type, err)
		}
		if e.Provider != a.ID || e.Simulated != a.Simulated || e.MachineID != s.Env.MachineID {
			t.Errorf("%s: wrong provider, machine or simulated flag", e.Type)
		}
		if e.SessionID != nil && e.AgentID == nil {
			t.Errorf("%s: agent_id is missing", e.Type)
		}
		if e.AgentID != nil && e.ParentAgentID != nil && *e.AgentID == *e.ParentAgentID {
			t.Errorf("%s: an agent is its own parent", e.Type)
		}
		b, err := json.Marshal(e)
		if err != nil {
			t.Error(err)
		}
		for _, f := range s.Forbidden {
			if strings.Contains(string(b), f) {
				t.Errorf("%s contains forbidden text %q", e.Type, f)
			}
		}
		ids = append(ids, e.EventID)
	}
	return ids
}

func (s Suite) hooks(t *testing.T) {
	play := func() []event.Event {
		a := s.New(t)
		h, ok := a.(contracts.HookNormalizer)
		if !ok {
			t.Skip("no hooks")
		}
		var out []event.Event
		for _, in := range s.Hooks {
			ev, err := h.NormalizeHook(context.Background(), s.Env, in)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, ev...)
		}
		return out
	}
	first := s.Check(t, play())
	if len(first) == 0 {
		t.Fatal("the hooks give no events")
	}
	if !slices.Equal(first, s.Check(t, play())) {
		t.Error("the same hooks give other event IDs the second time")
	}
	if h, ok := s.New(t).(contracts.HookNormalizer); ok {
		for _, body := range []string{"", "null", "[]", "{}", `{"session_id":1}`, `{"session_id":"x","hook_event_name":"Unknown"}`} {
			_, _ = h.NormalizeHook(context.Background(), s.Env, contracts.HookInput{ReceivedAt: time.Now(), Body: []byte(body)}) // must not panic
		}
	}
	if ap, ok := s.New(t).(contracts.Approver); ok {
		for _, st := range []string{"", event.ApprovalPending, event.ApprovalExpired, event.ApprovalExternal} {
			if out := ap.EncodeDecision(st, ""); len(out) > 0 {
				t.Errorf("status %q must give no output, not %s", st, out)
			}
		}
		yes, no := ap.EncodeDecision(event.ApprovalApproved, ""), ap.EncodeDecision(event.ApprovalRejected, "no")
		if len(yes) == 0 || len(no) == 0 || string(yes) == string(no) {
			t.Error("approve and reject must give different output")
		}
		if s.New(t).Descriptor().Capabilities[contracts.LivePermissionMode].Level != contracts.Unsupported {
			back := ap.EncodeDecision(event.ApprovalWithdrawn, "")
			if len(back) == 0 || string(back) == string(yes) || string(back) == string(ap.EncodeDecision(event.ApprovalRejected, "")) {
				t.Error("a request that was taken back needs an answer of its own")
			}
		}
	}
}

func (s Suite) execution(t *testing.T) {
	x, ok := s.New(t).(contracts.Executor)
	if !ok {
		t.Skip("no execution")
	}
	play := func() ([]event.Event, contracts.Outcome) {
		p, parser, err := s.New(t).(contracts.Executor).Prepare(context.Background(), s.Env, s.Spec, contracts.RunHooks{Command: []string{"/opt/amc", "hook", "x"}, Dir: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		if p.Path == "" || !bytes.Contains(p.Stdin, []byte(s.Spec.Prompt)) {
			t.Error("the prompt must go through stdin")
		}
		for _, a := range p.Args {
			if strings.Contains(a, s.Spec.Prompt) {
				t.Error("the prompt must not be an argument")
			}
			if strings.Contains(strings.ToLower(a), "bypass") || strings.Contains(a, "dangerously") || a == "--bare" {
				t.Errorf("forbidden argument %s", a)
			}
		}
		var out []event.Event
		for _, l := range s.Output {
			ev, err := parser.ParseLine(context.Background(), l)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, ev...)
		}
		if _, err := parser.ParseLine(context.Background(), []byte("not JSON")); err == nil {
			t.Error("a broken line must give an error")
		}
		s.modes(t, parser)
		return out, parser.Outcome()
	}
	ev, outcome := play()
	first := s.Check(t, ev)
	if !outcome.Reported {
		t.Error("the outcome is not reported")
	}
	ev, _ = play()
	if !slices.Equal(first, s.Check(t, ev)) {
		t.Error("the same output gives other event IDs the second time")
	}
	_ = x
}

// modes checks that a running agent takes exactly the modes of the descriptor.
func (s Suite) modes(t *testing.T, p contracts.RunParser) {
	t.Helper()
	d := s.New(t).Descriptor()
	sw, ok := p.(contracts.ModeSwitcher)
	if ok != (d.Capabilities[contracts.LivePermissionMode].Level != contracts.Unsupported) {
		t.Error("live_permission_mode does not match the implementation")
	}
	if !ok {
		return
	}
	for _, m := range d.ExecutionModes {
		b, err := sw.EncodeMode(contracts.ModeChange{ID: uuid.New(), Mode: m.ID})
		if err != nil || bytes.Count(b, []byte("\n")) != 1 || !bytes.HasSuffix(b, []byte("\n")) {
			t.Errorf("mode %s must be one line: %q %v", m.ID, b, err)
		}
	}
	for _, m := range []string{"", "bypassPermissions", "nonsense"} {
		if b, err := sw.EncodeMode(contracts.ModeChange{ID: uuid.New(), Mode: m}); err == nil {
			t.Errorf("mode %q is not offered, but gave %q", m, b)
		}
	}
	if r := sw.ModeResults(); len(r) != 0 {
		t.Errorf("the provider confirmed nothing, but there are results: %v", r)
	}
}
