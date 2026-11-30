// Closing scene: the /scale page (Measured, Simulated and Calculated numbers from step 12).
const { BASE, launch, ctx, pause, mark, show, finish } = require('./lib');
(async () => {
  await launch();
  const p = await ctx('desktop', 'en', 'scale');
  await p.goto(BASE + '/scale');
  await p.waitForLoadState('networkidle').catch(() => {});
  mark(p, 'start');
  await pause(p, 3000);
  for (const re of [/Per-pod maximum: 300 requests/, /Payment failover under load/, /Rehearsal in production/, /From one pod to 100,000/, /What binds first/]) {
    mark(p, re.source.slice(0, 12));
    await show(p, p.getByText(re).first(), { block: 'start', after: 4000 });
  }
  mark(p, 'end');
  await finish(p, 'scale');
  process.exit(0);
})().catch((e) => { console.error('ERR', e.message); process.exit(1); });
