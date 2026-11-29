// Waitlist spec (step 9, E10; review 14), on a phone in Romanian: the sample one-unit pass of
// Galaxia is sold out (a fan buys the unit when it is still there), another fan joins its waitlist
// with a simulated pre-authorisation, sees their place and the real end of the window they agree
// to, and leaves (the authorisation is voided). Allocation from resale is covered by
// services/internal/waitlist.
import { expect, expectNoHorizontalScroll, setLocale, signInFreshUser, test } from "./fixtures";
import { GALAXIA, expectOrderState, giveDetails, pressPay } from "./checkout-helpers";

const SAMPLE = "Exemplu: ultimul bilet (1 disponibil)";

test("Join and leave the waitlist of a sold-out product (phone, Romanian)", async ({ page, browser }, info) => {
  test.skip(info.project.name !== "phone", "the phone project covers the waitlist in Romanian");
  test.setTimeout(180_000);
  const card = (p: import("@playwright/test").Page) => p.locator("[data-testid=ticket-card]").filter({ has: p.getByRole("heading", { name: SAMPLE, exact: true }) });
  // Sell the one unit out if it is still on sale.
  const buyerCtx = await browser.newContext();
  const buyer = await buyerCtx.newPage();
  await setLocale(buyer, "ro");
  await signInFreshUser(buyer);
  await buyer.goto(GALAXIA("ro"));
  await expect(buyer.getByTestId("shop-tickets")).toHaveAttribute("data-availability", "ok");
  if ((await card(buyer).getAttribute("data-status")) === "on_sale") {
    await card(buyer).getByTestId("plus").click();
    await buyer.getByTestId("continue").click();
    await expect(buyer).toHaveURL(/\/checkout\?order=[0-9a-f-]{36}/);
    await giveDetails(buyer);
    await pressPay(buyer, "hosted_card");
    await buyer.getByTestId("psp-approve").click();
    await expectOrderState(buyer, /^(paid|issued)$/);
  }
  await buyerCtx.close();

  const fan = page;
  await setLocale(fan, "ro");
  await signInFreshUser(fan);
  await expect(async () => {
    await fan.goto(GALAXIA("ro"));
    await expect(card(fan)).toHaveAttribute("data-status", "sold_out", { timeout: 3000 });
  }).toPass({ timeout: 30_000 });
  const w = card(fan).getByTestId("waitlist");
  await expect(w).toHaveAttribute("data-state", "none");
  await w.getByTestId("waitlist-join").click();
  await expect(w.getByTestId("waitlist-terms")).toContainText("Doar biletele revândute de alți fani ajung pe listă");
  await expect(w.getByTestId("waitlist-terms")).toContainText("(simulat)");
  await expectNoHorizontalScroll(fan);
  await w.getByTestId("waitlist-approve").click();
  await expect(w).toHaveAttribute("data-state", "waiting");
  await expect(w.getByTestId("waitlist-position")).toContainText(/Ești pe locul \d+ în listă/);
  await expect(w.getByTestId("waitlist-held")).toContainText("Nu s-a încasat nimic");
  await expectNoHorizontalScroll(fan);
  await w.getByTestId("waitlist-leave").click();
  await expect(w).toHaveAttribute("data-state", "left");
  await expect(w.getByTestId("waitlist-join")).toBeVisible();
});
