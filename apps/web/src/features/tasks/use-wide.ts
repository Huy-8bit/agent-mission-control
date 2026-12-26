import { useLayoutEffect, useRef, useState } from "react";

/** Whether an element is wide enough for panels side by side. The page can be narrow in a wide window: the assistant may stand next to it. */
export function useWide<T extends HTMLElement>(min: number) {
  const ref = useRef<T>(null);
  const [wide, setWide] = useState(true);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const measure = () => setWide(el.clientWidth >= min);
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, [min]);
  return [ref, wide] as const;
}
