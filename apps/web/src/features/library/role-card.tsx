import { Copy, Download, FlaskConical, FolderKanban, Lock, Pencil, PencilLine, Eye, Workflow as Flow } from "lucide-react";
import { Link } from "react-router";
import type { AgentRole, Project, Workflow } from "@/api/types";
import { useSaveRole } from "@/api/queries";
import { ModelBadge } from "@/components/model-badge";
import { RoleAvatar } from "@/components/role";
import { Button } from "@/components/ui/button";
import { CARD } from "@/components/layout";
import { Tip } from "@/components/ui/overlay";
import { cn } from "@/lib/cn";
import { effortName, ModelSelect, type allModels } from "@/features/factory/models";
import { tr, tx } from "@/lib/i18n";
import { useTo } from "@/lib/nav";
import { inputOf } from "./role";
import { download, fileName, toFile } from "./transfer";

export type RoleCardProps = { r: AgentRole; models: ReturnType<typeof allModels>; admin: boolean; workflows: Workflow[]; projects: Project[]; onEdit: () => void; onClone: () => void; onTry: () => void };

export function RoleCard({ r, models, admin, workflows, projects, onEdit, onClone, onTry }: RoleCardProps) {
  const to = useTo();
  const save = useSaveRole();
  const name = tr(r.name);
  // What was chosen shows at once, also before the server has answered.
  const model = save.isPending ? save.variables.body.model ?? "" : r.model;
  const extras = [r.effort && `${tx("Effort")}: ${effortName(r.effort)}`, r.tools.length > 0 && tx("{0} tools", r.tools.length), r.skills.length > 0 && tx("{0} skills", r.skills.length), !r.subagent && tx("Not offered as a sub-agent")].filter(Boolean);
  return (
    <li aria-label={name} className={cn(CARD, "flex min-w-0 flex-col gap-2.5 p-3")}>
      <div className="flex items-start gap-2.5">
        <RoleAvatar role={r.key} />
        <div className="min-w-0 flex-1">
          <h3 className="flex items-center gap-1.5 font-semibold"><span className="min-w-0 [overflow-wrap:anywhere]">{name}</span>{r.builtin && <Tip content={tx("Comes with Mission Control. You may change it, but not delete it.")}><Lock className="size-3 shrink-0 text-ink-3" aria-label={tx("Built in")} /></Tip>}</h3>
          <p className="flex items-center gap-1 text-xs text-ink-3 [&_svg]:size-3 [&_svg]:shrink-0">{r.read_only ? <><Eye aria-hidden />{tx("Only reads, changes no file")}</> : <><PencilLine aria-hidden />{tx("May change files")}</>}</p>
        </div>
        {admin && <Button size="sm" variant="ghost" aria-label={tx("Edit {0}", name)} onClick={onEdit}><Pencil />{tx("Edit")}</Button>}
      </div>
      <p className="min-h-10 text-sm text-ink-2 [overflow-wrap:anywhere]">{tr(r.description)}</p>
      <div className="flex min-w-0 items-center gap-2">
        <span aria-hidden={admin} className="shrink-0 text-xs text-ink-3">{tx("Model")}</span>
        {admin
          ? <ModelSelect size="sm" className="max-w-full flex-1" label={tx("Model of {0}", name)} tiers empty={tx("That of the run")} models={models} value={model} onChange={(next) => { if (next !== r.model) save.mutate({ id: r.id, body: { ...inputOf(r), model: next } }); }} />
          : model ? <ModelBadge model={model} /> : <span className="text-sm text-ink-3">{tx("Model of the run")}</span>}
      </div>
      {(extras.length > 0 || workflows.length > 0 || projects.length > 0) && (
        <ul className="space-y-1 border-t pt-2 text-xs text-ink-3 [&_svg]:mt-0.5 [&_svg]:size-3 [&_svg]:shrink-0 [&>li]:flex [&>li]:gap-1.5">
          {workflows.length > 0 && <li><Flow aria-hidden /><span className="min-w-0">{tx("In workflows")}: {workflows.map((w, i) => <span key={w.id}>{i > 0 && ", "}<Link className="text-ink-2 hover:underline" to={to("/workflows", { id: w.id })}>{tr(w.name)}</Link></span>)}</span></li>}
          {projects.length > 0 && <li><FolderKanban aria-hidden /><span className="min-w-0">{tx("Replaced by an agent of the project in {0}", projects.map((p) => p.name).join(", "))}</span></li>}
          {extras.length > 0 && <li><span className="min-w-0">{extras.join(" · ")}</span></li>}
          {r.tools.length > 0 && <li><span className="min-w-0 [overflow-wrap:anywhere]">{tx("Tools")}: <span className="mono">{r.tools.join(", ")}</span></span></li>}
          {r.skills.length > 0 && <li><span className="min-w-0 [overflow-wrap:anywhere]">{tx("Skills")}: <span className="mono">{r.skills.join(", ")}</span></span></li>}
        </ul>
      )}
      {/* Everything that can be done with an agent is on its card. */}
      <div role="group" aria-label={tx("Actions of {0}", name)} className="mt-auto flex flex-wrap gap-1 border-t pt-2">
        {admin && <Button size="sm" variant="ghost" aria-label={tx("Clone {0}", name)} onClick={onClone}><Copy />{tx("Clone")}</Button>}
        <Button size="sm" variant="ghost" aria-label={tx("Export {0}", name)} onClick={() => download(fileName(r.key), toFile("roles", [inputOf(r)]))}><Download />{tx("Export")}</Button>
        {admin && r.subagent && <Button size="sm" variant="ghost" aria-label={tx("Test {0} with a task", name)} onClick={onTry}><FlaskConical />{tx("Test with a task")}</Button>}
      </div>
    </li>
  );
}
