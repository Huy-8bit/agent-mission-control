import { vi } from "./vi";

/**
 * English text is the key. The language is read once, when the page loads, so that tables of
 * labels outside components are translated too; changing it reloads the page.
 */
export type Lang = "vi" | "en";
const KEY = "amc.lang";

function read(): Lang {
  try {
    return localStorage.getItem(KEY) === "en" ? "en" : "vi";
  } catch {
    return "vi";
  }
}
export const lang: Lang = read();
export const locale = lang === "vi" ? "vi-VN" : undefined;
if (typeof document !== "undefined") document.documentElement.lang = lang;

export function setLang(l: Lang) {
  if (l === lang) return;
  try {
    localStorage.setItem(KEY, l);
  } catch {
    return; // without storage the choice would be lost by the reload
  }
  window.location.reload();
}

const fill = (s: string, args: readonly unknown[]) => (args.length ? s.replace(/\{(\d)\}/g, (m, i: string) => (Number(i) < args.length ? String(args[Number(i)]) : m)) : s);

export function translate(dict: Record<string, string>, text: string, ...args: unknown[]): string {
  return fill(Object.hasOwn(dict, text) ? (dict[text] as string) : text, args);
}

/** English is written in the plural. Vietnamese has no such difference. */
export const singular = (text: string, args: readonly unknown[]) => (String(args[0]) === "1"
  ? text.replace(/^\{0\} ((?:\w+ )?)(task|agent|sub-agent|machine|session|step|error|file|command|run|call|thing|message|project|source|workspace)s\b( need\b)?/, (_, a: string, n: string, v?: string) => `{0} ${a}${n}${v ? " needs" : ""}`) : text);

/** Text of this app. */
export const tx = (text: string, ...args: unknown[]): string => (lang === "vi" ? translate(vi, text, ...args) : fill(singular(text, args), args));

const patterns = Object.entries(vi)
  .filter(([k]) => k.startsWith("~"))
  .map(([k, v]) => ({ re: new RegExp(`^${k.slice(1).replace(/[.*+?^$()|[\]\\]/g, "\\$&").replace(/\{\d\}/g, "([\\s\\S]*?)")}$`), to: v }));

export function translateServer(text: string): string {
  if (Object.hasOwn(vi, text)) return vi[text] as string;
  const dot = text.endsWith(".") ? text.slice(0, -1) : `${text}.`;
  if (Object.hasOwn(vi, dot)) return vi[dot] as string;
  for (const p of patterns) {
    const m = p.re.exec(text);
    if (m) return fill(p.to, m.slice(1).map((x) => (Object.hasOwn(vi, x) ? vi[x] : x)));
  }
  return text;
}
/** Text that the server or a collector wrote. What is not known stays as it came. */
export function tr(text: string): string;
export function tr(text: string | null | undefined): string | null | undefined;
export function tr(text: string | null | undefined) {
  return text && lang === "vi" ? translateServer(text) : text;
}
