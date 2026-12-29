package codex

import "missioncontrol/providers/contracts"

const (
	modeRead  = "read-only"
	modeWrite = "workspace-write"
)

func (a *Adapter) Descriptor() contracts.Descriptor {
	c := func(l contracts.Level, note string) contracts.CapabilityInfo {
		return contracts.CapabilityInfo{Level: l, Note: note}
	}
	return contracts.Descriptor{
		ID: ID, Name: "Codex",
		Capabilities: map[contracts.Capability]contracts.CapabilityInfo{
			contracts.SessionDiscovery:    c(contracts.Experimental, "From the session log, whose format is internal to the provider. The end of a session is not recorded"),
			contracts.TaskDiscovery:       c(contracts.Unsupported, "The plan of Codex has no IDs that could be followed"),
			contracts.AgentLifecycle:      c(contracts.Partial, "Managed runs from the output of Codex; other sessions from the session log"),
			contracts.SubagentObservation: c(contracts.Experimental, "The work of a sub-agent comes only from its session log, whose format is internal to the provider"),
			contracts.ToolObservation:     c(contracts.Partial, "For some tools Codex reports only the name"),
			contracts.CommandObservation:  c(contracts.Full, ""),
			contracts.FileObservation:     c(contracts.Partial, "Changes made with the patch tool. Those of shell commands are seen only in the Git diff of a managed run"),
			contracts.UsageReporting:      c(contracts.Partial, "Codex reports no usage for a managed run that was stopped or failed. Other sessions come from the session log"),
			contracts.CostReporting:       c(contracts.Unsupported, "Codex reports tokens, but no cost"),
			contracts.TaskExecution:       c(contracts.Partial, "Nothing is asked during a run. Commands have no network and cannot change the .git folder"),
			contracts.SessionCancel:       c(contracts.Partial, "Managed runs only"),
			contracts.SessionResume:       c(contracts.Partial, "Only when the session is not running"),
			contracts.SessionPause:        c(contracts.Unsupported, "The provider has no way to pause"),
			contracts.ApprovalObservation: c(contracts.Unsupported, "A managed run of Codex cannot ask; the sandbox refuses instead"),
			contracts.ApprovalHandling:    c(contracts.Unsupported, "A managed run of Codex cannot ask; the sandbox refuses instead"),
			contracts.HistoryImport:       c(contracts.Experimental, "From the session log, whose format is internal to the provider"),
			contracts.LiveMessages:        c(contracts.Unsupported, "Codex reads its input once. A message continues the session after the run"),
			contracts.SubagentMessages:    c(contracts.Unsupported, "Only the main agent takes messages"),
			contracts.ImageInput:          c(contracts.Full, "PNG, JPEG, GIF and WebP. Other images are given as a file"),
			contracts.DocumentInput:       c(contracts.Partial, "The agent gets the path of the document and of its text, and reads it with commands"),
			contracts.FileInput:           c(contracts.Full, "A private copy on the machine"),
			contracts.TranscriptAccess:    c(contracts.Partial, "From the output of managed runs and the session log. Hidden reasoning is never shown"),
			contracts.ArtifactAccess:      c(contracts.Partial, "The final answer and the Git diff of managed runs"),
			contracts.ToolServers:         c(contracts.Partial, "The person's own servers. In a managed run, a call that needs an approval is refused"),
			contracts.PlanUsageReporting:  c(contracts.Experimental, "From the app server of Codex, which is itself experimental"),
			contracts.Worktrees:           c(contracts.Unsupported, "Codex chooses the place and the name of its worktrees itself, outside the allowed folders"),
			contracts.AgentDefinitions:    c(contracts.Unsupported, "Codex starts its own sub-agents, but does not enforce the limits of a role, such as read-only"),
			contracts.RunCallbacks:        c(contracts.Unsupported, "Commands run in a sandbox without network, so the agent cannot reach Mission Control"),
			contracts.LivePermissionMode:  c(contracts.Unsupported, "Codex reads its settings once, at the start. A new mode applies from the next run"),
			contracts.RunTools:            c(contracts.Partial, "Only tools that are allowed to run without a question, because a managed run cannot ask. Tool servers run outside the sandbox. One that does not start ends the run with an error"),
			contracts.NetworkGuards:       c(contracts.Partial, "Commands have no network at all. Tool servers of the person are not covered"),
		},
		ExecutionModes: []contracts.ExecutionMode{
			{ID: modeRead, Name: "Read only", Description: "Commands run in a sandbox that can read files but not write them, without network"},
			{ID: modeWrite, Name: "Edit in the folder", Description: "Commands and edits can write only in the working directory and in temporary folders, without network. Nothing is asked: the sandbox refuses the rest"},
		},
		Models: []contracts.Model{{ID: "gpt-6.3-astra", Name: "GPT-6.3 Astra", Tier: "strong"}, {ID: "gpt-6.2-sol", Name: "GPT-6.2 Sol", Tier: "balanced"},
			{ID: "gpt-6-luna", Name: "GPT-6 Luna", Tier: "fast"}},
		Efforts: []string{"low", "medium", "high", "xhigh", "max"},
	}
}
