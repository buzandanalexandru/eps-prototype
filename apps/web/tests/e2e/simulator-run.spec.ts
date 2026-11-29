// Step 6, E7 + E8 on the deployed system: a small rehearsal run with provider A down in its middle.
// Specs onsale-simulator "Failover in a real run" and "Summary after the run", onsale-dashboard
// "During a run": the dashboard's numbers change, a failover appears, and the run ends with a
// summary; and "Start the default run" with Stop. Small on purpose (a shared preview cluster). The
// two tests run one after the other: an environment runs one rehearsal at a time.
import { desktopOnly, expect, test } from "./fixtures";

test.describe.configure({ mode: "serial" });
import { openRehearsal, saleToRehearse, startRun } from "./simulator-helpers";

test("a small run with an A outage: live numbers, a failover, then the summary", async ({ page, browser }, info) => {
  test.skip(desktopOnly(info.project.name), "one run at a time per environment: desktop only");
  test.setTimeout(12 * 60_000);
  const { saleId, eventUrl } = await saleToRehearse(page);
  // Step 10 (review #4): a promoter with a tracked link, so the run's fans can arrive through it.
  await page.goto(`${eventUrl}/promoters`);
  await page.getByTestId("promoter-name").fill("Sim Ana");
  await page.getByTestId("promoter-commission").fill("10");
  await page.getByTestId("promoter-add").click();
  const ana = page.locator("[data-testid=promoter][data-name='Sim Ana']");
  await ana.getByTestId("add-link").click();
  await expect(ana.getByTestId("link-url")).toHaveCount(1);
  await openRehearsal(page, saleId);
  await expect(page.getByTestId("knob-ref")).toHaveCount(1);
  await expect(page.getByTestId("knob-ref").first()).toBeChecked();
  await page.getByTestId("knob-ref-share").fill("1");
  await page.getByTestId("knob-fans").fill("150");
  await page.getByTestId("knob-bot-share").fill("0.1");
  await page.getByTestId("knob-opens-in").fill("30");
  await page.getByTestId("knob-duration").fill("90");
  await page.getByTestId("knob-poll").fill("5");
  await page.getByTestId("knob-abandon").fill("0");
  await page.getByTestId("knob-decline").fill("0");
  await page.getByTestId("knob-provider-a").selectOption("outage");
  await page.getByTestId("knob-at").fill("0");
  await page.getByTestId("knob-for").fill("45");
  await startRun(page);
  await page.reload(); // the run is on the fresh rehearsal
  const rehearsalId = (await page.getByTestId("rehearsal").getAttribute("data-rehearsal-id"))!;
  // The dashboard of the rehearsal, beside the panel.
  const dash = await page.context().newPage();
  await dash.goto(`/studio/sales/${rehearsalId}/live`);
  await expect(dash.getByTestId("live-rehearsal")).toBeVisible();
  await expect(dash.getByTestId("live-ok")).toBeVisible({ timeout: 60_000 });
  // Fans arrive in the pre-queue, then are let in and buy.
  await expect.poll(async () => Number((await dash.getByTestId("tile-prequeue").textContent())?.replace(/\D/g, "") || 0), { timeout: 60_000 }).toBeGreaterThan(0);
  await expect.poll(async () => Number((await dash.getByTestId("tile-sold").textContent())?.split("/")[0].replace(/\D/g, "") || 0), { timeout: 180_000 }).toBeGreaterThan(0);
  // A is down from opening for 45 s: payments fail over to B and the dashboard shows it.
  await expect.poll(async () => Number((await dash.getByTestId("tile-failovers").textContent())?.replace(/\D/g, "") || 0), { timeout: 120_000 }).toBeGreaterThan(0);
  await expect(dash.getByTestId("spark-sold-marker").first()).toBeAttached();
  // Scenario "During a run": every listed number is shown (review spec L6).
  const shown = async (id: string, re: RegExp) => expect(dash.getByTestId(id)).toHaveText(re);
  for (const id of ["queue", "prequeue", "admitted", "shopping", "failures", "failovers", "bots"]) await shown(`tile-${id}`, /\d/);
  await shown("tile-sold", /\d+ \/ \d/);
  await shown("tile-revenue", /\d/);
  await shown("tile-success", /(\d|–)/);
  await expect(dash.getByTestId("live-tiles")).toContainText("Places flagged (bots and fans)");
  for (const id of ["bots-flagged", "bots-sent-back", "bots-otp", "bots-otp-failed", "bots-passes"]) await shown(id, /^\d/);
  await expect(dash.getByTestId("live-providers")).toContainText("Provider A");
  await expect(dash.getByTestId("live-providers")).toContainText("Provider B");
  await expect(dash.getByTestId("live-stock").getByTestId("stock-line").first()).toBeVisible();
  await expect(dash.getByText("Platform-wide (every sale in this environment)")).toBeVisible();
  // The bots-against-truth split waits for the end of the run.
  await expect(dash.getByTestId("live-truth-later")).toBeVisible();
  await expect(dash.getByTestId("live-truth")).toHaveCount(0);
  // The run ends with its summary (scenario "Summary after the run": done, not stopped).
  await expect(page.getByTestId("simulator-run")).toHaveAttribute("data-state", "done", { timeout: 6 * 60_000 });
  await expect(page.getByTestId("simulator-summary")).toBeVisible();
  await expect(page.getByTestId("summary-sFansSent")).toHaveText(/^1(35|36) of 1(35|36)$/);
  expect(Number((await page.getByTestId("summary-sTickets").textContent())?.replace(/\D/g, ""))).toBeGreaterThan(0);
  expect(Number((await page.getByTestId("summary-sFailovers").textContent())?.replace(/\D/g, ""))).toBeGreaterThan(0);
  expect(Number((await page.getByTestId("summary-sPaidAtB").textContent())?.replace(/\D/g, ""))).toBeGreaterThan(0);
  expect(Number((await page.getByTestId("summary-sPeakRps").textContent())?.replace(/\D/g, ""))).toBeGreaterThan(0);
  await expect(page.getByTestId("simulator-load-run")).toContainText("on average over the run");
  // After the run, the dashboard shows the bots against the simulator's truth.
  await expect(dash.getByTestId("live-truth")).toBeVisible({ timeout: 30_000 });
  await dash.close();
  // The fans came through Sim Ana's link: with the Simulated filter on, her leaderboard tickets rise
  // (rehearsal sales are labelled simulated and never owe commission).
  await page.goto(`${eventUrl}/promoters`);
  const board = page.getByTestId("leaderboard");
  await board.getByTestId("leaderboard-simulated").check();
  await expect(board).toHaveAttribute("data-simulated", "on");
  const leader = board.locator("[data-testid=leader]", { hasText: "Sim Ana" });
  await expect.poll(async () => Number((await leader.getByTestId("leader-tickets").textContent())?.replace(/\D/g, "") || 0), { timeout: 60_000 }).toBeGreaterThan(0);
  await expect(page.locator("[data-testid=promoter][data-name='Sim Ana']").getByTestId("owed")).toHaveText(/^(RON|EUR)\s0\.00$/);
  void browser;
});

test("Start with the defaults runs 1,000 fans with 10% bots, and Stop ends it", async ({ page }, info) => {
  test.skip(desktopOnly(info.project.name), "one run at a time per environment: desktop only");
  test.setTimeout(8 * 60_000);
  const { saleId } = await saleToRehearse(page);
  await openRehearsal(page, saleId);
  await startRun(page);
  await expect(page.getByTestId("simulator-state")).toBeVisible();
  await expect(page.getByTestId("simulator-run")).toContainText(/1,000/);
  await expect(page.getByTestId("simulator-stop")).toBeVisible();
  await page.getByTestId("simulator-stop").click();
  await expect(page.getByTestId("simulator-run")).toHaveAttribute("data-state", "stopped", { timeout: 30_000 });
  await expect(page.getByTestId("simulator-start")).toBeEnabled();
});
