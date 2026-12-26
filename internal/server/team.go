package server

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"missioncontrol/providers/contracts"
)

// Who does a task without a workflow: a main agent that directs workers (lead), or one
// agent (solo). The person chooses, or leaves it to teamFor.

const (
	teamAuto = "auto"
	teamLead = "lead"
	teamSolo = "solo"

	manyParts   = 3   // criteria or list items
	longRequest = 600 // characters; a request is often Vietnamese, so runes
)

var listItem = regexp.MustCompile(`(?m)^[ \t]*(?:[-*+•]|\d{1,2}[.)])[ \t]+\S`)

// teamFor decides for auto, from the request alone. It is lead when several pieces of work
// are asked: at least manyParts acceptance criteria, at least manyParts list items or
// numbered lines, or a request of longRequest characters. Everything else, such as one
// sentence or a short question, is solo. The title counts only without a description,
// as in the prompt.
func teamFor(title, description string, criteria int) string {
	text := strings.TrimSpace(description)
	if text == "" {
		text = strings.TrimSpace(title)
	}
	if criteria >= manyParts || len(listItem.FindAllStringIndex(text, manyParts)) == manyParts || utf8.RuneCountInString(text) >= longRequest {
		return teamLead
	}
	return teamSolo
}

// hasWorkers says whether the provider runs sub-agents that can be followed.
func hasWorkers(d contracts.Descriptor) bool {
	l := d.Capabilities[contracts.SubagentObservation].Level
	return l != "" && l != contracts.Unsupported
}

// setTeam puts into the config of a run who does the work. A stage of a workflow and the
// assistant have none. A new attempt that goes on keeps what was decided before.
func setTeam(ctx context.Context, tx pgx.Tx, cfg *execConfig, taskID any, d contracts.Descriptor, plain, resumed bool, title, description string, criteria int) error {
	want := cfg.Team
	cfg.Team, cfg.TeamAuto = "", false
	switch {
	case !plain:
		return nil
	case want == teamLead && !hasWorkers(d):
		return invalidField("exec_config.team", "This provider has no sub-agents, so one agent does the work. Choose solo or auto.")
	case want == teamLead || want == teamSolo:
		cfg.Team = want
		return nil
	}
	cfg.TeamAuto = true
	if !hasWorkers(d) {
		cfg.Team = teamSolo
		return nil
	}
	if resumed {
		err := tx.QueryRow(ctx, `SELECT config ->> 'team' FROM executions WHERE task_id = $1 AND config ->> 'team' IS NOT NULL ORDER BY attempt DESC LIMIT 1`, taskID).Scan(&cfg.Team)
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
	}
	cfg.Team = teamFor(title, description, criteria)
	return nil
}

// workers is the part of the instructions about sub-agents. list names the roles.
func workers(team string, resumed bool, list string) string {
	const assign = "The person reads each assignment, so write it to be understood alone: the goal, what is known already, the files or knowledge sources to use, the limits, and what to report back. Give it a short description that names the work."
	var text string
	switch team {
	case teamLead:
		text = `# You lead a team

You are the main agent of a team. The person set up this run so that workers (sub-agents) do the work at the same time and can be followed one by one. This is an explicit request to use sub-agents, and it goes before any general advice to use few of them.

1. Look briefly at the work. Split it into 2 to 5 parts that do not depend on each other. Give each worker its own files, so that none overwrites another, and tell all of them what they share, such as names and formats.
2. Start at least two workers, all in one message, before you change any file yourself.
3. Do not carry out the parts yourself, also not when you could do them quickly. Start parts that depend on others after those.
4. Join the results, run the checks once, yourself or by a tester, and answer for the result.

Work alone only if everything is one change in one place or one question, and then say so. If you may not change files in this run, the workers only read.`
		if resumed {
			text += " A small follow-up you may do yourself."
		}
	case teamSolo:
		text = "# Sub-agents\n\nDo the work yourself. Use a sub-agent only if a part turns out to be large."
	default: // a stage of a workflow
		if list == "" {
			return ""
		}
		text = "# Sub-agents\n\nGive work to a sub-agent when it can be done apart from the rest, and do small things yourself."
	}
	if list == "" {
		return text + "\n\n"
	}
	return text + " " + assign + "\n\n" + list
}
