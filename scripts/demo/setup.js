// Creates on production, as the demo organiser and through the app, the labelled sample data the
// demo scenes need. Idempotent: every part checks first and skips what exists. Never deletes.
//  1. A sample brand "Sample Club Nights" with one sample event inside the door window (the door
//     opens 7 days before an event), resale on, published.
//  2. Galaxia 2027: a hidden "VIP partner access" product, an access-only partner shop and its
//     access code; the NIBIRU Festivals shop republished.
//  3. Promenada access 2027 (the rehearsed sale): promoter Ana Ionescu, code ANA10, a tracked link.
// Usage: node scripts/demo/setup.js [YYYY-MM-DD of the sample night, default 5 days from now]
const { BASE, IDS, SAMPLE, log, launch, ctx, signInOrganiser, saveState } = require('./lib');

const day = process.argv[2] || new Date(Date.now() + 5 * 864e5).toISOString().slice(0, 10);
const next = new Date(Date.parse(day) + 864e5).toISOString().slice(0, 10);

async function publishBrand(p, brandId) {
  await p.goto(`${BASE}/studio/builder?brand=${brandId}`);
  await p.getByTestId('builder').waitFor({ timeout: 60000 });
  await p.waitForTimeout(2500);
  await p.getByTestId('tab-publish').click();
  await p.waitForTimeout(800);
  await p.getByTestId('publish').click();
  await p.getByTestId('publish-message').waitFor({ timeout: 60000 });
  log('publish', brandId, '->', await p.getByTestId('publish-message').textContent());
}

(async () => {
  await launch({ slowMo: 0 });
  const p = await ctx('desktop', 'en');
  await signInOrganiser(p);

  // 1. Sample brand and event.
  await p.goto(BASE + '/studio/brands');
  let brandLink = p.locator('main a', { hasText: 'Sample Club Nights' });
  if (!(await brandLink.count())) {
    await p.getByLabel('Brand name').fill('Sample Club Nights');
    await p.getByLabel('Shop address').fill(SAMPLE.brand);
    await p.locator('input[name=template][value=club]').check().catch(async () => {
      await p.getByText('Club nights', { exact: true }).click();
    });
    await p.getByRole('button', { name: 'Create brand' }).click();
    await p.waitForTimeout(3000);
    await p.goto(BASE + '/studio/brands');
    brandLink = p.locator('main a', { hasText: 'Sample Club Nights' });
    log('brand created');
  } else log('brand exists');
  const brandId = (await brandLink.first().getAttribute('href')).split('/').pop();

  await p.goto(BASE + '/studio/events');
  let evLink = p.locator('main a', { hasText: 'Sample night' });
  if (!(await evLink.count())) {
    await p.goto(BASE + '/studio/events/new');
    const f = p.getByTestId('new-event-form');
    await f.getByLabel('Brand').selectOption({ label: 'Sample Club Nights' });
    await f.getByLabel('Venue').selectOption({ label: 'Promenada' });
    await f.getByLabel('Name (Romanian)').fill('Noapte demo pe Promenada (date de test)');
    await f.getByLabel('Name (English)').fill('Sample night at Promenada (demo data)');
    await f.getByLabel('Description (Romanian)').fill('Eveniment de test pentru demonstrație: date de test, nu o petrecere reală.');
    await f.getByLabel('Description (English)').fill('A sample event for the demo: sample data, not a real party.');
    await f.getByLabel('Event address').fill(SAMPLE.event);
    await f.getByLabel('Starts').fill(`${day}T21:00`);
    await f.getByLabel('Ends').fill(`${next}T04:00`);
    await f.getByLabel('Opens').fill('21:00');
    await f.getByLabel('Closes').fill('04:00');
    await f.getByRole('button', { name: 'Create event' }).click();
    await p.waitForURL(/\/studio\/events\/[0-9a-f-]{36}$/, { timeout: 60000 });
    const url = new URL(p.url()).pathname;
    await p.goto(`${BASE}${url}/pools`);
    const pool = p.getByTestId('new-pool-form');
    await pool.getByLabel('Name', { exact: true }).fill('Promenada');
    await pool.getByLabel('Capacity').fill('800');
    await pool.getByRole('button', { name: 'Create pool' }).click();
    await p.getByTestId('pool-name').first().waitFor();
    await p.goto(`${BASE}${url}/products`);
    await p.getByLabel('Product type').selectOption('pass');
    await p.getByRole('button', { name: 'Add product' }).click();
    const pf = p.getByTestId('product-form');
    await pf.getByLabel('Name (Romanian)').fill('Acces general');
    await pf.getByLabel('Name (English)').fill('General Access');
    await pf.getByLabel('Zone').fill('Promenada');
    await pf.getByLabel(/^Price/).fill('120');
    await pf.getByLabel('Capacity pool').selectOption({ label: 'Promenada' });
    await pf.getByRole('button', { name: 'Create product' }).click();
    await p.waitForURL(/\/products\/[0-9a-f-]{36}$/, { timeout: 60000 });
    await p.goto(BASE + url);
    const rf = p.getByTestId('resale-form');
    await rf.getByTestId('resale-enabled').check();
    await rf.getByTestId('resale-close').fill('120');
    await rf.getByTestId('resale-fee').fill('5');
    await rf.getByRole('button').last().click();
    await rf.getByTestId('saved').waitFor({ timeout: 30000 });
    log('sample event created', url);
    await p.goto(BASE + '/studio/events');
    evLink = p.locator('main a', { hasText: 'Sample night' });
  } else log('sample event exists');
  const sampleEventId = (await evLink.first().getAttribute('href')).split('/').pop();
  await publishBrand(p, brandId);

  // 2. Partner VIP shop on Galaxia.
  const G = `${BASE}/studio/events/${IDS.galaxia}`;
  await p.goto(`${G}/shops`);
  await p.getByTestId('shop-list').waitFor();
  if (!(await p.locator(`[data-testid=shop-row][data-shop=${SAMPLE.shop}]`).count())) {
    await p.goto(`${G}/products`);
    if (!(await p.getByText('VIP partner access').count())) {
      await p.getByLabel('Product type').selectOption('pass');
      await p.getByRole('button', { name: 'Add product' }).click();
      const pf = p.getByTestId('product-form');
      await pf.getByLabel('Name (Romanian)').fill('Acces VIP partener');
      await pf.getByLabel('Name (English)').fill('VIP partner access');
      await pf.getByLabel('Zone').fill('VIP');
      await pf.getByLabel(/^Price/).fill('999');
      const pool = pf.getByLabel('Capacity pool');
      const opts = await pool.locator('option').evaluateAll((os) => os.map((o) => ({ v: o.value, t: o.textContent })));
      const pick = opts.find((o) => /VIP/i.test(o.t)) || opts.find((o) => o.v);
      await pool.selectOption(pick.v);
      await pf.getByLabel('Visible in the shop').uncheck();
      await pf.getByRole('button', { name: 'Create product' }).click();
      await p.waitForURL(/\/products\/[0-9a-f-]{36}$/, { timeout: 60000 });
      log('hidden product created in pool', pick.t);
    }
    await p.goto(`${G}/shops`);
    const form = p.getByTestId('shop-form');
    await form.getByTestId('shop-slug').fill(SAMPLE.shop);
    await form.getByTestId('shop-name-ro').fill('Partener VIP');
    await form.getByTestId('shop-name-en').fill('VIP partner shop');
    await form.getByTestId('shop-access-code').check();
    await form.getByRole('button', { name: 'Add shop' }).click();
    await p.locator(`[data-testid=shop-row][data-shop=${SAMPLE.shop}]`).waitFor({ timeout: 30000 });
    log('partner shop created');
  } else log('partner shop exists');
  await p.goto(`${G}/promoters`);
  if (!(await p.locator(`[data-testid=plain-code][data-code=${SAMPLE.code}]`).count())) {
    const code = p.getByTestId('code-form');
    await code.getByTestId('code-code').fill(SAMPLE.code);
    await code.getByTestId('code-kind').selectOption('access');
    await code.getByTestId('code-shop').selectOption(SAMPLE.shop);
    await code.getByLabel('VIP partner access').check();
    await code.getByTestId('code-add').click();
    await p.getByTestId('promoters-saved').waitFor({ timeout: 30000 });
    log('access code', await p.getByTestId('promoters-saved').innerText());
  } else log('access code exists');
  await publishBrand(p, IDS.festivalsBrand);

  // 3. Promoter on the rehearsed sale's event.
  await p.goto(`${BASE}/studio/events/${IDS.promenada}/promoters`);
  const ana = p.locator('[data-testid=promoter][data-name="Ana Ionescu"]');
  if (!(await ana.count())) {
    const pf = p.getByTestId('promoter-form');
    await pf.getByTestId('promoter-name').fill('Ana Ionescu');
    await pf.getByTestId('promoter-kind').selectOption('influencer');
    await pf.getByTestId('promoter-commission').fill('10');
    await pf.getByTestId('promoter-add').click();
    await ana.waitFor({ timeout: 30000 });
    log('promoter added');
  }
  if (!(await ana.locator('[data-testid=promoter-code][data-code=ANA10]').count())) {
    const cf = p.getByTestId('code-form');
    await cf.getByTestId('code-code').fill('ANA10');
    await cf.getByTestId('code-promoter').selectOption({ label: 'Ana Ionescu' });
    await cf.getByTestId('code-off').fill('10');
    await cf.getByTestId('code-add').click();
    await ana.locator('[data-testid=promoter-code][data-code=ANA10]').waitFor({ timeout: 30000 });
    log('code ANA10 added');
  }
  if (!(await ana.getByTestId('link-url').count())) {
    await ana.getByTestId('add-link').click();
    await ana.getByTestId('link-url').first().waitFor({ timeout: 30000 });
    log('link added');
  }
  saveState({ brandId, sampleEventId, sampleDay: day });
  log('done', { brandId, sampleEventId, day, errors: p.errors });
  await p.context().close();
  process.exit(0);
})().catch((e) => { console.error('ERR', e.message.split('\n').slice(0, 4).join(' | ')); process.exit(1); });
