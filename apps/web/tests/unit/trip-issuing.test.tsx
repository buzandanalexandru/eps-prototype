// Trip wallet "Order paid a moment ago" and tickets "Status page shows issuing honestly": with a
// paid order still issuing, the wallet says "Issuing your tickets" (not a ready ticket) and asks
// again every 3 seconds until the tickets are there, then stops.
import { describe, expect, it, vi } from "vitest";
import { createElement } from "react";
import en from "../../messages/en.json";
import ro from "../../messages/ro.json";
import { TripWallet } from "@/components/tickets/trip-wallet";
import { ISSUING_POLL_MS, pollTrip } from "@/lib/trip/poll";
import type { Trip } from "@/lib/trip/timeline";
import { renderWithIntl } from "./render";
import { event, item, trip } from "./trip-fixtures";

const issuing: Trip = trip(event({ pending: [{ orderId: "o1", lines: [{ productId: "p", productName: { ro: "Abonament", en: "Pass" }, qty: 2 }] }] }));
const issued: Trip = trip(event({ items: [item(), item()] }));

describe("a paid order still issuing", () => {
  it("shows Issuing your tickets, no ticket and no empty state", () => {
    const html = renderWithIntl("en", en, createElement(TripWallet, { initial: issuing, looks: {}, locale: "en", unreachable: false }));
    expect(html).toContain("Issuing your tickets");
    expect(html).toContain("2 × Pass");
    expect(html).not.toContain('data-testid="trip-item"');
    expect(html).not.toContain("No tickets yet");
    expect(renderWithIntl("ro", ro, createElement(TripWallet, { initial: issuing, looks: {}, locale: "ro", unreachable: false }))).toContain("Îți emitem biletele");
  });

  it("refreshes every 3 s until the tickets appear, then stops", async () => {
    vi.useFakeTimers();
    const answers = [issuing, issuing, issued];
    const load = vi.fn(async () => answers.shift() ?? issued);
    const seen: Trip[] = [];
    const stop = pollTrip(issuing, load, (t) => seen.push(t), () => {}, { set: (f, ms) => setTimeout(f, ms), clear: (h) => clearTimeout(h as ReturnType<typeof setTimeout>) });
    for (let i = 0; i < 5; i++) await vi.advanceTimersByTimeAsync(ISSUING_POLL_MS);
    expect(load).toHaveBeenCalledTimes(3);
    expect(seen.at(-1)).toBe(issued);
    const html = renderWithIntl("en", en, createElement(TripWallet, { initial: seen.at(-1)!, looks: {}, locale: "en", unreachable: false }));
    expect(html).toContain('data-testid="trip-item"');
    expect(html).not.toContain("Issuing your tickets");
    stop();
    vi.useRealTimers();
  });

  it("does not poll when nothing is issuing", async () => {
    vi.useFakeTimers();
    const load = vi.fn(async () => issued);
    pollTrip(issued, load, () => {}, () => {});
    await vi.advanceTimersByTimeAsync(10_000);
    expect(load).not.toHaveBeenCalled();
    vi.useRealTimers();
  });
});
