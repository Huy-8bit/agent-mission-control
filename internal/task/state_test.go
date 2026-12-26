package task

import (
	"testing"

	"missioncontrol/internal/event"
)

func TestTransitions(t *testing.T) {
	for _, s := range All {
		if !Valid(s) || CanTransition(s, s) {
			t.Errorf("%s: valid %v, to itself %v", s, Valid(s), CanTransition(s, s))
		}
		if len(transitions[s]) == 0 {
			t.Errorf("%s has no way out", s)
		}
		for _, to := range UserTransitions(s) {
			if !CanTransition(s, to) {
				t.Errorf("a person may go %s -> %s, which is not a transition", s, to)
			}
		}
	}
	for _, c := range []struct {
		from, to Status
		any, usr bool
	}{
		{Draft, Failed, false, false},
		{Draft, Completed, true, true},
		{Running, Completed, true, true},
		{Running, Queued, true, false}, // queueing is done by "run"
		{Completed, Failed, false, false},
		{Completed, Running, true, true},
		{Cancelled, Completed, false, false},
		{Interrupted, Unknown, true, false},
		{Unknown, Completed, true, true},
	} {
		if CanTransition(c.from, c.to) != c.any || UserCanSet(c.from, c.to) != c.usr {
			t.Errorf("%s -> %s: any %v, user %v", c.from, c.to, !c.any, !c.usr)
		}
	}
	if Valid("DONE") || CanTransition("DONE", Running) {
		t.Error("an unknown status is accepted")
	}
}

// The rule that matters most: only a reported success with consent completes a task.
func TestDerivedStatusNeverCompletesWithoutEvidence(t *testing.T) {
	sessions := []string{event.SessionActive, event.SessionIdle, event.SessionWaiting, event.SessionEndedSt, event.SessionStale, "", "NEW"}
	for _, s := range sessions {
		for _, main := range []string{event.StatusCompleted, event.StatusUnknown, event.StatusRunning, ""} {
			d := FromSession(SessionFacts{Status: s, MainAgentStatus: main})
			if d.Status == Completed || !Valid(d.Status) || d.Basis != event.Inferred || d.Reason == "" {
				t.Errorf("session %q, agent %q: %+v", s, main, d)
			}
		}
	}
	for _, s := range []string{event.ExecQueued, event.ExecDispatched, event.StatusRunning, event.StatusCompleted, event.StatusFailed,
		event.StatusCancelled, event.ExecTimedOut, event.ExecInterrupted} {
		for _, accept := range []bool{false, true} {
			d := FromExecution(ExecutionFacts{Status: s, AcceptProviderResult: accept})
			if !Valid(d.Status) || d.Reason == "" {
				t.Errorf("%s: %+v", s, d)
			}
			if done := d.Status == Completed; done != (accept && s == event.StatusCompleted) {
				t.Errorf("%s, accept %v: %+v", s, accept, d)
			}
		}
	}
	if d := FromExecution(ExecutionFacts{Status: "NEW"}); d.Status != "" {
		t.Errorf("an unknown execution status changes the task: %+v", d)
	}
}

func TestDerivedDetails(t *testing.T) {
	for want, got := range map[Status]Decision{
		WaitingForAgent:    FromSession(SessionFacts{Status: event.SessionIdle, RunningSubagents: 1}),
		WaitingForUser:     FromSession(SessionFacts{Status: event.SessionIdle}),
		Interrupted:        FromSession(SessionFacts{Status: event.SessionEndedSt, MainAgentStatus: event.StatusUnknown}),
		Blocked:            FromExecution(ExecutionFacts{Status: event.ExecQueued, BlockedBy: 1, Attempt: 2}),
		Retrying:           FromExecution(ExecutionFacts{Status: event.ExecQueued, Attempt: 2}),
		WaitingForApproval: FromExecution(ExecutionFacts{Status: event.StatusRunning, PendingApprovals: 1}),
	} {
		if got.Status != want {
			t.Errorf("want %s, got %+v", want, got)
		}
	}
	if d := FromExecution(ExecutionFacts{Status: event.StatusFailed, Reason: "exit 2"}); d.Reason != "exit 2" {
		t.Errorf("the reason is lost: %+v", d)
	}
}
