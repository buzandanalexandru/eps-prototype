// Marketplace spec (step 10, A4): one public page with every listed organiser's published events,
// each linking to its own shop; drafts and unlisted organisers never appear, and listing is opt-in; the sample events
// carry the sample data label (RO and EN, phone and desktop).
import { desktopOnly, expect, expectNoHorizontalScroll, setLocale, test } from "./fixtures";
import { growthEvent } from "./growth-helpers";

test("Events of two organisers, sample label, links to each shop", async ({ page }) => {
  for (const locale of ["en", "ro"] as const) {
    await setLocale(page, locale);
    await page.goto("/marketplace");
    const nibiru = page.locator("[data-testid=market-card][data-brand=nibiru]").first();
    await expect(nibiru).toBeVisible();
    await expect(nibiru.getByTestId("market-sample")).toHaveText(locale === "ro" ? "Date de exemplu" : "Sample data");
    await expect(nibiru.getByTestId("market-link")).toHaveAttribute("href", /^\/s\/nibiru\//);
    await expect(page.locator("[data-testid=market-card][data-brand=sunwave-festival]").first()).toBeVisible();
    await expectNoHorizontalScroll(page);
  }
});

test("A fresh organiser is unlisted until it opts in; listed, its event appears; unlisted again, it does not", async ({ page }, info) => {
  test.skip(desktopOnly(info.project.name), "creates and publishes an organiser (the builder's publish is a desktop flow)");
  test.setTimeout(180_000);
  const ev = await growthEvent(page);
  const card = page.locator(`[data-testid=market-card][data-event="${ev.eventId}"]`);
  // Listing is opt-in (review #13): a new organiser is not on the marketplace.
  await page.goto("/marketplace");
  await expect(page.locator("[data-testid=market-card]").first()).toBeVisible();
  await expect(card).toHaveCount(0);
  await page.goto("/studio");
  await expect(page.getByTestId("marketplace-listed")).toHaveAttribute("data-listed", "no");
  await page.getByTestId("marketplace-toggle").click();
  await expect(page.getByTestId("marketplace-listed")).toHaveAttribute("data-listed", "yes");
  await page.goto("/marketplace");
  await expect(card).toBeVisible();
  await expect(card.getByTestId("market-sample")).toHaveCount(0);
  await expect(card.getByTestId("market-link")).toHaveAttribute("href", new RegExp(`^/s/${ev.brandSlug}/`));
  await page.goto("/studio");
  await page.getByTestId("marketplace-toggle").click();
  await expect(page.getByTestId("marketplace-listed")).toHaveAttribute("data-listed", "no");
  await page.goto("/marketplace");
  await expect(page.locator(`[data-testid=market-card][data-event="${ev.eventId}"]`)).toHaveCount(0);
});
