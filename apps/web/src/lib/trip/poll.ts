// The trip wallet's self-refresh (trip-wallet "Pending tickets are shown honestly"): while any
// order is still issuing (or the core could not be reached), ask again every 3 seconds (5 when
// down); stop once every order has its tickets.
import type { Trip } from "./timeline";

export const ISSUING_POLL_MS = 3000;
export const DOWN_POLL_MS = 5000;

export function isPending(trip: Trip | null): boolean {
  return !trip || trip.events.some((e) => e.pending.length > 0);
}

/** Polls `load` while the trip is pending; returns a stop function. */
export function pollTrip(
  initial: Trip | null,
  load: () => Promise<Trip | null>,
  onTrip: (t: Trip) => void,
  onDown: () => void,
  timers: { set: (f: () => void, ms: number) => unknown; clear: (h: unknown) => void } = { set: (f, ms) => setTimeout(f, ms), clear: (h) => clearTimeout(h as ReturnType<typeof setTimeout>) },
): () => void {
  let stopped = false;
  let handle: unknown = null;
  let down = initial === null;
  const schedule = () => {
    if (stopped) return;
    handle = timers.set(async () => {
      const t = await load();
      if (stopped) return;
      if (t) {
        down = false;
        onTrip(t);
        if (!isPending(t)) return; // every order has its tickets: done
      } else {
        down = true;
        onDown();
      }
      schedule();
    }, down ? DOWN_POLL_MS : ISSUING_POLL_MS);
  };
  if (isPending(initial)) schedule();
  return () => {
    stopped = true;
    if (handle !== null) timers.clear(handle);
  };
}
