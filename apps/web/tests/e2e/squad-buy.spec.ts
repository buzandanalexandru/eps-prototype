// Squad buy spec (step 8, Act 3): the leader holds tickets for four, pays their own share and
// shares a link per spot; friends on their own phones pay their shares (one in Romanian), the leader
// covers the last spot and that friend claims the ticket; each friend holds and names their own
// ticket, and the leader's page follows the payments live.
import { devices, type Browser, type BrowserContext, type Page } from "@playwright/test";
import { expect, expectNoHorizontalScroll, onboard, signInFreshUser, test, uniqueSlug } from "./fixtures";
import { createSellableEvent } from "./shop-helpers";
import { openBuilder } from "./builder-helpers";
import { GALAXIA, expectOrderState, giveDetails, pressPay } from "./checkout-helpers";
import { nameTicket } from "./ticket-helpers";

/** A phone of its own (a fresh context: its own guest identity), failing on console errors. */
async function phone(browser: Browser, errors: string[], locale: "en" | "ro" = "en"): Promise<{ ctx: BrowserContext; page: Page }> {
  const ctx = await browser.newContext({ ...devices["Pixel 7"], baseURL: test.info().project.use.baseURL, locale: locale === "ro" ? "ro-RO" : "en-GB" });
  const page = await ctx.newPage();
  page.on("console", (m) => {
    if (m.type() === "error") errors.push(m.text());
  });
  page.on("pageerror", (e) => errors.push(e.message));
  return { ctx, page };
}

/** On the leader's squad page: the link of a spot. */
async function linkOf(page: Page, seat: number): Promise<string> {
  const v = await page.getByTestId(`squad-link-${seat}`).inputValue();
  expect(v).toMatch(/\/squad\?join=[A-Za-z0-9_-]{22}$/);
  return new URL(v).pathname + new URL(v).search;
}

/** A friend opens their link, gives a first name and pays their share by card. Returns the order id. */
async function friendPays(page: Page, link: string, name: string, locale: "en" | "ro" = "en") {
  await page.goto(link.replace(/^\/s\/nibiru\/(en|ro)\//, `/s/nibiru/${locale}/`));
  await expect(page.getByTestId("squad-page")).toHaveAttribute("data-ready", "1");
  await expect(page.getByTestId("squad-join-form")).toBeVisible();
  await page.getByTestId("squad-join-name").fill(name);
  await page.getByTestId("squad-pay-my-share").click();
  await expect(page).toHaveURL(/\/checkout\?order=[0-9a-f-]{36}/);
  await expect(page.getByTestId("order-squad")).toBeVisible();
  const id = new URL(page.url()).searchParams.get("order")!;
  await giveDetails(page);
  await pressPay(page, "hosted_card");
  await page.getByTestId("psp-approve").click();
  await expectOrderState(page, /^(paid|issued)$/);
  return id;
}

test("Squad of four: two friends pay, the leader covers one who then claims, each names their own ticket", async ({ page, browser }, info) => {
  test.skip(info.project.name !== "desktop", "one leader on desktop with three friends on phones");
  test.setTimeout(240_000);
  const errors: string[] = [];
  const contexts: BrowserContext[] = [];
  try {
    // The leader picks 4 General Access passes and buys as a squad.
    await page.goto(GALAXIA("en"));
    await expect(page.getByTestId("shop-tickets")).toHaveAttribute("data-availability", "ok");
    const ga = page.locator("[data-testid=ticket-card]").filter({ has: page.getByRole("heading", { name: "General Access", exact: true }) });
    for (let i = 0; i < 4; i++) await ga.getByTestId("plus").click();
    await page.getByTestId("squad-buy").click();
    await expect(page).toHaveURL(/\/squad\?start=1/);
    await expect(page.getByTestId("squad-page")).toHaveAttribute("data-ready", "1");
    await expect(page.getByTestId("squad-start-title")).toHaveText("Start a squad of 4");
    await expect(page.getByTestId("squad-start-rules")).toContainText("never charged to you");
    await page.getByTestId("squad-leader-name").fill("Ana");
    await page.getByTestId("squad-start-button").click();
    // The leader's own share first, on the normal checkout.
    await expect(page).toHaveURL(/\/checkout\?order=[0-9a-f-]{36}/);
    await expect(page.getByTestId("order-squad")).toBeVisible();
    await giveDetails(page);
    await pressPay(page, "hosted_card");
    await page.getByTestId("psp-approve").click();
    await expectOrderState(page, /^(paid|issued)$/);
    await page.getByTestId("order-squad-link").click();
    await expect(page.getByTestId("squad-board")).toHaveAttribute("data-role", "leader");
    const summary = page.getByTestId("squad-summary");
    await expect(summary).toHaveAttribute("data-state", "active", { timeout: 15_000 });
    await expect(summary).toHaveAttribute("data-paid", "1");
    await expect(page.getByTestId("squad-progress")).toHaveText("1 of 4 paid");
    const links = [await linkOf(page, 2), await linkOf(page, 3), await linkOf(page, 4)];
    await expectNoHorizontalScroll(page);

    // Friend 1 opens the link on their phone without an account: event, leader, share, deadline, progress.
    const f1 = await phone(browser, errors);
    contexts.push(f1.ctx);
    await f1.page.goto(links[0]);
    await expect(f1.page.getByTestId("squad-invite-title")).toHaveText("Ana kept a spot for you");
    await expect(f1.page.getByTestId("squad-event")).toHaveText("Galaxia 2027");
    await expect(f1.page.getByTestId("squad-share-price")).toContainText("RON");
    await expect(f1.page.getByTestId("squad-timer")).toContainText(/Time left: \d+:\d{2}/);
    await expect(f1.page.getByTestId("squad-progress")).toHaveText("1 of 4 paid");
    await expect(f1.page.getByTestId("squad-deadline-rule")).toContainText("unpaid spots go back on sale");
    // The token leaves the address once read (review sec L2).
    await expect(f1.page).toHaveURL(/\/squad\?invite=1$/);
    await expectNoHorizontalScroll(f1.page);
    const o1 = await friendPays(f1.page, links[0], "Bo");
    // The leader's page follows within 5 seconds, without a reload.
    await expect(summary).toHaveAttribute("data-paid", "2", { timeout: 5_000 });
    await expect(page.locator('[data-testid=squad-seat][data-seat="2"]')).toContainText("Bo");

    // Friend 2 pays from the Romanian shop: labels, the countdown and the price in Romanian.
    const f2 = await phone(browser, errors, "ro");
    contexts.push(f2.ctx);
    await f2.page.goto(links[1].replace("/s/nibiru/en/", "/s/nibiru/ro/"));
    await expect(f2.page.getByTestId("squad-invite-title")).toHaveText("Ana ți-a păstrat un loc");
    await expect(f2.page.getByTestId("squad-share-price")).toContainText(/Partea ta: [\d.]+,\d{2}\sRON/);
    await expect(f2.page.getByTestId("squad-timer")).toContainText(/Timp rămas: \d+:\d{2}/);
    await expect(f2.page.getByTestId("squad-progress")).toHaveText("2 din 4 plătite");
    await expect(f2.page.getByTestId("squad-pay-my-share")).toHaveText("Plătește partea mea");
    await friendPays(f2.page, links[1], "Cy", "ro");
    await expect(summary).toHaveAttribute("data-paid", "3", { timeout: 5_000 });

    // The leader covers the last spot and pays it.
    await page.getByTestId("squad-cover-4").click();
    await expect(page).toHaveURL(/\/checkout\?order=[0-9a-f-]{36}/);
    await giveDetails(page);
    await pressPay(page, "hosted_card");
    await page.getByTestId("psp-approve").click();
    await expectOrderState(page, /^(paid|issued)$/);
    await page.getByTestId("order-squad-link").click();
    await expect(page.getByTestId("squad-summary")).toHaveAttribute("data-state", "complete", { timeout: 15_000 });
    await expect(page.locator('[data-testid=squad-seat][data-seat="4"]')).toHaveAttribute("data-status", "covered");

    // The cover gave spot 4 a fresh link only the leader sees; the leader sends it to friend 3.
    const claimLink = await linkOf(page, 4);
    expect(claimLink).not.toBe(links[2]);
    // Friend 3 signs in, opens it and asks for the ticket; the leader gives it.
    const f3 = await phone(browser, errors);
    contexts.push(f3.ctx);
    await signInFreshUser(f3.page);
    await f3.page.goto(claimLink);
    await expect(f3.page.getByTestId("squad-claim")).toBeVisible();
    await f3.page.getByTestId("squad-claim-name").fill("Dan");
    await f3.page.getByTestId("squad-claim-button").click();
    await expect(f3.page.getByTestId("squad-claim-pending")).toContainText("You asked Ana for the ticket");
    await expect(page.getByTestId("squad-claim-request-4")).toContainText("Dan wants this ticket.", { timeout: 15_000 });
    await expect(async () => {
      await page.getByTestId("squad-give-4").click();
      await expect(page.locator('[data-testid=squad-seat][data-seat="4"]')).toHaveAttribute("data-status", "claimed", { timeout: 3_000 });
    }).toPass({ timeout: 45_000 }); // the ticket may still be issuing
    await expect(f3.page.getByTestId("squad-claimed")).toBeVisible({ timeout: 15_000 });
    await f3.page.getByTestId("squad-open-wallet").click();
    await expect(f3.page).toHaveURL(/\/wallet/);
    await expect(f3.page.getByTestId("trip-item")).toHaveCount(1, { timeout: 30_000 });
    const claimed = await f3.page.getByTestId("trip-item").first().getAttribute("data-ticket-id");
    await f3.page.goto(`/wallet/tickets/${claimed}`);
    await nameTicket(f3.page, "Dan Friend");

    // Friend 1 (a guest) names their own ticket from their order.
    await f1.page.goto(`/s/nibiru/en/checkout?order=${o1}`);
    await expect(f1.page.getByTestId("order-state")).toHaveAttribute("data-state", "issued", { timeout: 30_000 });
    await f1.page.getByTestId("open-tickets").click();
    await expect(f1.page.getByTestId("live-ticket")).toHaveCount(1);
    await nameTicket(f1.page, "Bo Friend");
    await expectNoHorizontalScroll(f1.page);
    // The leader's page shows names and states only.
    await page.reload();
    await expect(page.locator('[data-testid=squad-seat][data-seat="2"]')).toContainText("Bo");
    await expect(page.getByTestId("squad-board")).not.toContainText("example.test");
  } finally {
    for (const c of contexts) await c.close();
  }
  expect(errors, "console errors on the friends' phones").toEqual([]);
});

test("A seat link that is not valid shows nothing of the squad", async ({ page }) => {
  await page.goto("/s/nibiru/en/squad?join=AAAAAAAAAAAAAAAAAAAAAA");
  await expect(page.getByTestId("squad-not-found")).toHaveText("This squad link is not valid.");
  await expectNoHorizontalScroll(page);
});

test("The organiser switches squad buy and sets its window per event in Studio; the shop follows the publish", async ({ page, browser }, info) => {
  test.skip(info.project.name !== "desktop", "a Studio form: one project is enough");
  test.setTimeout(180_000);
  await signInFreshUser(page);
  const { brandSlug } = await onboard(page);
  const eventSlug = uniqueSlug("squad");
  const { eventUrl } = await createSellableEvent(page, eventSlug);
  await page.goto(eventUrl);
  // New events start with squad buy on, for 30 minutes.
  await expect(page.getByTestId("squad-summary")).toHaveText("On · squads hold their seats for 30 minutes");
  const form = page.getByTestId("squad-form");
  await form.locator("input[name=squadWindow]").fill("5");
  await form.getByRole("button", { name: "Save squad buy" }).click();
  await expect(form.getByTestId("error-windowMinutes")).toBeVisible();
  await form.locator("input[name=squadWindow]").fill("45");
  await form.getByTestId("squad-enabled").uncheck();
  await form.getByRole("button", { name: "Save squad buy" }).click();
  await expect(page.getByTestId("squad-summary")).toHaveText("Off");
  await page.reload();
  await expect(page.getByTestId("squad-enabled")).not.toBeChecked();
  await expect(page.getByTestId("squad-window")).toHaveValue("45");
  // Published off: the shop offers no squad (rules.squad is not in the snapshot).
  const pick = async (fan: Page) => {
    // Right after a publish the cached page may still be the previous version for one request.
    await expect(async () => {
      await fan.goto(`/s/${brandSlug}/en/e/${eventSlug}`);
      await expect(fan.getByTestId("shop-tickets")).toHaveAttribute("data-availability", "ok", { timeout: 3_000 });
    }).toPass({ timeout: 30_000 });
    const ga = fan.locator("[data-testid=ticket-card]").filter({ has: fan.getByRole("heading", { name: "General Access", exact: true }) });
    for (let i = 0; i < 2; i++) await ga.getByTestId("plus").click();
    await expect(fan.getByTestId("continue")).toBeVisible();
  };
  await openBuilder(page);
  await page.getByTestId("tab-publish").click();
  await page.getByTestId("publish").click();
  await expect(page.getByTestId("publish-message")).toHaveText("Version 1 is live.");
  const fan = await (await browser.newContext()).newPage();
  await pick(fan);
  await expect(fan.getByTestId("squad-buy")).toHaveCount(0);
  // Switched on and published again: the next version carries squad buy and its window.
  await page.goto(eventUrl);
  await page.getByTestId("squad-form").getByTestId("squad-enabled").check();
  await page.getByTestId("squad-form").getByRole("button", { name: "Save squad buy" }).click();
  await expect(page.getByTestId("squad-summary")).toHaveText("On · squads hold their seats for 45 minutes");
  await openBuilder(page);
  await page.getByTestId("tab-publish").click();
  await page.getByTestId("publish").click();
  await expect(page.getByTestId("publish-message")).toContainText("is live");
  await pick(fan);
  await expect(fan.getByTestId("squad-buy")).toBeVisible();
  await fan.getByTestId("squad-buy").click();
  await expect(fan.getByTestId("squad-start-rules")).toContainText("45 minutes");
  await fan.context().close();
});
