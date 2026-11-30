// Act 3: the fan's night. Scenes: concierge (phone, RO, Galaxia), squad (a leader and two friends on
// phones, Galaxia), resale (sample night: a seller's rotating code, listed at face value, bought by a
// second fan) and door (box office: the seller's old code refused, the buyer's new one admitted).
const { BASE, SAMPLE, log, launch, ctx, pause, mark, tap, type, show, signInFan, signInOrganiser, finish, state } = require('./lib');
const GALAXIA = (l) => `${BASE}/s/nibiru/${l}/e/galaxia-2027`;
const email = (n) => `${n}-${Date.now().toString(36)}@example.test`;

async function pay(p, name, o = {}) {
  await p.getByTestId('order-state').waitFor({ timeout: 60000 });
  if (await p.getByTestId('contact-name').isVisible().catch(() => false)) {
    await type(p, p.getByTestId('contact-name'), name, { delay: 30, after: 200 });
    await type(p, p.getByTestId('contact-email'), email(name.toLowerCase().split(' ')[0]), { delay: 15, after: 200 });
  }
  await tap(p, p.getByTestId('method-hosted_card').first().locator('input'));
  await tap(p, p.getByTestId('pay'));
  await p.getByTestId('psp-page').waitFor({ timeout: 60000 });
  await pause(p, o.psp ?? 1200);
  await tap(p, p.getByTestId('psp-approve'));
  await p.waitForSelector('[data-testid=order-state][data-state=issued], [data-testid=order-state][data-state=paid]', { timeout: 60000 });
  await pause(p, 1500);
}

async function concierge() {
  const p = await ctx('phone', 'ro', 'concierge');
  await p.goto(GALAXIA('ro'));
  await p.waitForSelector('[data-testid=shop-tickets][data-availability=ok]', { timeout: 60000 });
  const panel = p.getByTestId('concierge');
  await p.locator('[data-testid=concierge][data-hydrated=yes]').waitFor({ timeout: 60000 });
  mark(p, 'start');
  await pause(p, 1200);
  await tap(p, panel.locator('summary'));
  await type(p, p.getByTestId('concierge-message'), 'weekend pentru 4, buget 600 lei de persoană', { delay: 40 });
  await tap(p, p.getByTestId('concierge-ask'));
  mark(p, 'ask');
  await p.locator('[data-testid=concierge-result]').waitFor({ timeout: 120000 });
  await p.waitForFunction(() => document.querySelector('[data-testid=concierge-result]')?.getAttribute('data-status') !== 'loading', null, { timeout: 120000 }).catch(() => {});
  mark(p, 'result');
  log('concierge status', await p.getByTestId('concierge-result').getAttribute('data-status'), (await p.getByTestId('concierge-result').innerText()).replace(/\n+/g, ' | ').slice(0, 400));
  await show(p, p.getByTestId('concierge-result'), { block: 'start', after: 3500 });
  if (await p.getByTestId('concierge-add').count()) {
    await tap(p, p.getByTestId('concierge-add'));
    await pause(p, 1500);
    await show(p, p.getByTestId('continue'), { after: 3000 });
  }
  mark(p, 'end');
  return finish(p, 'concierge');
}

async function squad() {
  const L = await ctx('phone', 'en', 'squad-leader');
  await L.goto(GALAXIA('en'));
  await L.waitForSelector('[data-testid=shop-tickets][data-availability=ok]', { timeout: 60000 });
  mark(L, 'start');
  const ga = L.locator('[data-testid=ticket-card]').filter({ has: L.getByRole('heading', { name: 'General Access', exact: true }) });
  await show(L, ga, { after: 600 });
  for (let i = 0; i < 3; i++) await tap(L, ga.getByTestId('plus'), { after: 300 });
  await tap(L, L.getByTestId('squad-buy'));
  await L.locator('[data-testid=squad-page][data-ready="1"]').waitFor({ timeout: 60000 });
  await pause(L, 1500);
  await type(L, L.getByTestId('squad-leader-name'), 'Ana');
  await tap(L, L.getByTestId('squad-start-button'));
  await L.waitForURL(/\/checkout\?order=/, { timeout: 60000 });
  await pay(L, 'Ana Pop');
  await tap(L, L.getByTestId('order-squad-link'));
  await L.getByTestId('squad-board').waitFor({ timeout: 60000 });
  await L.locator('[data-testid=squad-summary][data-state=active]').waitFor({ timeout: 30000 });
  mark(L, 'board');
  const links = [];
  for (const seat of [2, 3]) { const v = await L.getByTestId(`squad-link-${seat}`).inputValue(); links.push(new URL(v).pathname + new URL(v).search); }
  await show(L, L.getByTestId('squad-progress'), { after: 1000 });
  const friends = [['ro', 'Ioana', 'squad-friend1'], ['en', 'Mihai', 'squad-friend2']];
  const fp = [];
  for (const [i, [loc, name, rec]] of friends.entries()) {
    const f = await ctx('phone', loc, rec);
    fp.push(f);
    await f.goto(BASE + links[i].replace(/^\/s\/nibiru\/(en|ro)\//, `/s/nibiru/${loc}/`));
    await f.locator('[data-testid=squad-page][data-ready="1"]').waitFor({ timeout: 60000 });
    mark(f, 'start');
    await pause(f, 1500);
    await type(f, f.getByTestId('squad-join-name'), name);
    await tap(f, f.getByTestId('squad-pay-my-share'));
    await f.waitForURL(/\/checkout\?order=/, { timeout: 60000 });
    await pay(f, name + ' Pop');
    mark(f, 'paid');
    await pause(L, 500);
  }
  await L.waitForFunction(() => /3 of 3 paid/.test(document.querySelector('[data-testid=squad-progress]')?.textContent || ''), null, { timeout: 60000 }).catch(() => log('leader board not 3/3'));
  mark(L, 'full');
  await show(L, L.getByTestId('squad-progress'), { after: 4000 });
  log('squad', await L.getByTestId('squad-progress').innerText());
  mark(L, 'end');
  for (const f of fp) { await pause(f, 500); mark(f, 'end'); }
  await finish(fp[0], 'squad-friend1');
  await finish(fp[1], 'squad-friend2');
  await finish(L, 'squad-leader');
}

async function resaleDoor() {
  const st = state();
  const EV = `${BASE}/s/${SAMPLE.brand}`;
  // Seller: signs in and buys off camera.
  const sPrep = await ctx('phone', 'en');
  await signInFan(sPrep);
  await sPrep.goto(`${EV}/en/e/${SAMPLE.event}`);
  await sPrep.waitForSelector('[data-testid=shop-tickets][data-availability=ok]', { timeout: 60000 });
  await sPrep.locator('[data-testid=ticket-card]').first().getByTestId('plus').click();
  await sPrep.getByTestId('continue').click();
  await sPrep.waitForURL(/\/checkout\?order=/, { timeout: 60000 });
  await sPrep.getByTestId('contact-name').fill('Ana Pop');
  await sPrep.getByTestId('contact-email').fill(email('seller'));
  await sPrep.getByTestId('method-hosted_card').first().locator('input').check();
  await sPrep.getByTestId('pay').click();
  await sPrep.getByTestId('psp-approve').click({ timeout: 60000 });
  await sPrep.waitForSelector('[data-testid=order-state][data-state=issued]', { timeout: 60000 });
  await sPrep.goto(BASE + '/wallet');
  await sPrep.getByTestId('trip-item').first().waitFor({ timeout: 60000 });
  const ticketId = await sPrep.getByTestId('trip-item').first().getAttribute('data-ticket-id');
  const sStore = await sPrep.context().storageState();
  await sPrep.context().close();
  log('seller ticket', ticketId);

  // Buyer signs in off camera.
  const bPrep = await ctx('phone', 'ro');
  await signInFan(bPrep);
  const bStore = await bPrep.context().storageState();
  await bPrep.context().close();
  // Door device prepared off camera.
  const dPrep = await ctx('desktop', 'en');
  await signInOrganiser(dPrep);
  const dStore = await dPrep.context().storageState();
  await dPrep.context().close();

  // Scene: seller names the ticket, the code rotates, sells at face value.
  const S = await ctx('phone', 'en', 'resale-seller', sStore);
  await S.goto(`${BASE}/wallet/tickets/${ticketId}`);
  await S.locator('[data-testid=name-input], [data-testid=live-code]').first().waitFor({ timeout: 60000 });
  mark(S, 'start');
  await pause(S, 1000);
  if (await S.getByTestId('name-input').count()) {
    await type(S, S.getByTestId('name-input'), 'Ana Pop');
    await tap(S, S.getByTestId('name-save'));
  }
  await S.getByTestId('live-code').waitFor({ timeout: 30000 });
  mark(S, 'code');
  await show(S, S.getByTestId('live-code'), { after: 500 });
  const w0 = await S.getByTestId('live-code').getAttribute('data-window');
  await S.waitForFunction((w) => document.querySelector('[data-testid=live-code]')?.getAttribute('data-window') !== w, w0, { timeout: 90000 }).catch(() => log('no rotation seen'));
  mark(S, 'rotated');
  await pause(S, 2500);
  const oldCode = await S.getByTestId('live-code').getAttribute('data-code');
  await tap(S, S.getByTestId('sell'));
  await pause(S, 2500);
  log('sell form', (await S.locator('main').innerText()).split('\n').filter((l) => /receive|primești|face|fee/i.test(l)).join(' | '));
  await tap(S, S.getByTestId('sell-confirm'));
  await S.getByTestId('listed').waitFor({ timeout: 30000 });
  const listingId = await S.getByTestId('listed').getAttribute('data-listing-id');
  await show(S, S.getByTestId('listed'), { after: 2500 });
  mark(S, 'listed');

  // Buyer on a phone in RO buys the listing.
  const B = await ctx('phone', 'ro', 'resale-buyer', bStore);
  await B.goto(`${EV}/ro/e/${SAMPLE.event}`);
  await B.waitForSelector('[data-testid=shop-tickets][data-availability=ok]', { timeout: 60000 });
  mark(B, 'start');
  const row = B.locator(`[data-testid=resale-listing][data-listing="${listingId}"]`);
  await row.waitFor({ timeout: 60000 });
  await show(B, row, { after: 2000 });
  await tap(B, row.getByTestId('resale-buy'));
  await B.waitForURL(/\/checkout\?order=/, { timeout: 60000 });
  await pause(B, 1500);
  await pay(B, 'Dan Ionescu');
  mark(B, 'bought');
  await B.goto(`${BASE}/wallet/tickets/${ticketId}`);
  await B.locator('[data-testid=name-input], [data-testid=live-code]').first().waitFor({ timeout: 60000 });
  if (await B.getByTestId('name-input').count()) {
    await type(B, B.getByTestId('name-input'), 'Dan Ionescu');
    await tap(B, B.getByTestId('name-save'));
  }
  await B.getByTestId('live-code').waitFor({ timeout: 30000 });
  await show(B, B.getByTestId('live-code'), { after: 2000 });
  mark(B, 'newcode');

  // The seller's ticket is gone.
  await S.goto(`${BASE}/wallet/tickets/${ticketId}`);
  await S.getByTestId('ticket-moved').waitFor({ timeout: 30000 });
  await show(S, S.getByTestId('ticket-moved'), { after: 3000 });
  mark(S, 'end');

  // Door: the old code is refused, the new one admitted.
  const D = await ctx('desktop', 'en', 'door', dStore);
  await D.goto(`${BASE}/door/${st.sampleEventId}`);
  await D.getByTestId('door-gate').waitFor({ timeout: 60000 });
  mark(D, 'start');
  await type(D, D.getByTestId('door-gate'), 'Gate A');
  await tap(D, D.getByTestId('door-prepare'));
  await D.getByTestId('door-ready').waitFor({ timeout: 60000 });
  await pause(D, 1500);
  await type(D, D.getByTestId('door-code-input'), oldCode, { delay: 8 });
  await tap(D, D.getByTestId('door-check'));
  await D.getByTestId('door-result').waitFor({ timeout: 30000 });
  mark(D, 'old');
  log('door old:', (await D.getByTestId('door-result').innerText()).replace(/\n+/g, ' | '));
  await D.getByTestId('door-result').waitFor({ state: 'hidden', timeout: 20000 }).catch(() => {});
  await pause(D, 1000);
  const newCode = await B.getByTestId('live-code').getAttribute('data-code');
  await type(D, D.getByTestId('door-code-input'), newCode, { delay: 8 });
  await tap(D, D.getByTestId('door-check'));
  await D.getByTestId('door-result').waitFor({ timeout: 20000 });
  mark(D, 'new');
  log('door new:', (await D.getByTestId('door-result').innerText()).replace(/\n+/g, ' | '));
  await pause(D, 3000);
  mark(D, 'end');
  mark(B, 'end');
  await finish(B, 'resale-buyer');
  await finish(S, 'resale-seller');
  await finish(D, 'door');
}

(async () => {
  await launch();
  const which = process.argv[2] || 'all';
  if (which === 'concierge' || which === 'all') await concierge();
  if (which === 'squad' || which === 'all') await squad();
  if (which === 'resale' || which === 'all') await resaleDoor();
  process.exit(0);
})().catch((e) => { console.error('ERR', e.message.split('\n').slice(0, 4).join(' | ')); process.exit(1); });
