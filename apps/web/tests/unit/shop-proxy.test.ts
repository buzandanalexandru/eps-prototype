// The shop's own-origin route to the core (step 4): only the listed checkout, order, payment and
// wallet paths are forwarded, with only the headers and query parameters the core reads.
import { describe, expect, it } from "vitest";
import { allowedShopRoute, forwardHeaders, forwardQuery, isQueueRoute } from "@/lib/shop/proxy";

const ID = "0d000000-0000-4000-8000-0000000000b1";

describe("shop proxy", () => {
  it("forwards only the shop's own operations", () => {
    expect(allowedShopRoute("POST", "orders")).toBe(true);
    expect(allowedShopRoute("GET", `orders/${ID}`)).toBe(true);
    expect(allowedShopRoute("POST", `orders/${ID}/payments`)).toBe(true);
    expect(allowedShopRoute("POST", `wallets/${ID}/topups`)).toBe(true);
    expect(allowedShopRoute("DELETE", `orders/${ID}`)).toBe(false);
    expect(allowedShopRoute("GET", "../organiser/payments/providers")).toBe(false);
    expect(allowedShopRoute("PUT", "organiser/payments/providers/a/knobs")).toBe(false);
    expect(allowedShopRoute("GET", `orders/${ID}/../../x`)).toBe(false);
    // Step 5: the one-time code, and the waiting room (the gateway's).
    expect(allowedShopRoute("POST", `orders/${ID}/otp`)).toBe(true);
    expect(allowedShopRoute("POST", `orders/${ID}/otp/verify`)).toBe(true);
    expect(allowedShopRoute("POST", `queue/${ID}/join`)).toBe(true);
    expect(isQueueRoute("GET", `queue/${ID}/status`)).toBe(true);
    expect(isQueueRoute("POST", `orders/${ID}/payments`)).toBe(false);
    expect(allowedShopRoute("GET", `queue/${ID}/join`)).toBe(false);
    expect(allowedShopRoute("POST", "queue/not-a-sale/join")).toBe(false);
    // Step 8: squad buy.
    expect(allowedShopRoute("POST", "squads")).toBe(true);
    expect(allowedShopRoute("GET", `squads/${ID}`)).toBe(true);
    expect(allowedShopRoute("POST", `squads/${ID}/seats/2/link`)).toBe(true);
    expect(allowedShopRoute("POST", `squads/${ID}/seats/10/cover`)).toBe(true);
    expect(allowedShopRoute("POST", `squads/${ID}/seats/1/release`)).toBe(false);
    expect(allowedShopRoute("POST", `squads/${ID}/seats/11/release`)).toBe(false);
    expect(allowedShopRoute("DELETE", `squads/${ID}`)).toBe(false);
    expect(allowedShopRoute("GET", "squad-links/AAAAAAAAAAAAAAAAAAAAAA")).toBe(true);
    expect(allowedShopRoute("POST", "squad-links/AAAAAAAAAAAAAAAAAAAAAA/join")).toBe(true);
    expect(allowedShopRoute("POST", "squad-links/AAAAAAAAAAAAAAAAAAAAAA/claim")).toBe(true);
    expect(allowedShopRoute("GET", "squad-links/short")).toBe(false);
    expect(allowedShopRoute("POST", "squad-links/AAAAAAAAAAAAAAAAAAAAAA/../x")).toBe(false);
    // Step 9: resale holds, the waitlist and lotteries.
    expect(allowedShopRoute("POST", `resale/${ID}/hold`)).toBe(true);
    expect(allowedShopRoute("GET", `resale/${ID}/hold`)).toBe(false);
    expect(allowedShopRoute("GET", "waitlist")).toBe(true);
    expect(allowedShopRoute("POST", "waitlist")).toBe(true);
    expect(allowedShopRoute("POST", `waitlist/${ID}/leave`)).toBe(true);
    expect(allowedShopRoute("GET", `lotteries/${ID}`)).toBe(true);
    expect(allowedShopRoute("POST", `lotteries/${ID}/register`)).toBe(true);
    expect(allowedShopRoute("POST", `lotteries/${ID}/buy`)).toBe(true);
    expect(allowedShopRoute("POST", `lotteries/${ID}/draw`)).toBe(false);
  });

  it("passes the waitlist's event, product and day only", () => {
    expect(forwardQuery(new URLSearchParams({ eventId: ID, productId: ID, instance: "2027-07-15", other: "x" }))).toBe(`?eventId=${ID}&productId=${ID}&instance=2027-07-15`);
    expect(forwardQuery(new URLSearchParams({ instance: "2027-07-15T14:00" }))).toBe("?instance=2027-07-15T14%3A00");
    expect(forwardQuery(new URLSearchParams({ instance: "../../x" }))).toBe("");
  });

  it("passes the waiting room's pass, queue token and session, and the user agent", () => {
    const h = forwardHeaders(new Headers({ "X-EPS-Pass": "v1.abc.def", "X-EPS-Queue-Token": "v1.q.s", "X-EPS-Session": "0123456789abcdef0123", "User-Agent": "Mozilla/5.0" }), "tok");
    expect(h.get("x-eps-pass")).toBe("v1.abc.def");
    expect(h.get("x-eps-queue-token")).toBe("v1.q.s");
    expect(h.get("x-eps-session")).toBe("0123456789abcdef0123");
    expect(h.get("x-eps-client-ua")).toBe("Mozilla/5.0");
    const bad = forwardHeaders(new Headers({ "X-EPS-Pass": "not a pass", "X-EPS-Session": "short" }), "tok");
    expect(bad.get("x-eps-pass")).toBeNull();
    expect(bad.get("x-eps-session")).toBeNull();
  });

  it("keeps the idempotency key and order link, drops everything else", () => {
    const h = forwardHeaders(new Headers({ "Idempotency-Key": "abcdefgh-1234", "X-Order-Token": "t.s", Cookie: "secret", "Content-Type": "application/json", Authorization: "Bearer evil" }), "tok");
    expect(h.get("authorization")).toBe("Bearer tok");
    expect(h.get("idempotency-key")).toBe("abcdefgh-1234");
    expect(h.get("x-order-token")).toBe("t.s");
    expect(h.get("cookie")).toBeNull();
    expect(forwardHeaders(new Headers({ "Idempotency-Key": "bad key!" }), "t").get("idempotency-key")).toBeNull();
    expect(forwardQuery(new URLSearchParams(`organiserId=${ID}&currency=RON&other=1`))).toBe(`?organiserId=${ID}&currency=RON`);
    expect(forwardQuery(new URLSearchParams("organiserId=a%26b"))).toBe("");
  });
});
