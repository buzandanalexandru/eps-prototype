// Spec ai-concierge (step 11, H2): on the sample Galaxia shop a fan asks for a plan, gets a suggested
// cart labelled as an AI suggestion (RO and EN), and confirms it into the normal cart; checkout then
// follows the usual hold path. Runs with the demo model (no API key in tests).
import { expect, expectNoHorizontalScroll, setLocale, test } from "./fixtures";
import { GALAXIA } from "./checkout-helpers";

for (const locale of ["en", "ro"] as const) {
  test(`Fan confirms the suggested cart (${locale})`, async ({ page }) => {
    await setLocale(page, locale);
    await page.goto(GALAXIA(locale));
    await expect(page.getByTestId("shop-tickets")).toHaveAttribute("data-availability", "ok");
    const panel = page.getByTestId("concierge");
    await expect(panel).toHaveAttribute("data-hydrated", "yes");
    await panel.locator("summary").click();
    await page.getByTestId("concierge-message").fill(locale === "ro" ? "weekend pentru 2 persoane, buget 600 RON de persoană" : "weekend for 2, 600 RON each");
    await page.getByTestId("concierge-ask").click();
    const result = page.getByTestId("concierge-result");
    await expect(result).toHaveAttribute("data-status", "suggested", { timeout: 30_000 });
    await expect(page.getByTestId("concierge-label")).toContainText(locale === "ro" ? "Sugestie AI" : "AI suggestion");
    await expect(page.getByTestId("concierge-label")).toContainText(locale === "ro" ? "Model demo" : "Demo model");
    const item = page.getByTestId("concierge-items").locator("li").first();
    await expect(item).toHaveAttribute("data-qty", "2");
    const productId = (await item.getAttribute("data-product"))!;
    await expectNoHorizontalScroll(page);
    // Nothing is held yet: the fan adds the suggestion to the normal cart and continues.
    await page.getByTestId("concierge-add").click();
    await expect(page.getByTestId("concierge-added")).toBeVisible();
    await expect(page.locator(`[data-testid=ticket-card][data-product="${productId}"] [data-testid=qty]`)).toHaveText("2");
    await page.getByTestId("continue").click();
    await expect(page).toHaveURL(/\/checkout\?order=[0-9a-f-]{36}/, { timeout: 30_000 });
    await expect(page.getByTestId("order-state")).toHaveAttribute("data-state", "held");
  });
}
