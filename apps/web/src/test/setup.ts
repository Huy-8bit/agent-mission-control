import "@testing-library/jest-dom/vitest";
import { cleanup, configure } from "@testing-library/react";
import { afterEach } from "vitest";

// "make check" runs everything at once, so a page may need longer than the default second.
configure({ asyncUtilTimeout: 4000 });

// A page keeps what a person chose in localStorage, which must not reach the next test. Unmounting comes first: it may write.
afterEach(() => {
  cleanup();
  localStorage.clear();
  localStorage.setItem("amc.lang", "en");
});

// What jsdom lacks and the components need.
class NoopObserver {
  observe() {}
  unobserve() {}
  disconnect() {}
  takeRecords() { return []; }
}
class SilentEventSource extends EventTarget {
  static readonly CLOSED = 2;
  readyState = 0;
  close() {}
}
Object.assign(globalThis, { ResizeObserver: NoopObserver, IntersectionObserver: NoopObserver, EventSource: SilentEventSource });
window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
Element.prototype.scrollIntoView ??= () => undefined;
Element.prototype.hasPointerCapture ??= () => false;
Element.prototype.setPointerCapture ??= () => undefined;
Element.prototype.releasePointerCapture ??= () => undefined;
// Virtual lists ask for the size of their scroller; jsdom answers 0 and they would render nothing.
for (const [name, size] of [["offsetHeight", 800], ["clientHeight", 800], ["offsetWidth", 1200], ["clientWidth", 1200]] as const) {
  Object.defineProperty(HTMLElement.prototype, name, { configurable: true, get: () => size });
}
Element.prototype.scrollTo = () => undefined;
// Every element lies at 0,0, so the split panels would take each press of the mouse for a press on one of their
// handles and swallow it. The handles are put somewhere else.
const rect = Element.prototype.getBoundingClientRect;
Element.prototype.getBoundingClientRect = function () {
  return this.hasAttribute("data-resize-handle") ? new DOMRect(9000, 0, 1, 1) : rect.call(this);
};
// Node 25 has its own localStorage, which hides the one of jsdom and does not work without a file.
for (const name of ["localStorage", "sessionStorage"]) {
  const items = new Map<string, string>();
  const storage = { getItem: (k: string) => items.get(k) ?? null, setItem: (k: string, v: string) => void items.set(k, String(v)), removeItem: (k: string) => void items.delete(k), clear: () => items.clear(), key: (i: number) => [...items.keys()][i] ?? null, get length() { return items.size; } };
  Object.defineProperty(globalThis, name, { configurable: true, value: storage });
}
localStorage.setItem("amc.lang", "en"); // the tests name what they look for in English
