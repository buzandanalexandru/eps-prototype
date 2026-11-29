// Lottery spec (step 9, E9, Thin): the organiser creates a lottery in EPS Studio and its public page
// shows the window, that registration does not guarantee a ticket, and the seed's commitment; a fan
// registers once; the organiser ends it again (its product goes back on normal sale). The draw,
// its verification and the access codes are covered by services/internal/lottery.
import { expect, expectNoHorizontalScroll, signInDemoOrganiser, signInFreshUser, test } from "./fixtures";

test("Create a lottery, open its page and register once", async ({ page, browser }, info) => {
  test.setTimeout(120_000);
  await signInDemoOrganiser(page);
  await page.goto("/studio/events");
  await page.getByRole("link", { name: "Galaxia 2027" }).first().click();
  await expect(page.getByTestId("event-title")).toContainText("Galaxia 2027");
  await page.getByRole("link", { name: "Lottery" }).click();
  const form = page.getByTestId("lottery-create");
  const name = `E2E lottery ${Date.now().toString(36)}`;
  await form.getByLabel("Name").fill(name);
  // One live lottery per product (review 9): the two projects run at once, on different products.
  await form.getByLabel("Product").selectOption({ label: info.project.name === "phone" ? "Golden Circle" : "Ultra VIP" });
  await form.getByRole("button", { name: "Create the lottery" }).click();
  const row = page.locator("li").filter({ hasText: name });
  await expect(row.getByTestId("lottery-row")).toHaveAttribute("data-state", "open");
  await expectNoHorizontalScroll(page);
  const href = (await row.getByTestId("lottery-open-page").getAttribute("href"))!;
  try {
    const ctx = await browser.newContext();
    const fan = await ctx.newPage();
    await signInFreshUser(fan);
    await fan.goto(href.replace("/ro/", "/en/"));
    await expect(fan.getByTestId("lottery")).toHaveAttribute("data-state", "open");
    await expect(fan.getByTestId("lottery-commitment")).toContainText(/[0-9a-f]{64}/);
    await expect(fan.getByTestId("lottery")).toContainText("Registering does not guarantee a ticket");
    await expect(fan.getByTestId("lottery-window")).toBeVisible();
    await expectNoHorizontalScroll(fan);
    await fan.getByTestId("lottery-register").click();
    await expect(fan.getByTestId("lottery-registered")).toContainText("You are registered for 1 ticket.");
    await fan.reload();
    await expect(fan.getByTestId("lottery-registered")).toBeVisible();
    await expect(fan.getByTestId("lottery-register")).toHaveCount(0);
    await ctx.close();
  } finally {
    await row.getByTestId("lottery-end").click();
    await expect(page.locator("li").filter({ hasText: name }).getByTestId("lottery-row")).toHaveAttribute("data-state", "ended");
  }
});
