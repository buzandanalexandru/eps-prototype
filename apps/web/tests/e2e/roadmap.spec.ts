// scale-proof "Refunds named as next": /roadmap in RO and EN; refunds and cancellation first under
// Next with their reason, the cut and out-of-scope items in their own sections, no links to screens.
import { expect, expectNoHorizontalScroll, setLocale, test } from "./fixtures";

const copy = {
  en: { title: "Roadmap", refunds: "Refunds and cancellation", why: "It follows the payment flow", limits: "Known limits (prototype)" },
  ro: { title: "Plan de dezvoltare", refunds: "Rambursări și anulări", why: "Vine după fluxul de plată", limits: "Limite cunoscute (prototip)" },
} as const;

for (const locale of ["en", "ro"] as const) {
  test(`roadmap in ${locale}: refunds next, cut and out-of-scope items apart, no screen links`, async ({ page }) => {
    const c = copy[locale];
    await setLocale(page, locale);
    const res = await page.goto("/roadmap");
    expect(res?.status()).toBe(200);
    await expect(page.getByRole("heading", { level: 1 })).toHaveText(c.title);
    const next = page.getByTestId("roadmap-next");
    await expect(next.locator("li").first()).toContainText(c.refunds);
    await expect(page.getByTestId("roadmap-item-G6")).toContainText(c.why);
    for (const id of ["B8", "B9", "D10", "F9", "G7", "H4"]) await expect(page.getByTestId("roadmap-cut").getByTestId(`roadmap-item-${id}`)).toBeVisible();
    for (const id of ["J1", "J2", "J3", "J4"]) await expect(page.getByTestId("roadmap-out").getByTestId(`roadmap-item-${id}`)).toBeVisible();
    await expect(page.getByTestId("roadmap-limits")).toContainText(c.limits);
    await expect(page.locator("main a")).toHaveCount(0);
    await expectNoHorizontalScroll(page);
  });
}
