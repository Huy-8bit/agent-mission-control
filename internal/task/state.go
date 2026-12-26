// Package task holds the task state rules. Nothing else decides about task states.
package task

import (
	"regexp"
	"strings"

	"missioncontrol/internal/event"
)

type Status string

const (
	Draft              Status = "DRAFT"
	Queued             Status = "QUEUED"
	Ready              Status = "READY"
	Planning           Status = "PLANNING"
	Running            Status = "RUNNING"
	WaitingForAgent    Status = "WAITING_FOR_AGENT"
	WaitingForUser     Status = "WAITING_FOR_USER"
	WaitingForApproval Status = "WAITING_FOR_APPROVAL"
	Blocked            Status = "BLOCKED"
	Retrying           Status = "RETRYING"
	Completed          Status = "COMPLETED"
	Failed             Status = "FAILED"
	Cancelled          Status = "CANCELLED"
	Interrupted        Status = "INTERRUPTED"
	Unknown            Status = "UNKNOWN"
)

var All = []Status{Draft, Queued, Ready, Planning, Running, WaitingForAgent, WaitingForUser, WaitingForApproval,
	Blocked, Retrying, Completed, Failed, Cancelled, Interrupted, Unknown}

var working = []Status{Planning, Running, WaitingForAgent, WaitingForUser, WaitingForApproval}

var transitions = func() map[Status]map[Status]bool {
	m := map[Status]map[Status]bool{}
	add := func(from Status, to ...Status) {
		if m[from] == nil {
			m[from] = map[Status]bool{}
		}
		for _, t := range to {
			if t != from {
				m[from][t] = true
			}
		}
	}
	add(Draft, Queued, Ready, Planning, Running, Blocked, Completed, Cancelled)
	add(Queued, Ready, Planning, Running, WaitingForApproval, WaitingForUser, Blocked, Failed, Cancelled, Draft, Interrupted, Completed)
	add(Ready, Queued, Planning, Running, Blocked, Completed, Cancelled, Draft, WaitingForUser)
	for _, w := range working {
		add(w, working...)
		add(w, Queued, Ready, Blocked, Retrying, Completed, Failed, Cancelled, Interrupted, Unknown)
	}
	add(Blocked, working...)
	add(Blocked, Draft, Queued, Ready, Retrying, Completed, Failed, Cancelled, Interrupted, Unknown)
	add(Retrying, Queued, Planning, Running, WaitingForApproval, WaitingForUser, Blocked, Failed, Cancelled, Interrupted, Completed)
	for _, s := range []Status{Failed, Interrupted, Cancelled} {
		add(s, working...)
		add(s, Queued, Retrying, Draft, Ready)
	}
	add(Failed, Completed, Cancelled)
	add(Interrupted, Completed, Cancelled, Failed, Unknown)
	add(Completed, Queued, Ready, Running)
	add(Completed, Blocked, Retrying)                                   // a stage of a workflow runs again
	add(Completed, WaitingForUser, WaitingForAgent, WaitingForApproval) // new activity after completion
	add(Unknown, All...)
	return m
}()

// CanTransition says whether the change is allowed for anyone.
func CanTransition(from, to Status) bool { return transitions[from][to] }

// States a person may choose. The others are results of an execution or observation:
// a person queues work with "run", not by setting QUEUED.
var userTargets = []Status{Draft, Ready, Planning, Running, WaitingForUser, Blocked, Completed, Failed, Cancelled}

func UserTransitions(from Status) []Status {
	out := []Status{}
	for _, t := range userTargets {
		if CanTransition(from, t) {
			out = append(out, t)
		}
	}
	return out
}

func UserCanSet(from, to Status) bool {
	for _, t := range UserTransitions(from) {
		if t == to {
			return true
		}
	}
	return false
}

func Terminal(s Status) bool {
	return s == Completed || s == Failed || s == Cancelled
}

func Valid(s Status) bool {
	for _, x := range All {
		if x == s {
			return true
		}
	}
	return false
}

// Decision is a derived status. An empty Status means "no change".
type Decision struct {
	Status Status
	Basis  event.Basis
	Reason string
}

// SessionFacts is what is known about an external session.
type SessionFacts struct {
	Status           string
	MainAgentStatus  string
	RunningSubagents int
}

// FromSession derives the status of the inferred task of a session. A session that
// ends never completes the task.
func FromSession(f SessionFacts) Decision {
	switch f.Status {
	case event.SessionActive:
		return Decision{Running, event.Inferred, "The session is active"}
	case event.SessionIdle:
		if f.RunningSubagents > 0 {
			return Decision{WaitingForAgent, event.Inferred, "Sub-agents are still running"}
		}
		return Decision{WaitingForUser, event.Inferred, "The agent finished its turn"}
	case event.SessionWaiting:
		return Decision{WaitingForApproval, event.Inferred, "The agent waits for a permission decision"}
	case event.SessionEndedSt:
		if f.MainAgentStatus == event.StatusUnknown {
			return Decision{Interrupted, event.Inferred, "The session ended during a turn"}
		}
		return Decision{Unknown, event.Inferred, "The session ended; the outcome was not reported"}
	case event.SessionStale:
		return Decision{Unknown, event.Inferred, "No activity from the session"}
	}
	return Decision{Unknown, event.Inferred, "The state of the session is not known"}
}

// ExecutionFacts is what is known about the latest attempt of a managed task.
type ExecutionFacts struct {
	Status               string
	Reason               string
	Attempt              int
	PendingApprovals     int
	BlockedBy            int
	AcceptProviderResult bool
	NeedsVerdict         bool // only a clear "pass" of the agent completes the task
	Result               string
}

func FromExecution(f ExecutionFacts) Decision {
	switch f.Status {
	case event.ExecQueued, event.ExecDispatched:
		if f.BlockedBy > 0 {
			return Decision{Blocked, event.Measured, "Waits for tasks it depends on"}
		}
		if f.Attempt > 1 {
			return Decision{Retrying, event.Measured, "A new attempt is queued"}
		}
		return Decision{Queued, event.Measured, "Queued for execution"}
	case event.StatusRunning:
		if f.PendingApprovals > 0 {
			return Decision{WaitingForApproval, event.Measured, "The agent waits for a permission decision"}
		}
		return Decision{Running, event.Measured, "The provider process is running"}
	case event.StatusCompleted:
		if f.NeedsVerdict {
			switch Verdict(f.Result) {
			case "CHANGES":
				return Decision{WaitingForUser, event.Reported, "The agent asks for changes"}
			case "":
				return Decision{WaitingForUser, event.Measured, "The agent gave no clear verdict"}
			}
		}
		if f.AcceptProviderResult {
			return Decision{Completed, event.Reported, "The provider reported success"}
		}
		return Decision{WaitingForUser, event.Measured, "The run finished. Review the result"}
	case event.StatusFailed:
		return Decision{Failed, event.Measured, orElse(f.Reason, "The run failed")}
	case event.StatusCancelled:
		return Decision{Interrupted, event.User, "The execution was cancelled"}
	case event.ExecTimedOut:
		return Decision{Interrupted, event.Measured, "The run exceeded its maximum duration"}
	case event.ExecInterrupted:
		return Decision{Interrupted, event.Measured, orElse(f.Reason, "The run was interrupted")}
	}
	return Decision{}
}

func orElse(s, d string) string {
	if s != "" {
		return s
	}
	return d
}

var verdictLine = regexp.MustCompile(`(?i)^[\s*_` + "`" + `#>-]*verdict[\s*_` + "`" + `]*:[\s*_` + "`" + `]*(pass|changes)[\s*_` + "`" + `.]*$`)

// Verdict reads the last verdict line of a result: "PASS", "CHANGES" or "".
func Verdict(result string) string {
	lines := strings.Split(result, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if m := verdictLine.FindStringSubmatch(lines[i]); m != nil {
			return strings.ToUpper(m[1])
		}
	}
	return ""
}

// StageFacts is what is known about one stage of a workflow.
type StageFacts struct {
	Name   string
	Status Status
	Gate   bool
}

// stageRank says which stage speaks for the task when several are open at the same time.
var stageRank = map[Status]int{WaitingForApproval: 9, Running: 8, Planning: 8, WaitingForAgent: 8, WaitingForUser: 7, Failed: 6, Interrupted: 5, Cancelled: 5, Queued: 4, Retrying: 4, Blocked: 1}

// FromStages derives the status of a task that works in stages. The most pressing stage
// that is not completed decides, and among equals the first.
func FromStages(stages []StageFacts) Decision {
	var open *StageFacts
	rank := func(s Status) int {
		if r, ok := stageRank[s]; ok {
			return r
		}
		return 2
	}
	for i := range stages {
		if s := &stages[i]; s.Status != Completed && (open == nil || rank(s.Status) > rank(open.Status)) {
			open = s
		}
	}
	if open != nil {
		s := *open
		at := "Stage " + s.Name + ": "
		switch s.Status {
		case Running, Planning, WaitingForAgent:
			return Decision{Running, event.Measured, at + "running"}
		case WaitingForApproval:
			return Decision{WaitingForApproval, event.Measured, at + "waits for a permission"}
		case WaitingForUser:
			return Decision{WaitingForUser, event.Measured, at + "waits for your review"}
		case Failed:
			return Decision{Failed, event.Measured, at + "failed"}
		case Interrupted, Cancelled:
			return Decision{Interrupted, event.Measured, at + "stopped"}
		case Queued, Retrying:
			return Decision{Queued, event.Measured, at + "queued"}
		case Blocked:
			return Decision{Blocked, event.Measured, at + "waits for another task"}
		}
		return Decision{}
	}
	if len(stages) == 0 {
		return Decision{}
	}
	if stages[len(stages)-1].Gate {
		return Decision{Completed, event.User, "You approved the last stage"}
	}
	return Decision{WaitingForUser, event.Measured, "Every stage is completed. Review the result"}
}
