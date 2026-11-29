// Sales channels spec (step 10, B11): a second, access-only shop on the same event; it lists no
// public products and asks for its access code, which unlocks a hidden product that no other shop
// sells (review #7); the order records the shop, and the Sales screen splits figures by shop. The
// main shop is unchanged and never shows the hidden product.
import { desktopOnly, expect, expectNoHorizontalScroll, test } from "./fixtures";
import { checkoutAndPay, growthEvent, guest, pick, republish } from "./growth-helpers";

test("VIP shop on the same event: access code, its own products, the sale recorded per shop", async ({ page, browser }, info) => {
  test.skip(desktopOnly(info.project.name), "creates and publishes an organiser (the builder's publish is a desktop flow)");
  test.setTimeout(240_000);
  const ev = await growthEvent(page);
  // A hidden VIP product: only an access code unlocks it.
  await page.goto(`${ev.eventUrl}/products`);
  await page.getByLabel("Product type").selectOption("pass");
  await page.getByRole("button", { name: "Add product" }).click();
  const pf = page.getByTestId("product-form");
  await pf.getByLabel("Name (Romanian)").fill("Acces VIP");
  await pf.getByLabel("Name (English)").fill("VIP access");
  await pf.getByLabel("Zone").fill("Arena");
  await pf.getByLabel(/^Price/).fill("900");
  await pf.getByLabel("Capacity pool").selectOption({ label: "Arena" });
  await pf.getByLabel("Visible in the shop").uncheck();
  await pf.getByRole("button", { name: "Create product" }).click();
  await expect(page).toHaveURL(/\/products\/[0-9a-f-]{36}$/);
  await page.goto(`${ev.eventUrl}/shops`);
  await expect(page.getByTestId("shop-list")).toContainText("No extra shops yet.");
  const form = page.getByTestId("shop-form");
  await form.getByTestId("shop-slug").fill("vip");
  await form.getByTestId("shop-name-ro").fill("Zona VIP");
  await form.getByTestId("shop-name-en").fill("VIP area");
  // An access-only shop lists no public products.
  await form.getByTestId("shop-access-code").check();
  await form.getByRole("button", { name: "Add shop" }).click();
  const row = page.locator("[data-testid=shop-row][data-shop=vip]");
  await expect(row).toBeVisible();
  await expect(row.getByTestId("shop-path")).toHaveText(`/s/${ev.brandSlug}/ro/e/${ev.eventSlug}/vip`);
  await expect(row.getByTestId("shop-access")).toBeVisible();
  await expectNoHorizontalScroll(page);
  // Its access code (Promoters tab), then the shop goes live with the next publish.
  await page.goto(`${ev.eventUrl}/promoters`);
  const code = page.getByTestId("code-form");
  await code.getByTestId("code-code").fill("VIPPASS1");
  await code.getByTestId("code-kind").selectOption("access");
  await code.getByTestId("code-shop").selectOption("vip");
  await code.getByLabel("VIP access").check();
  await code.getByTestId("code-add").click();
  await expect(page.getByTestId("promoters-saved")).toHaveText("Code added.");
  await expect(page.locator("[data-testid=plain-code][data-code=VIPPASS1]")).toContainText("access to the vip shop");
  await republish(page);

  const fan = await guest(browser);
  const vip = `/s/${ev.brandSlug}/en/e/${ev.eventSlug}/vip`;
  await fan.page.goto(vip);
  await expect(fan.page.getByTestId("shop-channel")).toHaveText("Shop: VIP area");
  await expect(fan.page.getByTestId("shop-needs-code")).toBeVisible();
  await expect(fan.page.getByTestId("ticket-card")).toHaveCount(0);
  // No price in the header before the code either.
  await expect(fan.page.getByTestId("from-price")).toHaveCount(0);
  await fan.page.getByTestId("code-input").fill("wrong-code");
  await fan.page.getByTestId("code-apply").click();
  await expect(fan.page.getByTestId("code-message")).toHaveText("This code is not valid for this event.");
  await fan.page.getByTestId("code-input").fill("vippass1");
  await fan.page.getByTestId("code-apply").click();
  await expect(fan.page.getByTestId("code-applied")).toHaveAttribute("data-code", "VIPPASS1");
  await expect(fan.page.getByTestId("ticket-card")).toHaveCount(1);
  await expect(fan.page.getByTestId("ticket-card").first()).toContainText("VIP access");
  await expectNoHorizontalScroll(fan.page);
  await fan.page.getByTestId("ticket-card").first().getByTestId("plus").click();
  await checkoutAndPay(fan.page);
  await fan.ctx.close();

  // The main shop is unchanged: no shop name, no code needed.
  const other = await guest(browser);
  await pick(other.page, `/s/${ev.brandSlug}/en/e/${ev.eventSlug}`);
  await expect(other.page.getByTestId("shop-channel")).toHaveCount(0);
  await expect(other.page.getByTestId("ticket-card")).toHaveCount(1);
  await expect(other.page.getByTestId("shop-tickets")).not.toContainText("VIP access");
  await expect(other.page.getByTestId("shop-needs-code")).toHaveCount(0);
  await checkoutAndPay(other.page);
  await other.ctx.close();

  // Sales per shop: one order in the main shop, one in VIP.
  await page.goto(`${ev.eventUrl}/figures`);
  const byShop = page.getByTestId("by-shop");
  await expect(byShop.locator("[data-testid=row][data-key=vip] [data-testid=row-orders]")).toHaveText("1", { timeout: 20_000 });
  await expect(byShop.locator("[data-testid=row][data-key=''] [data-testid=row-orders]")).toHaveText("1");
  await expect(byShop.locator("[data-testid=row][data-key=vip]")).toContainText("VIP area");
});
