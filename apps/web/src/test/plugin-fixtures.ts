/** Synthetic plugins for the tests and `npm run dev:mock`. */
import type { Manifest, Plugin } from "@/api/plugins";

export const jiraManifest: Manifest = {
  name: "jira-reader", version: "1.1.0", description: "Reads Jira issues. It cannot change anything.", author: "Agent Mission Control", hosts: ["*.atlassian.net"],
  user_config: [
    { name: "site_url", type: "string", title: "Site URL", description: "The address of your site.", required: true, sensitive: false },
    { name: "max_mb", type: "number", title: "Largest attachment (MB)", description: "", required: false, sensitive: false, default: 25, min: 1, max: 500 },
    { name: "api_token", type: "string", title: "API token", description: "Read scopes are enough.", required: true, sensitive: true },
  ],
  tools: [
    { name: "get_issue", description: "Reads one issue.", read_only: true },
    { name: "download_attachment", description: "Saves one attachment.", read_only: false },
  ],
  permissions: { files: "write", commands: false, reason: "Saves downloaded attachments." },
  server: { name: "jira", command: "python3", args: ["${CLAUDE_PLUGIN_ROOT}/server.py"], env: { JIRA_TOKEN: "${user_config.api_token}" }, external: "" },
};

export const makePlugins = (machine: string): Plugin[] => [
  {
    id: "00000000-0000-4000-8000-000000000a01", machine_id: machine, key: "jira-reader", name: "jira-reader", version: "1.1.0", digest: "d-jira", manifest: jiraManifest,
    approved_manifest: { ...jiraManifest, version: "1.0.0", hosts: ["example.atlassian.net"], tools: [{ name: "get_issue", description: "Reads one issue.", read_only: true }] },
    status: "PENDING", reason: null, config: { site_url: "https://example.atlassian.net" }, secrets: [{ name: "api_token", set: true }], allow: [], scopes: [],
    source: "", created_by: "admin", created_at: "2026-12-20T10:00:00Z", updated_at: "2026-12-27T10:00:00Z", approved_at: null,
  },
  {
    id: "00000000-0000-4000-8000-000000000a02", machine_id: machine, key: "hello", name: "hello", version: "0.1.0", digest: "d-hello",
    manifest: { name: "hello", version: "0.1.0", description: "Says hello. A sample to start from.", hosts: null, user_config: [], tools: [{ name: "hello", description: "Greets.", read_only: true }], permissions: { files: "none", commands: false, reason: "" }, server: { name: "hello", command: "python3", args: ["${CLAUDE_PLUGIN_ROOT}/server.py"], env: {}, external: "" } },
    approved_manifest: null, status: "APPROVED", reason: null, config: {}, secrets: [], allow: ["hello"],
    scopes: [{ workspace_id: null, project_id: null, enabled: true, by: "admin", via: "web", updated_at: "2026-12-20T10:00:00Z" }],
    source: "", created_by: "admin", created_at: "2026-12-20T10:00:00Z", updated_at: "2026-12-20T10:00:00Z", approved_at: "2026-12-20T10:00:00Z",
  },
  {
    id: "00000000-0000-4000-8000-000000000a03", machine_id: machine, key: "tidy-sql", name: "tidy-sql", version: "", digest: "d-tidy",
    manifest: { name: "tidy-sql", version: "", description: "Use when a query is hard to read.", hosts: null, user_config: [], tools: [], permissions: { files: "none", commands: false, reason: "" }, server: { name: "", command: "", args: [], env: {}, external: "" }, skills: [{ name: "tidy-sql", description: "Use when a query is hard to read.", dir: "" }], docs: ["SKILL.md"] },
    approved_manifest: null, status: "PENDING", reason: null, config: {}, secrets: [], allow: [], scopes: [],
    source: "https://github.com/some/skills/tree/HEAD/skills/tidy-sql", created_by: "", created_at: "2026-12-20T10:00:00Z", updated_at: "2026-12-20T10:00:00Z", approved_at: null,
  },
];
