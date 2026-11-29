// Organiser dashboard spec (step 10, G1): the Sales screen shows paid orders, tickets, gross, fees
// and net per product, per day and per shop, with totals equal to the sum of the rows; it rises
// live (no reload) when an order is paid; the Simulated filter labels rehearsal sales.
import { desktopOnly, expect, expectNoHorizontalScroll, setLocale, test } from "./fixtures";
import { checkoutAndPay, growthEvent, guest, pick } from "./growth-helpers";

test("Sales screen: per product and day, totals equal the rows, live while open, simulated filter", async ({ page, browser }, info) => {
  test.skip(desktopOnly(info.project.name), "creates and publishes an organiser (the builder's publish is a desktop flow)");
  test.setTimeout(240_000);
  const ev = await growthEvent(page);
  const shop = `/s/${ev.brandSlug}/en/e/${ev.eventSlug}`;
  const first = await guest(browser);
  await pick(first.page, shop, 2);
  await checkoutAndPay(first.page);
  await first.ctx.close();

  await page.goto(`${ev.eventUrl}/figures`);
  await expect(page.getByTestId("total-orders")).toHaveText("1", { timeout: 20_000 });
  await expect(page.getByTestId("total-tickets")).toHaveText("2");
  const gross = await page.getByTestId("total-gross").innerText();
  const product = page.getByTestId("by-product").getByTestId("row");
  await expect(product).toHaveCount(1);
  await expect(product.first()).toContainText("General Access");
  await expect(product.first().getByTestId("row-gross")).toHaveText(gross);
  const day = page.getByTestId("by-day").getByTestId("row");
  await expect(day).toHaveCount(1);
  await expect(day.first().getByTestId("row-gross")).toHaveText(gross);
  await expect(page.getByTestId("states")).toContainText("0 declined");
  await expectNoHorizontalScroll(page);

  // A second order paid while the screen is open: the figures rise without a reload.
  const second = await guest(browser);
  await pick(second.page, shop, 1);
  await checkoutAndPay(second.page);
  await second.ctx.close();
  await expect(page.getByTestId("total-orders")).toHaveText("2", { timeout: 15_000 });
  await expect(page.getByTestId("total-tickets")).toHaveText("3");
  await expect(page.getByTestId("by-day").getByTestId("row").first().getByTestId("row-orders")).toHaveText("2");

  // The Simulated filter: off by default for a real organiser; on, the figures are labelled.
  await expect(page.getByTestId("sales-live")).toHaveAttribute("data-simulated", "off");
  await page.getByTestId("simulated-filter").check();
  await expect(page.getByTestId("simulated-label")).toBeVisible();
  await expect(page.getByTestId("total-orders")).toHaveText("2");

  // Romanian, on a phone-sized screen.
  await setLocale(page, "ro");
  await page.setViewportSize({ width: 390, height: 844 });
  await page.reload();
  await expect(page.getByTestId("by-product")).toContainText("Total");
  await expect(page.getByRole("heading", { name: "Pe produs" })).toBeVisible();
  await expectNoHorizontalScroll(page);
});
