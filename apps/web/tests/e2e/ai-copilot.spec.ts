// Spec ai-copilot (step 11, H1): a one-sentence brief to a draft event, products with pools and a
// rising ladder, and a themed shop draft, labelled "AI draft"; the builder opens on it and the public
// shop does not show it. Runs with the demo model (no API key in tests), which the screen labels.
import { expect, expectNoHorizontalScroll, expectNotFoundResponse, onboard, setLocale, signInFreshUser, test } from "./fixtures";

const BRIEF = "Three-day techno festival on the beach in Costinești, 15,000 people, July, early bird from 299 RON";

test("One-sentence brief: a draft event, tickets with a rising ladder and an AI shop draft, never published", async ({ page }) => {
  test.setTimeout(120_000);
  await setLocale(page, "en");
  await signInFreshUser(page);
  const { brandSlug } = await onboard(page, { brand: "Copilot Beach" });
  await page.goto("/studio/copilot");
  await expect(page.getByTestId("copilot-model-label")).toContainText("Demo model: answers are canned");
  await expect(page.getByTestId("copilot")).toHaveAttribute("data-hydrated", "yes");
  await page.getByTestId("copilot-brief").fill(BRIEF);
  await page.getByTestId("copilot-run").click();
  const result = page.getByTestId("copilot-result");
  await expect(result).toBeVisible({ timeout: 60_000 });
  await expect(page.getByTestId("ai-draft-banner")).toHaveText("AI draft: review before publishing");
  for (const part of ["event", "products", "storefront"]) await expect(page.locator(`[data-testid=copilot-progress] [data-part=${part}]`)).toHaveAttribute("data-state", "valid");
  // At least two products, each with its ticket price and the all-in price computed by the platform.
  await expect(page.getByTestId("copilot-prices").locator("li")).toHaveCount(3);
  await expect(page.getByTestId("copilot-prices")).toContainText(/RON\s299\.00 ticket price, RON\s\d+\.\d\d all-in for fans/);
  await expectNoHorizontalScroll(page);

  // The event is a draft marked as an AI draft, with a two-step ladder on its first pass.
  await page.getByTestId("copilot-open-event").click();
  await expect(page).toHaveURL(/\/studio\/events\/[0-9a-f-]{36}$/);
  await expect(page.getByTestId("ai-draft-banner")).toContainText("AI draft: review before publishing");
  // It passes the same readiness check as a hand-built event (publishable once reviewed).
  await expect(page.getByTestId("readiness")).toHaveAttribute("data-ready", "true");
  await page.goto(`${new URL(page.url()).pathname}/products`);
  await expect(page.getByTestId("product")).toHaveCount(3);
  await expect(page.getByTestId("product").first()).toContainText("Draws on General");
  await page.getByTestId("product").first().getByRole("link").click();
  // A rising ladder: an early-bird step, then a higher one from a later date.
  await expect(page.locator('input[name="steps.0.price"]')).toHaveValue("299.00");
  await expect(page.locator('input[name="steps.1.price"]')).toHaveValue("349.00");
  await expect(page.locator('input[name="steps.1.threshold"]')).not.toHaveValue("");

  // The builder opens on the AI draft; the public shop still has nothing published.
  await page.goto("/studio/copilot");
  await expect(page.getByTestId("copilot")).toHaveAttribute("data-hydrated", "yes");
  await page.goto("/studio/builder");
  await expect(page.getByTestId("ai-draft-banner")).toBeVisible();
  expectNotFoundResponse(page);
  const shop = await page.goto(`/s/${brandSlug}/en`);
  expect(shop?.status()).toBe(404);
});

test("Romanian copilot screen: the demo model is labelled, the brief form fits a phone", async ({ page }) => {
  await setLocale(page, "en");
  await signInFreshUser(page);
  await onboard(page, { brand: "Copilot Ro" });
  await setLocale(page, "ro");
  await page.goto("/studio/copilot");
  await expect(page.getByRole("heading", { name: "Copilot AI" })).toBeVisible();
  await expect(page.getByTestId("copilot-model-label")).toContainText("Model demo: răspunsurile sunt prestabilite");
  await expect(page.getByTestId("copilot-run")).toHaveText("Pregătește ciorna");
  await expectNoHorizontalScroll(page);
});
