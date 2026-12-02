// Act 2, fan side: after the waiting room lets them in, a fan on a phone buys a Promenada ticket on the
// NIBIRU Resort shop (sample data), pays at the simulated provider and gets the ticket in the wallet.
// compose.py puts it beside the rehearsal's live dashboard (it replaces the earlier queue-only clip).
const { BASE, log, launch, ctx, pause, mark, tap, type, finish } = require('./lib');
const email = (n) => `${n}-${Date.now().toString(36)}@example.test`;

(async () => {
  await launch();
  const p = await ctx('phone', 'en', 'act2-buy');
  await p.goto(`${BASE}/s/nibiru-resort/en/e/promenada-2027`);
  await p.waitForSelector('[data-testid=shop-tickets][data-availability=ok]', { timeout: 60000 });
  mark(p, 'start');
  await pause(p, 1200);
  const card = p.locator('[data-testid=ticket-card]').first();
  await card.scrollIntoViewIfNeeded();
  await pause(p, 800);
  const day = card.getByTestId('choose-day');
  await tap(p, day, { after: 300 });
  const v = await day.evaluate((el) => [...el.options].find((o) => o.value && !o.disabled)?.value);
  await day.selectOption(v);
  await pause(p, 700);
  await tap(p, card.getByTestId('plus'), { after: 700 });
  await tap(p, p.getByTestId('continue'));
  // The sale has a waiting room: the fan waits, is let in, and lands on checkout.
  await p.waitForURL(/\/queue\?|\/checkout\?order=/, { timeout: 60000 });
  if (/\/queue\?/.test(p.url())) {
    mark(p, 'queue');
    const room = p.getByTestId('waiting-room');
    for (let i = 0; i < 300 && /\/queue\?/.test(p.url()); i++) {
      if (i % 10 === 0) log('queue state', await room.getAttribute('data-state').catch(() => null));
      await pause(p, 1000);
    }
    mark(p, 'admitted');
  }
  await p.waitForURL(/\/checkout\?order=/, { timeout: 120000 });
  await p.getByTestId('order-state').waitFor({ timeout: 60000 });
  mark(p, 'checkout');
  await pause(p, 1000);
  if (await p.getByTestId('contact-name').isVisible().catch(() => false)) {
    await type(p, p.getByTestId('contact-name'), 'Ioana Marin', { delay: 30, after: 200 });
    await type(p, p.getByTestId('contact-email'), email('ioana'), { delay: 15, after: 200 });
  }
  await tap(p, p.getByTestId('method-hosted_card').first().locator('input'));
  await tap(p, p.getByTestId('pay'));
  await p.getByTestId('psp-page').waitFor({ timeout: 60000 });
  mark(p, 'psp');
  await pause(p, 1500);
  await tap(p, p.getByTestId('psp-approve'));
  await p.waitForSelector('[data-testid=order-state][data-state=issued], [data-testid=order-state][data-state=paid]', { timeout: 60000 });
  mark(p, 'paid');
  await pause(p, 3500);
  mark(p, 'end');
  await finish(p, 'act2-buy');
  process.exit(0);
})().catch((e) => { console.error('ERR', e.message.split('\n').slice(0, 4).join(' | ')); process.exit(1); });
