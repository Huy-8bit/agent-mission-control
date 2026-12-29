# 0008: Plugins use the Claude Code layout and an MCP server on stdio

Status: accepted

## Context

People other than the authors of AMC, and AIs, shall write tools for agents, and the person shall import them. A plugin is code of somebody else that runs on the person's machine, so the person has to be able to see what will run before it does. AMC supports two providers, Claude Code and Codex, and the server cannot see a machine's files.

## Decision

A plugin is a folder or zip in the layout of a Claude Code plugin: `.claude-plugin/plugin.json` and `.mcp.json` with exactly one server on stdin and stdout. What AMC needs beyond that (the list of tools with `read_only`, and the declared permissions) is in `plugin.json` at `metadata.missionControl`, a place that Claude Code does not read. Settings and secrets use `userConfig`, hosts use `network.hosts`. See [plugins.md](../plugins.md).

The collector of the machine checks, stores and starts plugins and is the only authority for approval, settings and secrets. The server keeps a copy for display and the places where a plugin is switched on. An approval is a yes in a window on the machine (or in a terminal there), for exactly these files, settings and tools.

(Changed on 2026-12-28: skills are taken, as text that the agent reads. Their fields that allow tools or run commands have no effect. Plugins come from a folder on the machine instead of an upload on the page. See [plugins.md](../plugins.md).)

Skills, hooks, commands, agents, `bin/` and the other parts of a Claude Code plugin are refused in this version. So are servers over HTTP and commands that fetch or start other programs.

## Alternatives

- **An own format.** More freedom, but authors and AIs would have to learn it, and nothing else would read it.
- **A bare MCP configuration.** No place for version, settings, secrets or permissions, and no package to check or fingerprint.
- **The whole Claude Code plugin format.** Hooks run commands on events, skills can allow tools and run shell lines, and agents change how a run works. Codex has no equal for most of them. An approval could not say in one screen what they do.
- **A sandbox or container for each plugin.** A real barrier, but it needs a runtime on every machine and a way to hand over files and network. Not in this version.

## Consequences

- One format for authors, partly usable outside AMC (not tested with plain Claude Code).
- One protocol, MCP, serves both providers. Codex cannot ask during a run, so it gets only the tools that run without a question.
- Plugins written for Claude Code that use skills or hooks are refused until those parts are supported.
- The declared permissions are information. The code runs with the rights of the user; approval is consent, not containment.
- The window keeps a plain API call from approving, but not an agent that has a shell as the same user. A real barrier needs another OS user (see [security](../security.md#plugins)).
- The assistant gets no plugins, so that it keeps only its own tools.
