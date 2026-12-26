import { PanelResizeHandle } from "react-resizable-panels";
import { cn } from "@/lib/cn";

export { Panel, PanelGroup } from "react-resizable-panels";
export function ResizeHandle({ className }: { className?: string }) {
  return (
    <PanelResizeHandle className={cn("group relative w-px bg-line outline-none data-[resize-handle-state=drag]:bg-accent data-[resize-handle-state=hover]:bg-line-strong focus-visible:bg-accent", className)}>
      <span className="absolute inset-y-0 -left-1 w-2" />
    </PanelResizeHandle>
  );
}
