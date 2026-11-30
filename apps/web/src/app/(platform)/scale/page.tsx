// /scale (step 12, scale-proof): the measured per-pod numbers, the production rehearsal and the
// arithmetic to 100,000 fans in 10 minutes. Every figure carries one label: Measured (k6 in the
// cluster), Simulated (the in-system simulator) or Calculated (the maths). Numbers come only from
// content/scale-results.json (built from load/results/) and content/test-rollup.json.
import { getLocale, getTranslations } from "next-intl/server";
import { ASSUMPTIONS, maths, results, rollup } from "@/lib/scale/data";

export async function generateMetadata() {
  const t = await getTranslations("scale");
  return { title: t("title") };
}

type Kind = "measured" | "simulated" | "calculated";

const tone: Record<Kind, string> = {
  measured: "border-emerald-600 text-emerald-800 dark:text-emerald-300",
  simulated: "border-sky-600 text-sky-800 dark:text-sky-300",
  calculated: "border-amber-600 text-amber-800 dark:text-amber-300",
};

function Badge({ kind, label }: { kind: Kind; label: string }) {
  return (
    <span data-testid="figure-label" className={`mr-2 inline-block shrink-0 rounded border px-1.5 py-0.5 text-xs font-semibold ${tone[kind]}`}>
      {label}
    </span>
  );
}

/** One figure: its label (Measured, Simulated or Calculated) and its text. */
function Fig({ kind, label, children, id }: { kind: Kind; label: string; children: React.ReactNode; id?: string }) {
  return (
    <p data-testid="figure" data-kind={kind} data-id={id} className="flex items-start text-sm">
      <Badge kind={kind} label={label} />
      <span className="min-w-0">{children}</span>
    </p>
  );
}

export default async function ScalePage() {
  const t = await getTranslations("scale");
  const locale = await getLocale();
  const tag = locale === "ro" ? "ro-RO" : "en-GB";
  const nf = (n: number | null, digits = 0) => (n == null ? "–" : new Intl.NumberFormat(tag, { maximumFractionDigits: digits }).format(n));
  const pct = (n: number | null) => (n == null ? "–" : new Intl.NumberFormat(tag, { style: "percent", maximumFractionDigits: 1 }).format(n));
  const ms = (n: number | null) => (n == null ? "–" : t("ms", { value: nf(n) }));
  const label = (k: Kind) => t(`labels.${k}`);
  const setup = (s: { date: string; commit: string; image: string; node: string; replicas: { core: number; gateway: number }; database: string; providers: string; file: string }) => (
    <p className="text-xs break-words text-muted-foreground">
      {t("setup", { date: s.date, commit: s.commit, image: s.image, node: s.node, replicas: t("replicas", s.replicas), database: s.database, providers: s.providers })}
      <br />
      {t("file", { file: s.file })}
    </p>
  );
  const g = results.gateway;
  const c = results.checkout;
  const c2 = results.checkoutTwoPods;
  const disk = results.databaseDisk;
  const f = results.failover;
  const hpa = results.autoscale;
  const r = results.rehearsal;
  const m = maths();
  const a = ASSUMPTIONS;

  const checkoutTable = (x: typeof c) => (
    <div className="overflow-x-auto">
      <table className="w-full text-left text-xs sm:text-sm">
        <thead>
          <tr className="border-b">
            <th className="py-1 pr-2">{t("step")}</th>
            <th className="py-1 pr-2">{t("reached")}</th>
            <th className="py-1 pr-2">{t("holdP95")}</th>
            <th className="py-1 pr-2">{t("payP95")}</th>
            <th className="py-1 pr-2">{t("orderP95")}</th>
            <th className="py-1 pr-2">{t("paidShare")}</th>
            <th className="py-1">{label("measured")}</th>
          </tr>
        </thead>
        <tbody>
          {x.steps.map((s) => (
            <tr key={s.rate} className="border-b" data-testid="checkout-step">
              <td className="py-1 pr-2">{t("perSecond", { value: nf(s.rate) })}</td>
              <td className="py-1 pr-2">{s.reached == null ? "–" : t("perSecond", { value: nf(s.reached, 1) })}</td>
              <td className="py-1 pr-2">{ms(s.holdP95)}</td>
              <td className="py-1 pr-2">{ms(s.payP95)}</td>
              <td className="py-1 pr-2">{ms(s.orderP95)}</td>
              <td className="py-1 pr-2">{pct(s.paidShare ?? 0)}</td>
              <td className="py-1">{s.passed ? t("pass") : t("fail")}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );

  return (
    <article className="space-y-8">
      <header className="space-y-3">
        <h1 className="text-3xl font-bold">{t("title")}</h1>
        <p className="text-muted-foreground">{t("lead")}</p>
        <p className="rounded-lg border-2 p-3 font-semibold" data-testid="scale-method">
          {t("method")}
        </p>
        <ul className="space-y-1 text-sm" data-testid="scale-legend">
          {(["measured", "simulated", "calculated"] as const).map((k) => (
            <li key={k} className="flex items-start">
              <Badge kind={k} label={label(k)} />
              <span>{t(`legend.${k}`)}</span>
            </li>
          ))}
        </ul>
      </header>

      <section className="space-y-3" data-testid="scale-gateway">
        <h2 className="text-xl font-semibold">{t("gatewayTitle")}</h2>
        <p className="text-sm text-muted-foreground">{t("gatewayLead", { seconds: g.stepSeconds })}</p>
        <div className="overflow-x-auto">
          <table className="w-full text-left text-xs sm:text-sm">
            <thead>
              <tr className="border-b">
                <th className="py-1 pr-2">{t("step")}</th>
                <th className="py-1 pr-2">{t("reached")}</th>
                <th className="py-1 pr-2">{t("p95")}</th>
                <th className="py-1 pr-2">{t("joinP95")}</th>
                <th className="py-1 pr-2">{t("statusP95")}</th>
                <th className="py-1 pr-2">{t("errors")}</th>
                <th className="py-1">{label("measured")}</th>
              </tr>
            </thead>
            <tbody>
              {g.steps.map((s) => (
                <tr key={s.rate} className="border-b" data-testid="gateway-step">
                  <td className="py-1 pr-2">{t("perSecond", { value: nf(s.rate) })}</td>
                  <td className="py-1 pr-2">{s.reached == null ? "–" : t("perSecond", { value: nf(s.reached) })}</td>
                  <td className="py-1 pr-2">{ms(s.p95)}</td>
                  <td className="py-1 pr-2">{ms(s.joinP95)}</td>
                  <td className="py-1 pr-2">{ms(s.statusP95)}</td>
                  <td className="py-1 pr-2">{pct(s.errorRate ?? 0)}</td>
                  <td className="py-1">{s.passed ? t("pass") : t("fail")}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        {g.maxPerPod != null && (
          <Fig kind="measured" label={label("measured")} id="gateway-max">
            {t("gatewayMax", { value: nf(g.maxPerPod) })}
          </Fig>
        )}
        {g.redisCommandsPerRequest != null && g.redisCommandsPerCpuSecond != null && (
          <Fig kind="measured" label={label("measured")} id="gateway-redis">
            {t("gatewayRedis", { perRequest: nf(g.redisCommandsPerRequest, 1), perCpu: nf(g.redisCommandsPerCpuSecond) })}
          </Fig>
        )}
        {setup(g)}
      </section>

      <section className="space-y-3" data-testid="scale-checkout">
        <h2 className="text-xl font-semibold">{t("checkoutTitle")}</h2>
        <p className="text-sm text-muted-foreground">{t("checkoutLead", { seconds: c.stepSeconds })}</p>
        {checkoutTable(c)}
        <Fig kind="measured" label={label("measured")} id="checkout-max">
          {c.maxPerPod != null ? t("checkoutMax", { value: nf(c.maxPerPod) }) : t("checkoutNone")}
        </Fig>
        <Fig kind="measured" label={label("measured")} id="checkout-requests">
          {t("checkoutRequests", { value: nf(c.coreRequestsPerOrder ?? 0, 1), paid: nf(c.ordersPaid), charges: nf(c.chargesSucceeded ?? 0), double: nf(c.doubleCharges ?? 0) })}
        </Fig>
        <p className="text-sm text-muted-foreground">{t("checkoutNote")}</p>
        {c.paidOrdersPerDatabaseCpuSecond != null && (
          <Fig kind="measured" label={label("measured")} id="checkout-db">
            {t("checkoutDb", { value: nf(c.paidOrdersPerDatabaseCpuSecond, 1) })}
          </Fig>
        )}
        {setup(c)}
      </section>

      <section className="space-y-3" data-testid="scale-two-pods">
        <h2 className="text-xl font-semibold">{t("twoPodsTitle")}</h2>
        <p className="text-sm text-muted-foreground">{t("twoPodsLead")}</p>
        {checkoutTable(c2)}
        <Fig kind="measured" label={label("measured")} id="two-pods-max">
          {c2.maxPerPod != null ? t("checkoutMax", { value: nf(c2.maxPerPod) }) : t("checkoutNone")}
        </Fig>
        {setup(c2)}
      </section>

      <section className="space-y-3" data-testid="scale-autoscale">
        <h2 className="text-xl font-semibold">{t("autoscaleTitle")}</h2>
        <p className="text-sm text-muted-foreground">{t("autoscaleLead", { params: hpa.params })}</p>
        <Fig kind="measured" label={label("measured")} id="autoscale-result">
          {t("autoscaleResult", { start: nf(hpa.startPods), two: nf(hpa.secondsToTwo), three: nf(hpa.secondsToThree), share: pct(hpa.paidShare) })}
        </Fig>
        {setup(hpa)}
      </section>

      <section className="space-y-3" data-testid="scale-disk">
        <h2 className="text-xl font-semibold">{t("diskTitle")}</h2>
        <p className="text-sm text-muted-foreground">{t("diskLead")}</p>
        {checkoutTable(disk)}
        <Fig kind="measured" label={label("measured")} id="disk-max">
          {disk.maxPerPod != null ? t("checkoutMax", { value: nf(disk.maxPerPod) }) : t("checkoutNone")}
        </Fig>
        {setup(disk)}
      </section>

      <section className="space-y-3" data-testid="scale-failover">
        <h2 className="text-xl font-semibold">{t("failoverTitle")}</h2>
        <p className="text-sm text-muted-foreground">{t("failoverLead", { rate: f.rate, duration: f.duration, at: f.failAt })}</p>
        <Fig kind="measured" label={label("measured")} id="failover-phases">
          {t("failoverPhases", { before: ms(f.phases[0].payP95), switch: ms(f.phases[1].payP95), after: ms(f.phases[2].payP95) })}
        </Fig>
        <Fig kind="measured" label={label("measured")} id="failover-result">
          {t("failoverResult", { paid: nf(f.ordersPaid), share: pct(f.paidShare), a: nf(f.paidAtA ?? 0), b: nf(f.paidAtB ?? 0), failovers: nf(f.failovers) })}
        </Fig>
        <Fig kind="measured" label={label("measured")} id="failover-charges">
          {t("failoverCharges", { charges: nf(f.chargesSucceeded ?? 0), double: nf(f.doubleCharges ?? 0) })}
        </Fig>
        {setup(f)}
      </section>

      <section className="space-y-3" data-testid="scale-rehearsal">
        <h2 className="text-xl font-semibold">{t("rehearsalTitle")}</h2>
        <p className="text-sm text-muted-foreground">{t("rehearsalLead", { clients: nf(r.clients), fans: nf(r.fans), bots: nf(r.bots) })}</p>
        <Fig kind="simulated" label={label("simulated")} id="rehearsal-tickets">
          {t("rehearsalTickets", { value: nf(r.ticketsSold) })}
        </Fig>
        <Fig kind="simulated" label={label("simulated")} id="rehearsal-paid">
          {t("rehearsalPaid", { value: pct(r.paidShareOfPayPressed) })}
        </Fig>
        <Fig kind="simulated" label={label("simulated")} id="rehearsal-failovers">
          {t("rehearsalFailovers", { value: nf(r.failovers) })}
        </Fig>
        <Fig kind="simulated" label={label("simulated")} id="rehearsal-bots">
          {t("rehearsalBots", { flagged: nf(r.botsFlagged), bots: nf(r.bots), fans: nf(r.fansFlagged) })}
        </Fig>
        <Fig kind="simulated" label={label("simulated")} id="rehearsal-rate">
          {t("rehearsalRate", { avg: nf(r.requestsPerSecondAverage, 1), peak: nf(r.requestsPerSecondPeak) })}
        </Fig>
        <p className="text-xs text-muted-foreground">
          {r.date} · {t("file", { file: r.file })}
        </p>
      </section>

      {m && (
        <section className="space-y-3" data-testid="scale-maths">
          <h2 className="text-xl font-semibold">{t("mathsTitle")}</h2>
          <p className="text-sm text-muted-foreground">
            {t("mathsAssumptions", {
              fans: nf(a.fans),
              minutes: a.windowSeconds / 60,
              peak: a.peakFactor,
              headroom: pct(a.headroom),
              poll: a.pollSeconds,
              burst: a.joinBurstSeconds,
              bots: pct(a.botShare),
            })}
          </p>
          <Fig kind="calculated" label={label("calculated")} id="maths-orders">
            {t("mathsOrders", { fans: nf(a.fans), seconds: a.windowSeconds, avg: nf(m.averageOrdersPerSecond), peak: nf(m.peakOrdersPerSecond) })}
          </Fig>
          <Fig kind="calculated" label={label("calculated")} id="maths-core">
            {t("mathsCore", { peak: nf(m.peakOrdersPerSecond), perOrder: nf(m.input.core.requestsPerOrder, 1), max: nf(m.input.core.maxOrdersPerSecond), headroom: nf(a.headroom, 1), pods: m.corePods })}
          </Fig>
          <Fig kind="calculated" label={label("calculated")} id="maths-gateway">
            {t("mathsGateway", { polls: nf(m.pollRequestsPerSecond), joins: nf(m.joinRequestsPerSecond), total: nf(m.gatewayRequestsPerSecond), max: nf(m.input.gateway.maxRequestsPerSecond), headroom: nf(a.headroom, 1), pods: m.gatewayPods })}
          </Fig>
          <Fig kind="calculated" label={label("calculated")} id="maths-admission">
            {t("mathsAdmission", { rate: nf(m.admissionPerSecond), minutes: nf(m.queueClearMinutes, 0) })}
          </Fig>
          <Fig kind="calculated" label={label("calculated")} id="maths-redis">
            {t("mathsRedis", { ops: nf(m.redisOpsPerSecond), cpus: nf(m.redisCpus, 1) })}
          </Fig>
          <Fig kind="calculated" label={label("calculated")} id="maths-database">
            {t(m.databaseOver ? "mathsDatabaseOver" : "mathsDatabase", { cpus: nf(m.databaseCpus, 1), max: a.databaseMaxCpus, rate: nf(m.databaseOrdersPerSecond) })}
          </Fig>
          <h3 className="pt-2 font-semibold">{t("bindingTitle")}</h3>
          <Fig kind="calculated" label={label("calculated")} id="maths-binding">
            {t(`binding.${m.binding}`)}
          </Fig>
          <h3 className="pt-2 font-semibold">{t("nextTitle")}</h3>
          <p className="text-sm">{t("next")}</p>
          <h3 className="pt-2 font-semibold">{t("costTitle")}</h3>
          <Fig kind="calculated" label={label("calculated")} id="maths-cost">
            {t("cost", {
              min: a.node.min,
              max: a.node.max,
              price: a.node.pricePerMonth,
              low: a.node.min * a.node.pricePerMonth,
              high: a.node.max * a.node.pricePerMonth,
              nodes: m.nodes,
              peakCost: nf(m.nodesCostPerMonth),
            })}
          </Fig>
        </section>
      )}

      <section className="space-y-3" data-testid="scale-rollup">
        <h2 className="text-xl font-semibold">{t("rollupTitle")}</h2>
        <p className="text-sm text-muted-foreground">{t("rollupLead")}</p>
        <Fig kind="measured" label={label("measured")} id="rollup-scenarios">
          {t("rollupScenarios", { scenarios: nf(rollup.scenarios), specs: nf(rollup.specs), automated: nf(rollup.automated), manual: nf(rollup.manualOnly) })}
        </Fig>
        <Fig kind="measured" label={label("measured")} id="rollup-kinds">
          {t("rollupKinds", { go: nf(rollup.byKind.go), vitest: nf(rollup.byKind.vitest), playwright: nf(rollup.byKind.playwright), k6: nf(rollup.byKind.k6) })}
        </Fig>
        {Object.entries(rollup.suites).map(([name, s]) => (
          <Fig kind="measured" label={label("measured")} id={`rollup-${name}`} key={name}>
            {t("rollupSuite", { name, passed: nf(s.passed), failed: nf(s.failed), skipped: nf(s.skipped), date: s.at })}
          </Fig>
        ))}
      </section>
    </article>
  );
}
