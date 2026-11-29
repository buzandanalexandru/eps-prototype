// Promoter hub spec (step 10, C6): an influencer with a 10% code and a tracked link; a fan who
// arrives through the link and types the code sees the discounted all-in price in the cart and pays
// exactly that; the leaderboard counts the sale live, the payouts list shows the commission owed and
// marks it paid (a record only); the read-only stats link shows that promoter only, until revoked.
import { desktopOnly, expect, expectNotFoundResponse, expectNoHorizontalScroll, setLocale, test } from "./fixtures";
import { checkoutAndPay, growthEvent, guest } from "./growth-helpers";
import { GALAXIA } from "./checkout-helpers";

test("Influencer Ana: code and link, the discount all-in in the cart, live leaderboard, commission and stats link", async ({ page, browser }, info) => {
  test.skip(desktopOnly(info.project.name), "creates and publishes an organiser (the builder's publish is a desktop flow)");
  test.setTimeout(240_000);
  const ev = await growthEvent(page);
  await page.goto(`${ev.eventUrl}/promoters`);
  const pf = page.getByTestId("promoter-form");
  await pf.getByTestId("promoter-name").fill("Ana");
  await pf.getByTestId("promoter-kind").selectOption("influencer");
  await pf.getByTestId("promoter-commission").fill("10");
  await pf.getByTestId("promoter-add").click();
  await expect(page.getByTestId("promoters-saved")).toHaveText("Promoter added.");
  const ana = page.locator("[data-testid=promoter][data-name=Ana]");
  await expect(ana.getByTestId("promoter-sales")).toHaveText("0 orders · 0 tickets · RON 0.00 net");
  const cf = page.getByTestId("code-form");
  await cf.getByTestId("code-code").fill("ANA10");
  await cf.getByTestId("code-promoter").selectOption({ label: "Ana" });
  await cf.getByTestId("code-off").fill("10");
  await cf.getByTestId("code-add").click();
  await expect(ana.locator("[data-testid=promoter-code][data-code=ANA10]")).toContainText("10% off");
  await ana.getByTestId("add-link").click();
  await expect(ana.getByTestId("link-url")).toHaveCount(1);
  const link = (await ana.getByTestId("link-url").innerText()).trim();
  expect(link).toMatch(new RegExp(`/s/${ev.brandSlug}/ro/e/${ev.eventSlug}\\?ref=[a-z0-9]{10}$`));
  await expectNoHorizontalScroll(page);

  // The fan arrives through Ana's link (kept 7 days), then types her code.
  const fan = await guest(browser);
  const u = new URL(link);
  await fan.page.goto(`${u.pathname.replace("/ro/", "/en/")}${u.search}`);
  await expect(fan.page.getByTestId("shop-tickets")).toHaveAttribute("data-availability", "ok");
  const card = fan.page.getByTestId("ticket-card").first();
  const toMinor = (s: string) => Number(s.replace(/[^0-9]/g, ""));
  const before = toMinor((await card.getByTestId("ticket-price").innerText()).split("\n")[0]);
  await fan.page.getByTestId("code-input").fill("ana10");
  await fan.page.getByTestId("code-apply").click();
  await expect(fan.page.getByTestId("code-applied")).toHaveAttribute("data-code", "ANA10");
  await expect(card.getByTestId("price-was")).toContainText((before / 100).toFixed(2));
  await card.getByTestId("plus").click();
  const cart = (await fan.page.getByTestId("picker-total").innerText()).trim();
  // 10% off the all-in price (rounded down to the ban); the platform fee stays as published.
  expect(toMinor(cart)).toBe(before - Math.floor(before / 10));
  await expectNoHorizontalScroll(fan.page);
  // The checkout charges exactly the cart's all-in total, with the discount on its own line.
  await checkoutAndPay(fan.page);
  await expect(fan.page.getByTestId("checkout-total")).toHaveText(cart);
  await expect(fan.page.getByTestId("checkout-discount")).toBeVisible();
  await fan.ctx.close();

  // The leaderboard counts it live (no reload) and the payouts list owes Ana 10% of its net.
  const leader = page.locator("[data-testid=leader]").first();
  await expect(leader).toContainText("Ana");
  await expect(leader.getByTestId("leader-tickets")).toHaveText("1 ticket", { timeout: 20_000 });
  await page.reload();
  await expect(ana.getByTestId("promoter-sales")).toContainText("1 order · 1 ticket");
  const owed = (await ana.getByTestId("owed").innerText()).trim();
  expect(toMinor(owed)).toBeGreaterThan(0);
  await ana.getByTestId("mark-paid").click();
  await expect(page.getByTestId("promoters-saved")).toHaveText("Marked paid (a record only: no money moved).");
  await expect(ana.getByTestId("owed")).toHaveText("RON 0.00");

  // The read-only stats link: Ana's figures only; revoked, it shows nothing.
  await ana.getByTestId("stats-link").click();
  const stats = (await page.getByTestId("stats-url").innerText()).trim();
  const viewer = await guest(browser);
  await viewer.page.goto(new URL(stats).pathname);
  await expect(viewer.page.getByTestId("promoter-stats")).toContainText("Ana: your sales");
  await expect(viewer.page.getByTestId("stats-tickets")).toHaveText("1");
  await page.locator("[data-testid=promoter][data-name=Ana]").getByTestId("revoke-stats").click();
  await expect(page.getByTestId("promoters-saved")).toHaveText("Stats link revoked.");
  expectNotFoundResponse(viewer.page);
  await viewer.page.reload();
  await expect(viewer.page.getByTestId("promoter-stats")).toHaveCount(0);
  await viewer.ctx.close();
});

test("The code field on a phone in Romanian: a wrong code is refused, the prices stay", async ({ page }) => {
  await setLocale(page, "ro");
  await page.goto(GALAXIA("ro"));
  await expect(page.getByTestId("shop-tickets")).toHaveAttribute("data-availability", "ok");
  const price = await page.getByTestId("ticket-card").first().getByTestId("ticket-price").innerText();
  await expect(page.getByTestId("code-form")).toContainText("Ai un cod?");
  await page.getByTestId("code-input").fill("NU-EXISTA");
  await page.getByTestId("code-apply").click();
  await expect(page.getByTestId("code-message")).toHaveText("Acest cod nu este valabil pentru acest eveniment.");
  await expect(page.getByTestId("ticket-card").first().getByTestId("ticket-price")).toHaveText(price);
  await expect(page.getByTestId("price-was")).toHaveCount(0);
  await expectNoHorizontalScroll(page);
});
