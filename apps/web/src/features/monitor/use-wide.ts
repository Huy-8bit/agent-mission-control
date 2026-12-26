import { useEffect, useRef, useState } from "react";

/** Whether an element has room for a panel beside its content. */
export function useWide(min: number) {
  const ref = useRef<HTMLDivElement>(null);
  const [wide, setWide] = useState(true);
  useEffect(() => {
    if (!ref.current || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(([e]) => { if (e) setWide(e.contentRect.width >= min); });
    ro.observe(ref.current);
    return () => ro.disconnect();
  }, [min]);
  return [ref, wide] as const;
}
