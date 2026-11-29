// Audience spec (step 10, G3): a marketing consent at checkout is recorded with its wording; the
// organiser's Audience lists its own buyers with their consent; the default export downloads only
// consenting buyers as CSV, and every part is in the export log.
import { readFile } from "node:fs/promises";
import { desktopOnly, expect, expectNoHorizontalScroll, test } from "./fixtures";
import { checkoutAndPay, growthEvent, guest, pick, republish } from "./growth-helpers";

test("Buyers with their marketing consent; the default export holds consenting buyers only", async ({ page, browser }, info) => {
  test.skip(desktopOnly(info.project.name), "creates and publishes an organiser (the builder's publish is a desktop flow)");
  test.setTimeout(240_000);
  const ev = await growthEvent(page);
  // A marketing consent on the brand's checkout, live with the next publish.
  await page.goto(`${ev.brandUrl}/questions`);
  const q = page.getByTestId("question-form");
  await q.locator("select[name=kind]").selectOption("consent");
  await q.locator("input[name=label_ro]").fill("Vreau noutăți de la organizator");
  await q.locator("input[name=label_en]").fill("Send me the organiser's news");
  await q.getByTestId("question-marketing").check();
  await q.getByRole("button").click();
  await expect(page.getByTestId("question-added")).toBeVisible();
  await expect(page.getByTestId("question-list")).toContainText("marketing");
  await republish(page);

  const stamp = Date.now();
  const yes = `yes-${stamp}@example.test`;
  const no = `no-${stamp}@example.test`;
  for (const [email, consent] of [
    [yes, "first"],
    [no, undefined],
  ] as const) {
    const fan = await guest(browser);
    await pick(fan.page, `/s/${ev.brandSlug}/en/e/${ev.eventSlug}`);
    await checkoutAndPay(fan.page, { email, consent });
    await fan.ctx.close();
  }

  await page.goto("/studio/audience?scope=all");
  await expect(page.locator(`[data-testid=audience-row][data-email="${yes}"]`)).toHaveAttribute("data-marketing", "yes");
  await expect(page.locator(`[data-testid=audience-row][data-email="${yes}"]`)).toContainText("Send me the organiser's news");
  await expect(page.locator(`[data-testid=audience-row][data-email="${no}"]`)).toHaveAttribute("data-marketing", "no");
  await page.goto("/studio/audience");
  await expect(page.locator(`[data-testid=audience-row][data-email="${yes}"]`)).toBeVisible();
  await expect(page.locator(`[data-testid=audience-row][data-email="${no}"]`)).toHaveCount(0);
  await expectNoHorizontalScroll(page);

  const download = page.waitForEvent("download");
  await page.getByTestId("export-consenting-button").click();
  const file = await download;
  const csv = await readFile((await file.path())!, "utf8");
  const lines = csv.trimEnd().split("\r\n");
  expect(lines[0]).toContain("marketing_consent");
  expect(lines.slice(1).map((l) => l.split(",")[0])).toEqual([`"${yes}"`]);
  await expect(page.getByTestId("export-consenting-status")).toHaveText("Part 1: 1 buyer.");
  await page.reload();
  await expect(page.getByTestId("export-log")).toContainText("Consenting buyers");
});
