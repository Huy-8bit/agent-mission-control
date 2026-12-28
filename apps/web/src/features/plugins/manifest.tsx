import type { Manifest } from "@/api/plugins";
import { KV } from "@/components/layout";
import { tx } from "@/lib/i18n";

const files = (v: Manifest["permissions"]["files"]) => (v === "write" ? tx("Reads and writes files") : v === "read" ? tx("Reads files") : tx("No files"));
const hosts = (h: Manifest["hosts"]) => (h === null ? tx("Unknown: the author does not say") : h.length ? h.join(", ") : tx("None declared"));
const command = (s: Manifest["server"]) => [s.command, ...s.args].join(" ");
const env = (s: Manifest["server"]) => Object.entries(s.env).map(([k, v]) => `${k}=${v}`).sort().join("\n");

export function Declared({ manifest: m }: { manifest: Manifest }) {
  return (
    <KV items={[
      [tx("Hosts"), hosts(m.hosts)],
      [tx("Files"), files(m.permissions.files)],
      [tx("Starts programs"), m.permissions.commands ? tx("Yes") : tx("No")],
      [tx("Why"), m.permissions.reason || tx("Not said")],
      [tx("Tool server"), <code key="c" className="mono">{command(m.server)}</code>],
      ...(m.server.external ? [[tx("Outside program"), tx("Runs a program outside the plugin, taken from the setting {0}. The approval does not cover that program.", m.server.external)] as [string, string]] : []),
      ...(m.author ? [[tx("Author"), m.author] as [string, string]] : []),
    ]} />
  );
}

/** What differs from what the person last approved, in plain words. */
export function differences(before: Manifest, now: Manifest): string[] {
  const out: string[] = [];
  const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);
  if (before.version !== now.version) out.push(tx("Version: {0} → {1}", before.version, now.version));
  for (const t of now.tools) {
    const old = before.tools.find((x) => x.name === t.name);
    if (!old) out.push(t.read_only ? tx("New tool: {0} (author says read-only)", t.name) : tx("New tool: {0} (can change things)", t.name));
    else if (old.read_only !== t.read_only) out.push(t.read_only ? tx("Tool {0} is now declared read-only", t.name) : tx("Tool {0} can now change things", t.name));
    else if (old.description !== t.description) out.push(tx("The description of the tool {0} changed", t.name));
  }
  for (const t of before.tools) if (!now.tools.some((x) => x.name === t.name)) out.push(tx("Removed tool: {0}", t.name));
  if (!same(before.hosts, now.hosts)) out.push(tx("Hosts: {0} → {1}", hosts(before.hosts), hosts(now.hosts)));
  if (before.permissions.files !== now.permissions.files) out.push(tx("Files: {0} → {1}", files(before.permissions.files), files(now.permissions.files)));
  if (before.permissions.commands !== now.permissions.commands) out.push(now.permissions.commands ? tx("Now starts other programs") : tx("No longer starts other programs"));
  if (command(before.server) !== command(now.server) || before.server.external !== now.server.external) out.push(tx("Tool server: {0} → {1}", command(before.server), command(now.server)));
  if (env(before.server) !== env(now.server)) out.push(tx("What the tool server receives changed"));
  for (const f of now.user_config) {
    const old = before.user_config.find((x) => x.name === f.name);
    if (!old) out.push(tx("New setting: {0}", f.name));
    else if (old.sensitive !== f.sensitive || old.type !== f.type) out.push(tx("The setting {0} changed its kind", f.name));
  }
  for (const f of before.user_config) if (!now.user_config.some((x) => x.name === f.name)) out.push(tx("Removed setting: {0}", f.name));
  return out;
}
