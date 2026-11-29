// Payouts spec (step 10, A5): the owner connects a merchant account through the simulated flow
// (no bank or card details), the screen says so and that no real payment is made; a box office
// member sees the account read-only.
import { DEMO_DOMAIN, desktopOnly, expect, expectNoHorizontalScroll, onboard, setLocale, signInFreshUser, signInWithMailbox, test } from "./fixtures";

test("Owner connects (simulated); a box office member sees it read-only", async ({ page, browser }, info) => {
  test.skip(desktopOnly(info.project.name), "creates data");
  test.setTimeout(120_000);
  await setLocale(page, "en");
  await signInFreshUser(page);
  await onboard(page, { org: "Payout Org" });
  await page.goto("/studio/payouts");
  await expect(page.getByTestId("no-real-payments")).toContainText("no real payment is made");
  await expect(page.getByTestId("account-state")).toHaveAttribute("data-mode", "platform");
  await page.getByTestId("connect-own").click();
  await expect(page.getByTestId("connect-simulated")).toHaveText("Simulated provider");
  await expect(page.getByTestId("connect-form").locator("input:not([type=hidden]), select, textarea")).toHaveCount(0); // nothing is asked
  await page.getByTestId("connect-authorise").click();
  await expect(page.getByTestId("account-saved")).toHaveText("Your merchant account is connected (simulated).");
  await expect(page.getByTestId("account-state")).toHaveAttribute("data-mode", "own");
  await expect(page.getByTestId("account-state")).toContainText(/sim_acct_[a-z0-9]{12}/);
  await expectNoHorizontalScroll(page);

  // A box office member: read only.
  const door = `payouts-${Date.now()}@${DEMO_DOMAIN}`;
  await page.goto("/studio/team");
  const form = page.getByTestId("invite-form");
  await form.getByLabel("Email").fill(door);
  await form.getByLabel("Role").selectOption("box_office");
  await form.getByRole("button", { name: "Create invitation" }).click();
  const url = await page.getByTestId("invite-url").innerText();
  const ctx = await browser.newContext();
  const member = await ctx.newPage();
  await setLocale(member, "en");
  const path = new URL(url).pathname;
  await signInWithMailbox(member, door, path);
  await member.getByRole("button", { name: "Accept invitation" }).click();
  await expect(member).toHaveURL(/\/studio$/);
  await member.goto("/studio/payouts");
  await expect(member.getByTestId("account-read-only")).toBeVisible();
  await expect(member.getByTestId("connect-own")).toHaveCount(0);
  await expect(member.getByTestId("use-platform")).toHaveCount(0);
  await ctx.close();
});
