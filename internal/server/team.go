package server

import (
	"context"
	"errors"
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

	manyParts     = 3   // criteria
	shortQuestion = 200 // characters; a request is often Vietnamese, so runes
)

// teamFor decides for auto, from the request alone. It is solo only for what is plainly one
// short question: one line of fewer than shortQuestion characters that ends with a question
// mark, with fewer than manyParts acceptance criteria. Everything else is lead, because the
// length of a request says little about the size of the work, and a main agent that reads it
// may still do one small change alone. The title counts only without a description, as in
// the prompt.
func teamFor(title, description string, criteria int) string {
	text := strings.TrimSpace(description)
	if text == "" {
		text = strings.TrimSpace(title)
	}
	question := strings.HasSuffix(text, "?") || strings.HasSuffix(text, "？")
	if criteria < manyParts && question && !strings.ContainsAny(text, "\r\n") && utf8.RuneCountInString(text) < shortQuestion {
		return teamSolo
	}
	return teamLead
}

// unlessDenied is for a capability that is newer than some collectors: one that does not name
// it keeps what worked before, until it is started again.
func unlessDenied(d contracts.Descriptor, c contracts.Capability) bool {
	_, named := d.Capabilities[c]
	return !named || can(d, c)
}

// hasWorkers says whether a main agent can get workers. An older collector does not say
// whether the provider takes their definitions, so there the sub-agents that it reports count.
func hasWorkers(d contracts.Descriptor) bool {
	if _, named := d.Capabilities[contracts.AgentDefinitions]; named {
		return can(d, contracts.AgentDefinitions)
	}
	return can(d, contracts.SubagentObservation)
}

// setTeam puts into the config of a run who does the work. A stage of a workflow and the
// assistant have none. A new attempt that goes on keeps what was decided before, and stays
// with one agent if nothing was recorded, unless a person chose.
func setTeam(ctx context.Context, tx pgx.Tx, cfg *execConfig, taskID any, d contracts.Descriptor, plain, resumed bool, title, description string, criteria int) error {
	want := cfg.Team
	cfg.Team, cfg.TeamAuto = "", false
	switch {
	case !plain:
		return nil
	case want == teamLead && !hasWorkers(d):
		return invalidField("exec_config.team", "This provider takes no sub-agents from Mission Control, so one agent does the work. Choose solo or auto.")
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
		if errors.Is(err, pgx.ErrNoRows) {
			cfg.Team, err = teamSolo, nil
		}
		return err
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

You are the main agent of a team. This run is set up so that workers (sub-agents) do the work and can be followed one by one. This is an explicit request to use sub-agents, and it goes before any general advice to use few of them.

1. Understand first. Read the request and look briefly at what it touches.
2. Split the work into 2 to 5 parts that do not depend on each other. Give each worker its own files, so that none overwrites another, and tell all of them what they share, such as names and formats.
3. Start the workers for these parts together, all in one message, before you change any file yourself. Do not carry out the parts yourself, also not when you could do them quickly. Start parts that depend on others after those.
4. Have everything that changed checked by a worker that did not write it, such as a reviewer or a tester. Have what it finds repaired in one round, then checked once, briefly. What is still open after that goes into your answer.
5. Join the results and answer for them.

Choosing a worker:
- Take the role whose scope fits the part, and of those that fit, the cheapest one that does it reliably. The list shows the model of each role.
- Searching and mechanical edits go to roles with a fast model, normal building to balanced ones, and only hard design, risky changes and review to strong ones.
- Do not use a general worker without a role when a role fits, because it would inherit your model.
- If the tool that starts a worker accepts a model, override the model of the role only with a reason.

Work alone only if everything is one change in one place, or one question or small lookup that needs no more than a few steps, and then say so. If you may not change files in this run, the workers only read.`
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
