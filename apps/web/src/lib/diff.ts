export type DiffLine = { type: "add" | "del" | "ctx" | "note"; text: string; old: number | null; new: number | null };
export type DiffHunk = { header: string; section: string; lines: DiffLine[] };
export type DiffFile = { from: string | null; to: string | null; binary: boolean; hunks: DiffHunk[]; added: number; removed: number };

const HUNK = /^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@ ?(.*)$/;
const name = (s: string) => {
  const p = s.split("\t")[0]?.trim() ?? "";
  return p === "/dev/null" ? null : p.replace(/^"?[ab]\//, "").replace(/"$/, "");
};

/**
 * Parses unified diffs, with or without file headers. Lines inside a hunk are counted against the
 * hunk header, so a removed line that starts with "-- " is not mistaken for a file header.
 */
export function parseDiff(patch: string): DiffFile[] {
  const files: DiffFile[] = [];
  let file: DiffFile | null = null;
  let hunk: DiffHunk | null = null;
  let oldNo = 0, newNo = 0, oldLeft = 0, newLeft = 0;
  const open = (): DiffFile => {
    const f: DiffFile = { from: null, to: null, binary: false, hunks: [], added: 0, removed: 0 };
    files.push(f);
    hunk = null;
    return f;
  };
  const lines = patch.replace(/\r\n/g, "\n").split("\n");
  if (lines[lines.length - 1] === "") lines.pop();
  for (const line of lines) {
    if (hunk && file && (oldLeft > 0 || newLeft > 0)) {
      const h: DiffHunk = hunk;
      const c = line[0];
      if (c === "+") {
        h.lines.push({ type: "add", text: line.slice(1), old: null, new: newNo++ });
        newLeft--;
        file.added++;
        continue;
      }
      if (c === "-") {
        h.lines.push({ type: "del", text: line.slice(1), old: oldNo++, new: null });
        oldLeft--;
        file.removed++;
        continue;
      }
      if (c === " " || line === "") {
        h.lines.push({ type: "ctx", text: line.slice(1), old: oldNo++, new: newNo++ });
        oldLeft--;
        newLeft--;
        continue;
      }
      if (c !== "\\") hunk = null; // shorter than its header says: truncated by the collector
    }
    if (line.startsWith("\\") && hunk) {
      (hunk as DiffHunk).lines.push({ type: "note", text: line.slice(2), old: null, new: null });
      continue;
    }
    const m = HUNK.exec(line);
    if (m) {
      file ??= open();
      oldNo = Number(m[1]);
      newNo = Number(m[3]);
      oldLeft = Number(m[2] ?? 1);
      newLeft = Number(m[4] ?? 1);
      hunk = { header: line.slice(0, line.length - (m[5]?.length ?? 0)).trim(), section: m[5] ?? "", lines: [] };
      file.hunks.push(hunk);
      continue;
    }
    if (line.startsWith("diff --git ")) {
      file = open();
      const g = /^diff --git "?a\/(.*?)"? "?b\/(.*?)"?$/.exec(line);
      if (g) {
        file.from = g[1] ?? null;
        file.to = g[2] ?? null;
      }
    } else if (line.startsWith("--- ")) {
      if (!file || file.hunks.length) file = open();
      file.from = name(line.slice(4));
    } else if (line.startsWith("+++ ")) {
      file ??= open();
      file.to = name(line.slice(4));
    } else if (file && (line.startsWith("Binary files ") || line.startsWith("GIT binary patch"))) file.binary = true;
  }
  return files.filter((f) => f.hunks.length || f.binary || f.from || f.to);
}
