// Webhooks spec (step 10, G5): an admin adds an HTTPS endpoint (listed active, the secret shown
// once); a link-local (metadata) address is refused; the sample organiser's endpoint pointed at the
// built-in demo receiver gets a test.ping that the receiver verifies.
import { expect, expectNoHorizontalScroll, onboard, setLocale, signInDemoOrganiser, signInFreshUser, test } from "./fixtures";

const deployed = !!process.env.PLAYWRIGHT_BASE_URL;

test("Add an endpoint: active, secret shown once; a metadata address is refused", async ({ page }) => {
  await setLocale(page, "en");
  await signInFreshUser(page);
  await onboard(page, { org: "Webhook Org" });
  await page.goto("/studio/webhooks");
  const form = page.getByTestId("webhook-form");
  await form.getByTestId("webhook-url").fill("https://169.254.169.254/latest/meta-data");
  await form.getByTestId("webhook-add").click();
  await expect(form.getByTestId("webhook-error")).toContainText("EPS-WEBHOOK-TARGET");
  // A public address on a deployment; locally (EPS_ENV=dev) a loopback one.
  const url = deployed ? "https://example.com/eps-webhooks" : "http://localhost:9/eps";
  await form.getByTestId("webhook-url").fill(url);
  await form.getByTestId("webhook-add").click();
  await expect(form.getByTestId("webhook-secret")).toHaveText(/^whsec_[A-Za-z0-9_-]{43}$/);
  await expect(page.getByTestId("webhook")).toHaveCount(1);
  await expect(page.getByTestId("webhook").first()).toHaveAttribute("data-state", "active");
  await expect(page.getByTestId("webhook-url-shown")).toHaveText(url);
  await expectNoHorizontalScroll(page);
  await page.reload();
  await expect(page.getByTestId("webhook-secret")).toHaveCount(0);
});

test("Sample organiser: a test event to the demo receiver is delivered with a verified signature", async ({ page }) => {
  test.setTimeout(120_000);
  await setLocale(page, "en");
  await signInDemoOrganiser(page);
  await page.goto("/studio/webhooks");
  const form = page.getByTestId("webhook-form");
  await form.getByTestId("use-sink").click();
  await form.getByTestId("webhook-add").click();
  await expect(form.getByTestId("webhook-secret")).toBeVisible();
  const ep = page.getByTestId("webhook").filter({ has: page.locator("[data-testid=webhook-url-shown]", { hasText: "/v1/public/webhook-sink/" }) }).last();
  await ep.getByTestId("webhook-test").click();
  await expect(page.getByTestId("webhooks-saved")).toBeVisible();
  const mine = page.getByTestId("webhook").filter({ has: page.locator("[data-testid=webhook-url-shown]", { hasText: "/v1/public/webhook-sink/" }) }).last();
  await expect(mine.locator("[data-testid=delivery][data-type='test.ping']").first()).toHaveAttribute("data-state", "delivered", { timeout: 30_000 });
  await expect(mine.locator("[data-testid=sink-receipt][data-verified=yes]").first()).toBeVisible();
  // Clean up: the sample organiser keeps at most 10 endpoints.
  await mine.getByRole("button", { name: "Remove" }).click();
  await expect(page.getByTestId("webhooks-saved")).toHaveText("Endpoint removed.");
});
