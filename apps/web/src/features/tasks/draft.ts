import { create } from "zustand";
import type { Attachment } from "@/api/types";
import { useUi } from "@/stores/ui";

/** What the dialog for a new task starts with. */
export type TaskDraft = {
  title?: string; description?: string; workspace_id?: string; project_id?: string; repository_id?: string; parent_task_id?: string;
  /** The conversation with the assistant that the task comes from. */
  conversation_id?: string;
  /** Files that can be taken along, and those of them that are taken unless the person says otherwise. */
  files?: Attachment[]; picked?: string[];
};
export const useTaskDraft = create<{ draft: TaskDraft | null }>()(() => ({ draft: null }));

export function openTaskDraft(draft: TaskDraft) {
  useTaskDraft.setState({ draft });
  useUi.getState().openCreateTask(draft.parent_task_id);
}
export function closeTaskDraft() {
  useTaskDraft.setState({ draft: null });
  useUi.getState().closeCreateTask();
}

/** The first line of a text, short enough for a title. */
export function titleOf(text: string): string {
  const line = text.split("\n").map((l) => l.replace(/^[#>*\-\s]+/, "").trim()).find(Boolean) ?? "";
  return line.length > 100 ? `${line.slice(0, 99).trimEnd()}…` : line;
}
