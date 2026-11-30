// Scenes: hook (the NIBIRU sample shop on a phone) and Act 1 (a new organiser drafts a festival
// with the AI copilot, tweaks it in the builder, publishes, and the shop opens on a phone in RO).
const { BASE, log, launch, ctx, pause, mark, tap, type, show, signInFan, finish, saveState } = require('./lib');
const BRIEF = 'Festival de jazz în Cluj, 2 zile, 3.000 de oameni, bilete de la 150 lei';

async function hook() {
  const p = await ctx('phone', 'ro', 'hook');
  await p.goto(`${BASE}/s/nibiru/ro/e/galaxia-2027`);
  await p.waitForSelector('[data-testid=shop-tickets][data-availability=ok]', { timeout: 60000 });
  mark(p, 'start');
  await pause(p, 2500);
  for (let i = 0; i < 8; i++) { await p.mouse.wheel(0, 220); await pause(p, 900); }
  await pause(p, 1200);
  mark(p, 'end');
  return finish(p, 'hook');
}

async function act1() {
  const slug = 'cluj-jazz-' + Date.now().toString(36).slice(-4);
  // Off camera: a fresh demo account and its organisation (sign-up is not the point of the scene).
  const setup = await ctx('desktop', 'en');
  await signInFan(setup);
  await setup.goto(BASE + '/studio');
  await setup.waitForURL(/\/studio\/onboarding$/, { timeout: 60000 });
  await setup.getByLabel('Organisation name').fill('Cluj Jazz Nights (demo)');
  await setup.getByLabel('Organisation address').fill(slug + '-org');
  await setup.getByRole('button', { name: 'Continue' }).click();
  await setup.getByTestId('onboarding-step').filter({ hasText: 'Step 2 of 2' }).waitFor();
  await setup.getByLabel('Brand name').fill('Cluj Jazz (demo)');
  await setup.getByLabel('Shop address').fill(slug);
  await setup.locator('input[name=template][value=festival]').check();
  await setup.getByRole('button', { name: 'Create brand and open Studio' }).click();
  await setup.waitForURL(/\/studio(\/|$|\?)/, { timeout: 60000 });
  await pause(setup, 2000);
  const storage = await setup.context().storageState();
  await setup.context().close();
  saveState({ act1Slug: slug });
  log('organiser ready', slug);

  const p = await ctx('desktop', 'en', 'act1', storage);
  await p.goto(BASE + '/studio/copilot');
  await p.locator('[data-testid=copilot][data-hydrated=yes]').waitFor({ timeout: 60000 });
  mark(p, 'start');
  await pause(p, 1500);
  await type(p, p.getByTestId('copilot-brief'), BRIEF, { delay: 40 });
  await tap(p, p.getByTestId('copilot-run'));
  mark(p, 'run');
  await p.locator('[data-testid=copilot-result],[data-testid=copilot-error]').first().waitFor({ timeout: 300000 });
  mark(p, 'result');
  if (await p.getByTestId('copilot-error').count()) throw new Error('copilot error: ' + (await p.getByTestId('copilot-error').innerText()));
  log('copilot took', (p.marks.result - p.marks.run).toFixed(1), 's');
  await pause(p, 1500);
  await show(p, p.getByTestId('ai-draft-banner'), { block: 'start', after: 1500 });
  await show(p, p.getByTestId('copilot-prices'), { after: 3500 });
  await tap(p, p.getByTestId('copilot-open-builder'));
  await p.getByTestId('builder').waitFor({ timeout: 60000 });
  await pause(p, 3000);
  mark(p, 'builder');
  await tap(p, p.getByTestId('tab-brand'));
  const col = p.getByTestId('colour-light-primary');
  await tap(p, col, { after: 200 });
  await col.fill('#7c3aed');
  await pause(p, 2500);
  await tap(p, p.getByTestId('tab-publish'));
  await tap(p, p.getByTestId('publish'));
  await p.getByTestId('publish-message').waitFor({ timeout: 60000 });
  log('publish:', await p.getByTestId('publish-message').innerText());
  await pause(p, 2500);
  mark(p, 'end');
  await finish(p, 'act1');

  const f = await ctx('phone', 'ro', 'act1-shop');
  await f.goto(`${BASE}/s/${slug}/ro`);
  await f.waitForLoadState('networkidle').catch(() => {});
  mark(f, 'start');
  await pause(f, 2000);
  const ev = f.locator('main a[href*="/e/"]').first();
  if (await ev.count()) { await tap(f, ev); await f.waitForSelector('[data-testid=shop-tickets]', { timeout: 60000 }).catch(() => {}); }
  await pause(f, 1500);
  const tickets = f.getByTestId('shop-tickets');
  if (await tickets.count()) { await show(f, tickets, { block: 'start', after: 1500 }); await f.mouse.wheel(0, 300); await pause(f, 3000); }
  mark(f, 'end');
  await finish(f, 'act1-shop');
}

(async () => {
  await launch();
  const which = process.argv[2] || 'all';
  if (which === 'hook' || which === 'all') await hook();
  if (which === 'act1' || which === 'all') await act1();
  process.exit(0);
})().catch((e) => { console.error('ERR', e.message.split('\n').slice(0, 4).join(' | ')); process.exit(1); });
