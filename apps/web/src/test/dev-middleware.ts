/** Serves the MSW handlers and a synthetic event stream inside the Vite dev server (`npm run dev:mock`). */
import type { IncomingMessage, ServerResponse } from "node:http";
import { getResponse } from "msw";
import { makeDb, makeEvent, uid } from "./fixtures";
import { makeHandlers } from "./handlers";

const db = makeDb();
const handlers = makeHandlers(db);
const streams = new Set<ServerResponse>();
let seq = db.events.length;

const LIVE: [string, string, "info" | "warn" | "error"][] = [["tool.started", "Bash npm test -- src/cart", "info"], ["tool.completed", "Read src/lib/money.ts", "info"], ["file.modified", "src/cart/total.ts +1 -1", "info"], ["message.assistant", "The tests pass. Next I check the receipt.", "info"], ["tool.failed", "Bash npm run build: exit code 1", "error"]];
setInterval(() => {
  if (!streams.size) return;
  const [event_type, summary, severity] = LIVE[seq % LIVE.length] ?? LIVE[0] ?? ["", "", "info"];
  const now = new Date().toISOString();
  const e = makeEvent({ seq: ++seq, event_type, summary, severity, session_id: uid(4, 1), task_id: uid(5, 1), agent_id: uid(6, 3), agent_name: "Write tests for tax rounding", session_title: "Fix rounding of tax in the cart total", timestamp: now, received_at: now, payload: { note: "Synthetic payload", index: seq } });
  db.events.push(e);
  const { payload: _, ...slim } = e;
  for (const s of streams) s.write(`id: ${e.seq}\nevent: event\ndata: ${JSON.stringify(slim)}\n\n`);
}, 1500).unref();

export async function handle(req: IncomingMessage, res: ServerResponse) {
  if (req.url?.startsWith("/api/v1/stream")) {
    res.writeHead(200, { "Content-Type": "text/event-stream", "Cache-Control": "no-cache" });
    res.write(`id: ${seq}\nevent: hello\ndata: {"seq":${seq}}\n\n`);
    streams.add(res);
    req.on("close", () => streams.delete(res));
    return;
  }
  const chunks: Buffer[] = [];
  try {
    for await (const c of req) chunks.push(c as Buffer);
  } catch {
    return; // the page went away
  }
  const body = Buffer.concat(chunks);
  const response = await getResponse(handlers, new Request(`http://mock.test${req.url}`, { method: req.method, headers: { "Content-Type": "application/json" }, body: body.length ? body : undefined }));
  if (!response) {
    res.writeHead(404, { "Content-Type": "application/json" });
    res.end(JSON.stringify({ error: { code: "not_mocked", message: `The mock API has no ${req.method} ${req.url}` } }));
    return;
  }
  res.writeHead(response.status, Object.fromEntries(response.headers));
  res.end(Buffer.from(await response.arrayBuffer()));
}
