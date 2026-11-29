// Step 10 helpers: a fresh organiser's published event, its republish after a Studio change, and a
// fan's purchase on any of its shops (card approved at the simulated provider).
import { expect, type Browser, type BrowserContextOptions, type Page } from "@playwright/test";
import { openBuilder } from "./builder-helpers";
import { expectOrderState, giveDetails, pressPay } from "./checkout-helpers";
import { publishedEvent } from "./onsale-helpers";
import { setLocale } from "./fixtures";

export async function growthEvent(page: Page) {
  const ev = await publishedEvent(page);
  const eventId = ev.eventUrl.split("/").pop()!;
  return { ...ev, eventId };
}

/** Publishes the brand's shop again (shops, questions and rules go live with it). */
export async function republish(page: Page) {
  await openBuilder(page);
  await page.getByTestId("tab-publish").click();
  await page.getByTestId("publish").click();
  await expect(page.getByTestId("publish-message")).toHaveText(/Version \d+ is live\./);
}

/** A fan in a fresh browser context (a guest), in English or Romanian. */
export async function guest(browser: Browser, locale: "en" | "ro" = "en", opts: BrowserContextOptions = {}) {
  const ctx = await browser.newContext(opts);
  const p = await ctx.newPage();
  await setLocale(p, locale);
  return { ctx, page: p };
}

/** On a shop page: picks `qty` of the first ticket card. */
export async function pick(page: Page, url: string, qty = 1) {
  await page.goto(url);
  await expect(page.getByTestId("shop-tickets")).toHaveAttribute("data-availability", "ok");
  const card = page.locator("[data-testid=ticket-card]").first();
  for (let i = 0; i < qty; i++) await card.getByTestId("plus").click();
  return card;
}

/** From a picked cart: continue, give details (optionally ticking consents) and pay by card. */
export async function checkoutAndPay(page: Page, opts: { email?: string; consent?: string } = {}) {
  await page.getByTestId("continue").click();
  await expect(page).toHaveURL(/\/checkout\?order=[0-9a-f-]{36}/);
  await expect(page.getByTestId("order-state")).toHaveAttribute("data-state", "held");
  await giveDetails(page, opts.email);
  if (opts.consent === "first") await page.locator("[data-testid^=consent-q-] input").first().check();
  else if (opts.consent) await page.getByTestId(`consent-${opts.consent}`).locator("input").check();
  await pressPay(page, "hosted_card");
  await page.getByTestId("psp-approve").click();
  await expectOrderState(page, /^(paid|issued)$/);
}
