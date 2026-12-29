export type Part = { type: "same" | "add" | "del"; text: string };

/** Beyond this the middle is shown as taken out and put in as a whole, which is true and stays quick. */
const MAX_CELLS = 4_000_000;

/** What changed between two texts, by words, so that a long paragraph shows where. Joined, the parts give both texts again. */
export function wordDiff(before: string, after: string): Part[] {
  const a = before.split(/(\s+)/).filter(Boolean), b = after.split(/(\s+)/).filter(Boolean);
  let start = 0;
  while (start < a.length && start < b.length && a[start] === b[start]) start++;
  let end = 0;
  while (end < a.length - start && end < b.length - start && a[a.length - 1 - end] === b[b.length - 1 - end]) end++;
  const x = a.slice(start, a.length - end), y = b.slice(start, b.length - end);
  const out: Part[] = [];
  const push = (type: Part["type"], text: string) => {
    if (!text) return;
    const last = out[out.length - 1];
    if (last?.type === type) last.text += text;
    else out.push({ type, text });
  };
  push("same", a.slice(0, start).join(""));
  if (x.length * y.length > MAX_CELLS) {
    push("del", x.join(""));
    push("add", y.join(""));
  } else {
    // Longest common subsequence, filled from the end so that it can be walked from the start.
    const w = y.length + 1;
    const len = new Uint32Array((x.length + 1) * w);
    for (let i = x.length - 1; i >= 0; i--)
      for (let j = y.length - 1; j >= 0; j--)
        len[i * w + j] = x[i] === y[j] ? (len[(i + 1) * w + j + 1] ?? 0) + 1 : Math.max(len[(i + 1) * w + j] ?? 0, len[i * w + j + 1] ?? 0);
    // One space between two changed words is taken along, so a rewritten sentence reads as one change.
    let i = 0, j = 0, del = "", add = "";
    const flush = () => { push("del", del); push("add", add); del = add = ""; };
    while (i < x.length || j < y.length) {
      if (i < x.length && j < y.length && x[i] === y[j]) {
        const t = x[i] as string;
        if ((del || add) && !t.trim() && (i + 1 < x.length || j + 1 < y.length) && x[i + 1] !== y[j + 1]) { del += t; add += t; }
        else { flush(); push("same", t); }
        i++; j++;
      } else if (j >= y.length || (i < x.length && (len[(i + 1) * w + j] ?? 0) >= (len[i * w + j + 1] ?? 0))) del += x[i++];
      else add += y[j++];
    }
    flush();
  }
  push("same", a.slice(a.length - end).join(""));
  return out;
}
