import { lang, locale, tx } from "@/lib/i18n";

export function ms(iso: string | null | undefined): number | null {
  if (!iso) return null;
  const t = Date.parse(iso);
  return Number.isNaN(t) ? null : t;
}

const UNIT = lang === "vi" ? { s: " giây", m: " phút", h: " giờ", d: " ngày" } : { s: "s", m: "m", h: "h", d: "d" };
const dec = (n: number, digits: number) => (lang === "vi" ? n.toFixed(digits).replace(".", ",") : n.toFixed(digits));

/** 830 ms, 4.2 s, 3m 05s, 2h 14m, 3d 4h. Null stays null: the caller shows it as unknown. */
export function formatDuration(value: number | null | undefined): string | null {
  if (value === null || value === undefined || Number.isNaN(value)) return null;
  const v = Math.max(0, value);
  if (v < 1000) return tx("{0} ms", Math.round(v));
  const s = v / 1000;
  if (s < 10) return `${dec(s, 1)} s`;
  if (s < 60) return `${Math.floor(s)} s`;
  const m = Math.floor(s / 60);
  const min = lang === "vi" ? "p" : "m";
  if (m < 60) return `${m}${min} ${String(Math.floor(s % 60)).padStart(2, "0")}s`;
  const h = Math.floor(m / 60);
  if (h < 48) return `${h}h ${String(m % 60).padStart(2, "0")}${min}`;
  return `${Math.floor(h / 24)}${UNIT.d} ${h % 24}h`;
}

export function formatRelative(iso: string | null | undefined, now: number): string | null {
  const t = ms(iso);
  if (t === null) return null;
  const d = now - t;
  const abs = Math.abs(d);
  const unit =
    abs < 60_000 ? `${Math.floor(abs / 1000)}${UNIT.s}`
    : abs < 3_600_000 ? `${Math.floor(abs / 60_000)}${UNIT.m}`
    : abs < 86_400_000 ? `${Math.floor(abs / 3_600_000)}${UNIT.h}`
    : `${Math.floor(abs / 86_400_000)}${UNIT.d}`;
  if (abs < 5000) return tx("now");
  return d >= 0 ? tx("{0} ago", unit) : tx("in {0}", unit);
}

const dt = new Intl.DateTimeFormat(locale, { dateStyle: "medium", timeStyle: "medium" });
const clock = new Intl.DateTimeFormat("en-GB", { hour: "2-digit", minute: "2-digit", second: "2-digit" });
const dayFmt = new Intl.DateTimeFormat(locale, { month: "short", day: "numeric" });

export function formatDateTime(iso: string | null | undefined): string | null {
  const t = ms(iso);
  return t === null ? null : dt.format(t);
}
export function formatClock(iso: string | number, withMs = false): string {
  const d = new Date(iso);
  return clock.format(d) + (withMs ? `.${String(d.getMilliseconds()).padStart(3, "0")}` : "");
}
export function formatDay(iso: string | number): string {
  return dayFmt.format(new Date(iso));
}

const int = new Intl.NumberFormat(locale ?? "en-US");
const compact = new Intl.NumberFormat(locale ?? "en-US", { notation: "compact", maximumFractionDigits: 1 });
export const formatInt = (n: number) => int.format(n);
export const formatCompact = (n: number) => (Math.abs(n) < 10_000 ? int.format(n) : compact.format(n));
export const formatPercent = (r: number) => `${dec(r * 100, r * 100 < 10 && r > 0 ? 1 : 0)}%`;
export const formatUsd = (n: number) => `$${dec(n, n < 1 ? 3 : 2)}`;

export function formatBytes(n: number): string {
  const u = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  let v = n;
  while (v >= 1024 && i < u.length - 1) {
    v /= 1024;
    i++;
  }
  return `${i === 0 ? v : dec(v, v < 10 ? 1 : 0)} ${u[i]}`;
}

export const shortId = (id: string) => id.slice(0, 8);

/** Vietnamese has one form for every number. */
export function plural(n: number, one: string, many = `${one}s`) {
  if (lang === "vi") return `${formatInt(n)} ${tx(one)}`;
  return `${formatInt(n)} ${n === 1 ? one : many}`;
}

export const PRIORITIES = [tx("Low"), tx("Normal"), tx("High"), tx("Urgent")] as const;
export const priorityName = (p: number) => PRIORITIES[p] ?? `P${p}`;
