// Squad-buy review D-f: the squad pages poll every 3 s while the squad can change, every 12 s once
// the caller's own seat is settled, not at all while hidden or once ended (unless a covered ticket
// can still be asked for or given).
import { describe, expect, it } from "vitest";
import { pollDelay } from "@/components/storefront/squad";

type V = Parameters<typeof pollDelay>[0];
const base = { id: "s", eventId: "e", role: "link", size: 3, paid: 1, deadline: "", serverTime: "", windowMinutes: 30, leaderName: "Ana", unitAllInMinor: 1, currency: "RON", seats: [], instalments: false, version: "1" };
const v = (x: object) => ({ ...base, ...x }) as unknown as NonNullable<V>;
const seat = (x: object) => ({ no: 2, status: "open", mine: false, canJoin: true, canClaim: false, claimPending: false, refunded: false, leader: false, ...x });

describe("squad polling", () => {
  it("polls fast while it can change, slower once the caller paid, never hidden", () => {
    expect(pollDelay(null, false)).toBe(3000);
    expect(pollDelay(v({ state: "active", seat: seat({}) }), false)).toBe(3000);
    expect(pollDelay(v({ state: "active", seat: seat({ mine: true, status: "paid" }) }), false)).toBe(12_000);
    expect(pollDelay(v({ state: "active", seat: seat({}) }), true)).toBeNull();
  });
  it("stops once ended, unless a covered ticket can still be claimed", () => {
    expect(pollDelay(v({ state: "complete", seat: seat({ status: "paid" }) }), false)).toBeNull();
    expect(pollDelay(v({ state: "complete", seat: seat({ status: "covered", claimPending: true }) }), false)).toBe(3000);
    expect(pollDelay(v({ state: "complete", role: "leader", seats: [{ no: 2, status: "covered" }] }), false)).toBe(3000);
  });
});
