// Resale spec (step 9, F6): a fan lists a named Galaxia pass at no more than its face value with the
// payout shown before listing; another fan sees it on the storefront next to its face value, buys it
// through the normal checkout and names it; the seller sees "Sold" and the payout; at the door the
// seller's old code is refused as transferred or replaced and the buyer's new code admitted. Also a
// free transfer by link, accepted by a friend.
import type { Browser, Page } from "@playwright/test";
import { expect, expectNoHorizontalScroll, setLocale, signInDemoOrganiser, signInFreshUser, test } from "./fixtures";
import { GALAXIA, expectOrderState, giveDetails, pressPay } from "./checkout-helpers";
import { buyGalaxia, currentCode, nameTicket, walletTickets } from "./ticket-helpers";

/** A fan in their own browser holding one named Galaxia pass, open on its live ticket page. */
async function holder(browser: Browser, name: string, locale: "en" | "ro" = "en") {
  const ctx = await browser.newContext();
  const page = await ctx.newPage();
  await setLocale(page, locale);
  await signInFreshUser(page);
  await buyGalaxia(page);
  const [id] = await walletTickets(page);
  const eventId = (await page.getByTestId("trip-event").first().getAttribute("data-event-id"))!;
  await page.goto(`/wallet/tickets/${id}`);
  await nameTicket(page, name);
  return { ctx, page, id, eventId };
}

async function prepareDoor(page: Page, eventId: string) {
  await signInDemoOrganiser(page);
  await page.goto(`/door/${eventId}`);
  await page.getByTestId("door-gate").fill("Gate R");
  await page.getByTestId("door-prepare").click();
  await expect(page.getByTestId("door-ready")).toBeVisible({ timeout: 30_000 });
}

async function scan(page: Page, code: string) {
  await page.getByTestId("door-code-input").fill(code);
  await page.getByTestId("door-check").click();
  return page.getByTestId("door-result");
}

test("Resale at face value: payout preview, storefront section, reissue, old code refused at the door", async ({ page, browser }, info) => {
  test.setTimeout(240_000);
  const seller = await holder(browser, "Ana Pop");
  const old = await currentCode(seller.page);
  const oldAt = Date.now();
  // Seller: the payout before listing (280 RON with the 15 RON resale fee: 265 RON).
  await seller.page.getByTestId("sell").click();
  await expect(seller.page.getByTestId("sell-price")).toHaveValue("552.48"); // the face value, the most it may be listed for
  await seller.page.getByTestId("sell-price").fill("600");
  await expect(seller.page.getByTestId("price-invalid")).toBeVisible();
  await expect(seller.page.getByTestId("sell-confirm")).toBeDisabled();
  await seller.page.getByTestId("sell-price").fill("280");
  await expect(seller.page.getByTestId("buyer-pays")).toContainText("280.00");
  await expect(seller.page.getByTestId("you-receive")).toContainText("265.00");
  await expectNoHorizontalScroll(seller.page);
  await seller.page.getByTestId("sell-confirm").click();
  await expect(seller.page.getByTestId("listed")).toBeVisible();
  const listingId = (await seller.page.getByTestId("listed").getAttribute("data-listing-id"))!;
  await expect(seller.page.getByTestId("listed-price")).toContainText("265.00");
  await expect(seller.page.getByTestId("live-code")).toHaveCount(0); // paused while listed

  // Buyer: the storefront's resale section shows the ticket with its face value.
  const buyerCtx = await browser.newContext();
  const buyer = await buyerCtx.newPage();
  await signInFreshUser(buyer);
  await buyer.goto(GALAXIA());
  await expect(buyer.getByTestId("shop-tickets")).toHaveAttribute("data-availability", "ok");
  const ga = buyer.locator("[data-testid=ticket-card]").filter({ has: buyer.getByRole("heading", { name: "General Access", exact: true }) });
  const row = ga.locator(`[data-testid=resale-listing][data-listing="${listingId}"]`);
  await expect(row).toBeVisible({ timeout: 20_000 });
  await expect(row.getByTestId("resale-price")).toContainText("280.00");
  await expect(row.getByTestId("resale-face")).toContainText("Face value");
  await expect(row.getByTestId("resale-face")).toContainText("552.48");
  await expectNoHorizontalScroll(buyer);
  await row.getByTestId("resale-buy").click();
  await expect(buyer).toHaveURL(/\/checkout\?order=[0-9a-f-]{36}/);
  await expect(buyer.getByTestId("order-kind-note")).toHaveAttribute("data-kind", "resale");
  await giveDetails(buyer);
  await pressPay(buyer, "hosted_card");
  await buyer.getByTestId("psp-approve").click();
  await expectOrderState(buyer, "issued");
  // The buyer holds it now, asked to name it, then gets a new code.
  await buyer.goto(`/wallet/tickets/${seller.id}`);
  await nameTicket(buyer, "Dan Ionescu");
  const fresh = await currentCode(buyer);
  expect(fresh.code).not.toBe(old.code);

  // Seller: the ticket page says sold, the wallet shows the payout.
  await seller.page.goto(`/wallet/tickets/${seller.id}`);
  await expect(seller.page.getByTestId("ticket-moved")).toHaveAttribute("data-reason", "sold");
  await seller.page.goto("/wallet");
  await expect(seller.page.getByTestId("moved-ticket").first()).toHaveAttribute("data-reason", "sold");
  await expect(seller.page.getByTestId("moved-ticket").first()).toContainText("265.00");

  // At the door (a synced device, the phone project): the seller's old code is refused, the
  // buyer's admitted.
  if (info.project.name !== "desktop") {
    await prepareDoor(page, seller.eventId);
    // Review 4: past two code windows (15 s each), so the old code is out of its time window too;
    // the door still says "replaced", never "expired".
    const wait = 3 * 15_000 + 1_000 - (Date.now() - oldAt);
    if (wait > 0) await page.waitForTimeout(wait);
    const r = await scan(page, old.code);
    await expect(r).toHaveAttribute("data-ok", "false");
    await expect(r).toHaveAttribute("data-reason", "replaced");
    await expect(r).toContainText("This ticket was transferred or replaced");
    await expect(r).toBeHidden({ timeout: 5000 });
    await page.waitForTimeout(500);
    const ok = await scan(page, (await currentCode(buyer)).code);
    await expect(ok).toHaveAttribute("data-ok", "true");
    await expectNoHorizontalScroll(page);
  }
  await seller.ctx.close();
  await buyerCtx.close();
});

test("Transfer to a friend by link (in Romanian): the friend accepts and the sender's ticket moves", async ({ browser }, info) => {
  test.skip(info.project.name === "phone", "one project is enough for the transfer flow");
  test.setTimeout(180_000);
  const sender = await holder(browser, "Ion Pop", "ro");
  await sender.page.getByTestId("transfer").click();
  await sender.page.getByTestId("transfer-create").click();
  const link = await sender.page.getByTestId("transfer-link").inputValue();
  expect(link).toMatch(/\/transfer\/[A-Za-z0-9_-]{22}$/);
  await expect(sender.page.getByTestId("transfer-pending")).toBeVisible();
  await expect(sender.page.getByTestId("transfer-pending")).toContainText("Transfer în așteptarea prietenului tău");
  const friendCtx = await browser.newContext();
  const friend = await friendCtx.newPage();
  await setLocale(friend, "ro");
  await signInFreshUser(friend);
  await friend.goto(new URL(link).pathname);
  await expect(friend.getByTestId("transfer-page")).toHaveAttribute("data-state", "pending");
  await expect(friend.getByTestId("transfer-product")).toContainText("General Access");
  await expectNoHorizontalScroll(friend);
  await friend.getByTestId("transfer-accept").click();
  await expect(friend).toHaveURL(new RegExp(`/wallet/tickets/${sender.id}$`));
  await expect(friend.getByTestId("name-form")).toBeVisible();
  // The link opened again says it was accepted; the sender's ticket has moved.
  await friend.goto(new URL(link).pathname);
  await expect(friend.getByTestId("transfer-accepted")).toBeVisible();
  await sender.page.goto(`/wallet/tickets/${sender.id}`);
  await expect(sender.page.getByTestId("ticket-moved")).toHaveAttribute("data-reason", "transferred");
  await sender.ctx.close();
  await friendCtx.close();
});

test("Upgrade GA to VIP: the all-in price on the ticket, paid on the checkout, the ticket becomes VIP with its name", async ({ browser }, info) => {
  test.skip(info.project.name === "phone", "one project is enough for the upgrade flow");
  test.setTimeout(180_000);
  const fan = await holder(browser, "Maria Pop");
  const up = fan.page.getByTestId("upgrade");
  await expect(up).toHaveCount(1);
  await expect(up).toContainText("VIP");
  await expect(up).toContainText("430.00"); // VIP 962.48 all-in − 552.48 face value + 20.00 fee
  await expectNoHorizontalScroll(fan.page);
  await up.click();
  await expect(fan.page).toHaveURL(/\/checkout\?order=[0-9a-f-]{36}/);
  await expect(fan.page.getByTestId("order-kind-note")).toHaveAttribute("data-kind", "upgrade");
  await giveDetails(fan.page);
  await pressPay(fan.page, "hosted_card");
  await fan.page.getByTestId("psp-approve").click();
  await expectOrderState(fan.page, "issued");
  await fan.page.goto(`/wallet/tickets/${fan.id}`);
  await expect(fan.page.getByTestId("ticket-product")).toHaveText("VIP");
  await expect(fan.page.getByTestId("ticket-holder")).toContainText("Maria Pop");
  await expect(fan.page.getByTestId("live-code")).toBeVisible({ timeout: 15_000 });
  await fan.ctx.close();
});
