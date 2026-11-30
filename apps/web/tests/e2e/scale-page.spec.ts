// scale-proof "Labels and statement" and "Roll-up shown": /scale in RO and EN, the method statement
// above the figures, every figure labelled Measured, Simulated or Calculated, the rehearsal's
// production numbers, and the test roll-up from the committed file.
import rollup from "../../content/test-rollup.json";
import { expect, expectNoHorizontalScroll, setLocale, test } from "./fixtures";

const copy = {
  en: { title: "How EPS handles 100,000 fans in 10 minutes", method: "We did not run 100,000 real clients; we measured one instance and calculated the rest.", labels: ["Measured", "Simulated", "Calculated"], tickets: "2,072 tickets sold", bots: "22 of 100 bots flagged, 0 real fans flagged", scenarios: `${rollup.scenarios.toLocaleString("en-GB")} scenarios` },
  ro: { title: "Cum face față EPS la 100.000 de fani în 10 minute", method: "Nu am rulat 100.000 de clienți reali; am măsurat o instanță și am calculat restul.", labels: ["Măsurat", "Simulat", "Calculat"], tickets: "2.072 bilete vândute", bots: "22 din 100 de boți semnalați, 0 fani reali semnalați", scenarios: `${rollup.scenarios.toLocaleString("ro-RO")} de scenarii` },
} as const;

for (const locale of ["en", "ro"] as const) {
  test(`scale page in ${locale}: method first, every figure labelled, rehearsal and roll-up shown`, async ({ page }) => {
    const c = copy[locale];
    await setLocale(page, locale);
    const res = await page.goto("/scale");
    expect(res?.status()).toBe(200);
    await expect(page.getByRole("heading", { level: 1 })).toHaveText(c.title);
    const method = page.getByTestId("scale-method");
    await expect(method).toHaveText(c.method);
    // The statement is above every figure.
    const methodBox = await method.boundingBox();
    const firstFigure = await page.getByTestId("figure").first().boundingBox();
    expect(methodBox!.y).toBeLessThan(firstFigure!.y);
    // Each figure carries exactly one of the three labels.
    const figures = page.getByTestId("figure");
    const n = await figures.count();
    expect(n).toBeGreaterThan(10);
    for (let i = 0; i < n; i++) {
      const labels = figures.nth(i).getByTestId("figure-label");
      await expect(labels).toHaveCount(1);
      expect(c.labels).toContain((await labels.textContent())?.trim());
    }
    for (const kind of ["measured", "simulated"]) await expect(page.locator(`[data-testid=figure][data-kind=${kind}]`).first()).toBeVisible();
    // The production rehearsal (simulated) and the measured setup lines.
    await expect(page.locator("[data-id=rehearsal-tickets]")).toContainText(c.tickets);
    await expect(page.locator("[data-id=rehearsal-bots]")).toContainText(c.bots);
    await expect(page.getByTestId("scale-gateway")).toContainText("load/results/");
    // The roll-up from the committed file.
    await expect(page.locator("[data-id=rollup-scenarios]")).toContainText(c.scenarios);
    await expectNoHorizontalScroll(page);
  });
}
