import { useLayoutEffect, useRef, useState } from "react";

/** The width of an element. The page can be narrow in a wide window: the assistant may stand next to it. 0 until it is measured. */
export function useWidth<T extends HTMLElement>() {
  const ref = useRef<T>(null);
  const [width, setWidth] = useState(0);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const measure = () => setWidth(el.clientWidth);
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  return [ref, width] as const;
}

/** Whether an element is wide enough for panels side by side. */
export function useWide<T extends HTMLElement>(min: number) {
  const [ref, width] = useWidth<T>();
  return [ref, width === 0 || width >= min] as const;
}
