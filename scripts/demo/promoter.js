// Act 2 coda: a fan on a phone (RO) arrives through influencer Ana Ionescu's tracked link on Galaxia,
// applies her code ANA10 and pays (simulated provider); the organiser's leaderboard moves.
const { BASE, IDS, log, launch, ctx, pause, mark, tap, type, show, signInOrganiser, finish } = require('./lib');
(async () => {
  await launch();
  const s = await ctx('desktop', 'en');
  await signInOrganiser(s);
  const storage = await s.context().storageState();
  await s.context().close();
  const p = await ctx('desktop', 'en', 'promoter-studio', storage);
  await p.goto(`${BASE}/studio/events/${IDS.galaxia}/promoters`);
  const ana = p.locator('[data-testid=promoter][data-name="Ana Ionescu"]');
  await ana.waitFor({ timeout: 60000 });
  const link = (await ana.getByTestId('link-url').first().innerText()).trim();
  const board = p.getByTestId('leaderboard');
  const before = (await board.innerText()).replace(/\n+/g, ' | ');
  log('before', before);
  mark(p, 'start');
  await show(p, board, { block: 'start', after: 1500 });
  const f = await ctx('phone', 'ro', 'promoter-fan');
  const u = new URL(link);
  await f.goto(BASE + u.pathname + u.search);
  await f.getByTestId('shop-tickets').waitFor({ timeout: 60000 });
  mark(f, 'start');
  await pause(f, 1500);
  await show(f, f.getByTestId('code-input'), { after: 500 });
  await type(f, f.getByTestId('code-input'), 'ANA10');
  await tap(f, f.getByTestId('code-apply'));
  await f.getByTestId('code-applied').waitFor({ timeout: 30000 });
  await pause(f, 1500);
  const card = f.getByTestId('ticket-card').first();
  await show(f, card, { after: 600 });
  await tap(f, card.getByTestId('plus'));
  await tap(f, f.getByTestId('continue'));
  await f.waitForURL(/\/checkout\?order=/, { timeout: 60000 });
  await f.getByTestId('order-state').waitFor();
  await pause(f, 1200);
  await type(f, f.getByTestId('contact-name'), 'Maria Pop', { delay: 30, after: 200 });
  await type(f, f.getByTestId('contact-email'), `maria-${Date.now().toString(36)}@example.test`, { delay: 15, after: 200 });
  const consent = f.locator('[data-testid^=consent-q-] input');
  if (await consent.count()) await consent.first().check();
  await tap(f, f.getByTestId('method-hosted_card').first().locator('input'));
  await tap(f, f.getByTestId('pay'));
  await f.getByTestId('psp-page').waitFor({ timeout: 60000 });
  await pause(f, 1200);
  await tap(f, f.getByTestId('psp-approve'));
  await f.waitForFunction(() => /^(paid|issued)$/.test(document.querySelector('[data-testid=order-state]')?.getAttribute('data-state') || ''), null, { timeout: 60000 });
  mark(f, 'paid');
  const paidAt = Date.now();
  for (let i = 0; i < 40; i++) {
    if ((await board.innerText()).replace(/\n+/g, ' | ') !== before) { log('leaderboard moved after ms', Date.now() - paidAt); break; }
    await pause(p, 250);
  }
  mark(p, 'moved');
  log('after', (await board.innerText()).replace(/\n+/g, ' | '));
  await pause(p, 3500); await pause(f, 10);
  mark(p, 'end'); mark(f, 'end');
  await finish(f, 'promoter-fan');
  await finish(p, 'promoter-studio');
  process.exit(0);
})().catch((e) => { console.error('ERR', e.message.split('\n').slice(0, 4).join(' | ')); process.exit(1); });
