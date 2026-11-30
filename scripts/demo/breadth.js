// Breadth montage: upgrade (pay the difference), the
// partner VIP shop behind an access code, signed webhooks, the marketplace, and an AI assistant over
// MCP handing the fan a cart link into the organiser's own shop.
const { BASE, IDS, SAMPLE, log, launch, ctx, pause, mark, tap, type, show, signInFan, signInOrganiser, finish } = require('./lib');
const GAL = (l) => `${BASE}/s/nibiru/${l}/e/galaxia-2027`;

async function upgrade() {
  const s = await ctx('phone', 'en');
  await signInFan(s);
  await s.goto(GAL('en'));
  await s.waitForSelector('[data-testid=shop-tickets][data-availability=ok]', { timeout: 60000 });
  const ga = s.locator('[data-testid=ticket-card]').filter({ has: s.getByRole('heading', { name: 'General Access', exact: true }) });
  await ga.getByTestId('plus').click();
  await s.getByTestId('continue').click();
  await s.waitForURL(/\/checkout\?order=/, { timeout: 60000 });
  await s.getByTestId('contact-name').fill('Maria Pop');
  await s.getByTestId('contact-email').fill(`up-${Date.now()}@example.test`);
  await s.getByTestId('method-hosted_card').first().locator('input').check();
  await s.getByTestId('pay').click();
  await s.getByTestId('psp-approve').click({ timeout: 60000 });
  await s.waitForSelector('[data-testid=order-state][data-state=issued]', { timeout: 60000 });
  await s.goto(BASE + '/wallet');
  await s.getByTestId('trip-item').first().waitFor({ timeout: 60000 });
  const id = await s.getByTestId('trip-item').first().getAttribute('data-ticket-id');
  await s.goto(`${BASE}/wallet/tickets/${id}`);
  if (await s.getByTestId('name-input').count()) { await s.getByTestId('name-input').fill('Maria Pop'); await s.getByTestId('name-save').click(); await s.getByTestId('live-code').waitFor({ timeout: 30000 }); }
  const st = await s.context().storageState();
  await s.context().close();
  const p = await ctx('phone', 'en', 'b-upgrade', st);
  await p.goto(`${BASE}/wallet/tickets/${id}`);
  await p.getByTestId('upgrade').first().waitFor({ timeout: 60000 });
  mark(p, 'start');
  await show(p, p.getByTestId('upgrade').first(), { after: 1500 });
  await tap(p, p.getByTestId('upgrade').first());
  await p.waitForURL(/\/checkout\?order=/, { timeout: 60000 });
  await p.getByTestId('order-kind-note').waitFor();
  log('upgrade note', await p.getByTestId('order-kind-note').innerText());
  await show(p, p.getByTestId('order-kind-note'), { after: 4000 });
  mark(p, 'end');
  await finish(p, 'b-upgrade');
}

async function webhooksAndMarketplace(store) {
  // The lottery is left out: creating one on production returned invalid_request (reported in the PR).
  const w = await ctx('desktop', 'en', 'b-webhooks', store);
  await w.goto(`${BASE}/studio/webhooks`);
  await w.waitForLoadState('networkidle').catch(() => {});
  mark(w, 'start');
  await pause(w, 1500);
  const demo = w.getByRole('button', { name: 'Use the demo receiver' });
  if (await demo.count()) { await tap(w, demo); await pause(w, 1000); }
  await show(w, w.getByText('Verify a delivery'), { after: 4000 });
  mark(w, 'end');
  await finish(w, 'b-webhooks');

  const m = await ctx('desktop', 'en', 'b-marketplace');
  await m.goto(`${BASE}/marketplace`);
  await m.waitForLoadState('networkidle').catch(() => {});
  mark(m, 'start');
  await pause(m, 2500);
  await m.mouse.wheel(0, 400); await pause(m, 2500);
  mark(m, 'end');
  await finish(m, 'b-marketplace');
}

async function partner() {
  const p = await ctx('phone', 'en', 'b-partner');
  await p.goto(`${BASE}/s/nibiru/en/e/galaxia-2027/${SAMPLE.shop}`);
  await p.getByTestId('shop-needs-code').waitFor({ timeout: 60000 });
  mark(p, 'start');
  await show(p, p.getByTestId('shop-needs-code'), { after: 1200 });
  await type(p, p.getByTestId('code-input'), SAMPLE.code);
  await tap(p, p.getByTestId('code-apply'));
  await p.getByTestId('code-applied').waitFor({ timeout: 30000 });
  await show(p, p.getByTestId('ticket-card').first(), { after: 3500 });
  mark(p, 'end');
  await finish(p, 'b-partner');
}

async function mcp() {
  let id = 0;
  const call = async (name, args) => {
    const r = await fetch(BASE + '/api/mcp', { method: 'POST', headers: { 'content-type': 'application/json', accept: 'application/json, text/event-stream', 'mcp-protocol-version': '2025-06-18' }, body: JSON.stringify({ jsonrpc: '2.0', id: ++id, method: 'tools/call', params: { name, arguments: args } }) });
    return (await r.json()).result.structuredContent;
  };
  const found = await call('search_events', { query: 'Galaxia' });
  const ev = found.events.find((e) => e.shop_url.includes('/e/galaxia-2027'));
  const det = await call('get_event', { event_id: ev.event_id });
  const t = det.products.find((x) => x.type !== 'add_on' && x.availability !== 'sold_out' && !x.days.length && !x.needs_time_choice);
  const link = await call('create_cart_link', { event_id: ev.event_id, items: [{ product_id: t.product_id, quantity: 2 }] });
  const esc = (s) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;');
  const lines = [
    ['#8be9fd', `POST ${BASE}/api/mcp   (an AI assistant, over MCP)`],
    ['#f1fa8c', `→ tools/call search_events {"query": "Galaxia"}`],
    ['#e6e6e6', `← ${ev.name ?? 'Galaxia 2027'} · sample_data: ${ev.sample_data} · ${ev.shop_url}`],
    ['#f1fa8c', `→ tools/call get_event {"event_id": "${ev.event_id.slice(0, 8)}…"}`],
    ['#e6e6e6', `← ${det.products.length} products, all-in prices · ${t.name}`],
    ['#f1fa8c', `→ tools/call create_cart_link {"items": [{"product": "${t.name}", "quantity": 2}]}`],
    ['#50fa7b', `← cart_url: ${link.cart_url.slice(0, 70)}…`],
  ];
  const p = await ctx('desktop', 'en', 'b-mcp');
  await p.setContent(`<html><body style="margin:0;background:#1e1f29;color:#e6e6e6;font:22px/1.6 ui-monospace,Menlo,monospace;padding:48px"><div style="color:#888;margin-bottom:18px">Live call to production, recorded ${new Date().toISOString().slice(0, 10)}</div><div id=o></div></body></html>`);
  mark(p, 'start');
  for (const [c, l] of lines) { await p.evaluate(([c, l]) => { const d = document.createElement('div'); d.style.color = c; d.innerHTML = l; document.getElementById('o').appendChild(d); }, [c, esc(l)]); await pause(p, 1100); }
  await pause(p, 1500);
  const u = new URL(link.cart_url);
  await p.goto(BASE + u.pathname);
  await p.getByTestId('cart-handoff').waitFor({ timeout: 60000 });
  await show(p, p.locator(`[data-testid=ticket-card][data-product="${t.product_id}"]`), { after: 4000 });
  mark(p, 'end');
  await finish(p, 'b-mcp');
}

(async () => {
  await launch();
  const which = process.argv[2] || 'all';
  const s = await ctx('desktop', 'en'); await signInOrganiser(s); const store = await s.context().storageState(); await s.context().close();
  if (['all', 'upgrade'].includes(which)) await upgrade();
  if (['all', 'webhooks'].includes(which)) await webhooksAndMarketplace(store);
  if (['all', 'partner'].includes(which)) await partner();
  if (['all', 'mcp'].includes(which)) await mcp();
  process.exit(0);
})().catch((e) => { console.error('ERR', e.message.split('\n').slice(0, 4).join(' | ')); process.exit(1); });
