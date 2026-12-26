import type { AmcEvent } from "./types";

export type StreamState = "connecting" | "live" | "reconnecting" | "offline";

export type StreamHandlers = {
  onEvents: (events: AmcEvent[]) => void;
  onKinds: (kinds: string[]) => void;
  onReset: () => void;
  onState: (state: StreamState) => void;
  /** Called when the server refuses the stream. EventSource hides the status, so the caller checks the login. */
  onRefused?: () => void;
};

type Options = {
  url?: string;
  batchMs?: number;
  offlineAfterMs?: number;
  maxBackoffMs?: number;
  /** The server sends a ping every 15 seconds. After this silence the connection counts as dead. */
  silenceMs?: number;
  EventSourceImpl?: typeof EventSource;
};

/**
 * One EventSource for the whole app. The browser reconnects by itself after a dropped connection
 * (with Last-Event-ID); if it gives up, this class opens a new one with ?after=<last seq>.
 */
export class StreamClient {
  private es: EventSource | null = null;
  private lastSeq: number | null = null;
  private state: StreamState = "connecting";
  private buffer: AmcEvent[] = [];
  private flushTimer: ReturnType<typeof setTimeout> | null = null;
  private retryTimer: ReturnType<typeof setTimeout> | null = null;
  private offlineTimer: ReturnType<typeof setTimeout> | null = null;
  private silenceTimer: ReturnType<typeof setTimeout> | null = null;
  private attempts = 0;
  private stopped = true;
  private readonly o: Required<Omit<Options, "EventSourceImpl">> & Pick<Options, "EventSourceImpl">;

  constructor(
    private h: StreamHandlers,
    options: Options = {},
  ) {
    this.o = { url: "/api/v1/stream", batchMs: 100, offlineAfterMs: 10_000, maxBackoffMs: 30_000, silenceMs: 40_000, ...options };
  }

  start() {
    if (!this.stopped) return;
    this.stopped = false;
    this.setState("connecting");
    this.open();
  }

  stop() {
    this.stopped = true;
    this.es?.close();
    this.es = null;
    for (const t of [this.flushTimer, this.retryTimer, this.offlineTimer, this.silenceTimer]) if (t) clearTimeout(t);
    this.flushTimer = this.retryTimer = this.offlineTimer = this.silenceTimer = null;
    this.buffer = [];
  }

  /** Try again now instead of waiting for the backoff. */
  reconnect() {
    if (this.stopped) return;
    if (this.retryTimer) clearTimeout(this.retryTimer);
    this.retryTimer = null;
    this.open();
  }

  private open() {
    this.es?.close();
    const Impl = this.o.EventSourceImpl ?? EventSource;
    const es = new Impl(this.lastSeq === null ? this.o.url : `${this.o.url}?after=${this.lastSeq}`);
    this.es = es;
    es.onopen = () => this.connected();
    for (const type of ["hello", "event", "change", "reset", "ping"]) es.addEventListener(type, () => this.heard());
    this.heard();
    es.onerror = () => {
      if (this.es !== es || this.stopped) return;
      this.lost();
      if (es.readyState === Impl.CLOSED) {
        this.h.onRefused?.();
        this.scheduleRetry();
      }
    };
    es.addEventListener("hello", (m) => {
      const seq = parse<{ seq: number }>(m)?.seq;
      if (typeof seq !== "number") return;
      // A lower sequence than we have seen means another database: nothing on screen can be trusted.
      if (this.lastSeq !== null && seq < this.lastSeq) {
        this.lastSeq = seq;
        this.reset();
      } else this.lastSeq ??= seq;
    });
    es.addEventListener("event", (m) => {
      const e = parse<AmcEvent>(m);
      if (!e) return;
      if (this.lastSeq !== null && e.seq <= this.lastSeq) return; // sent again after a reconnect
      this.lastSeq = e.seq;
      this.buffer.push(e);
      this.flushTimer ??= setTimeout(() => this.flush(), this.o.batchMs);
    });
    es.addEventListener("change", (m) => {
      const kinds = parse<{ kinds: string[] }>(m)?.kinds;
      if (Array.isArray(kinds) && kinds.length) this.h.onKinds(kinds);
    });
    es.addEventListener("reset", (m) => {
      const id = Number((m as MessageEvent).lastEventId);
      if (id > 0) this.lastSeq = id;
      this.reset();
    });
  }

  private reset() {
    this.flush();
    this.h.onReset();
  }

  private flush() {
    if (this.flushTimer) clearTimeout(this.flushTimer);
    this.flushTimer = null;
    if (!this.buffer.length) return;
    const batch = this.buffer;
    this.buffer = [];
    this.h.onEvents(batch);
  }

  private connected() {
    this.attempts = 0;
    if (this.offlineTimer) clearTimeout(this.offlineTimer);
    this.offlineTimer = null;
    this.setState("live");
  }

  /** Starts the wait for the next message again. A connection can die without an error, for example after sleep. */
  private heard() {
    if (this.silenceTimer) clearTimeout(this.silenceTimer);
    this.silenceTimer = setTimeout(() => {
      this.silenceTimer = null;
      if (this.stopped || this.retryTimer) return; // a retry is planned already
      this.lost();
      this.open();
    }, this.o.silenceMs);
  }

  private lost() {
    if (this.state !== "offline") this.setState("reconnecting");
    this.offlineTimer ??= setTimeout(() => this.setState("offline"), this.o.offlineAfterMs);
  }

  private scheduleRetry() {
    if (this.retryTimer) return;
    const wait = Math.min(this.o.maxBackoffMs, 1000 * 2 ** this.attempts++);
    this.retryTimer = setTimeout(() => {
      this.retryTimer = null;
      if (!this.stopped) this.open();
    }, wait);
  }

  private setState(s: StreamState) {
    if (s === this.state && s !== "connecting") return;
    this.state = s;
    this.h.onState(s);
  }
}

function parse<T>(m: Event): T | null {
  try {
    return JSON.parse((m as MessageEvent<string>).data) as T;
  } catch {
    return null;
  }
}
