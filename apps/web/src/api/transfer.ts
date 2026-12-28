import { api } from "./client";
import type { components } from "./schema";

type S = components["schemas"];
/** The file is passed on as it was read. Only the server says what is in it. */
export type ProfileFile = S["ProfileInput"]["file"];
export type ExportInclude = Required<S["ProfileExportInput"]["include"]>;
export type Choice = S["ProfileChoice"];
export type PathMap = NonNullable<S["ProfileInput"]["paths"]>[number];
export type PreviewRequest = { file: ProfileFile; paths: PathMap[]; choices: Record<string, Choice> };
export type ProfilePreview = S["ProfilePreview"];
export type PreviewItem = S["ProfileItem"];
export type PreviewPath = ProfilePreview["paths"][number];
export type Permission = ProfilePreview["permissions"][number];
export type ImportResult = S["ProfileResult"];

export const exportProfile = (body: S["ProfileExportInput"]) => api.post("/profile/export", { body });
export const previewProfile = (body: PreviewRequest, signal?: AbortSignal) => api.post("/profile/preview", { body, signal });
export const importProfile = (body: PreviewRequest & { digest: string }) => api.post("/profile/import", { body });
