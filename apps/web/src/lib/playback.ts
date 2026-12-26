/**
 * Playback positions for recorded events. Pauses longer than `maxGap` are shortened, so an idle
 * night does not have to be watched. Offsets are in playback milliseconds at speed 1.
 */
export function playbackOffsets(times: readonly number[], maxGap = Infinity): number[] {
  const out: number[] = [];
  let at = 0;
  times.forEach((t, i) => {
    const prev = times[i - 1];
    if (prev !== undefined) at += Math.min(maxGap, Math.max(0, t - prev));
    out.push(at);
  });
  return out;
}

/** How many events have happened at playback position `pos`. */
export function countAt(offsets: readonly number[], pos: number): number {
  let lo = 0;
  let hi = offsets.length;
  while (lo < hi) {
    const mid = (lo + hi) >> 1;
    if ((offsets[mid] ?? 0) <= pos) lo = mid + 1;
    else hi = mid;
  }
  return lo;
}
