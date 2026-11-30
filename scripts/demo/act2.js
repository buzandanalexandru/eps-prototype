// Act 2: on-sale day. The organiser starts a rehearsal of Promenada's "General sale" (1,000 simulated
// fans, 10% bots, provider A down for 45 s, part of the fans through Ana Ionescu's tracked link),
// watches the live dashboard; a phone joins the rehearsal's waiting room; then the run's summary
// and the promoter leaderboard with simulated sales.
const { BASE, IDS, log, launch, ctx, pause, mark, tap, type, show, signInOrganiser, finish, saveState } = require('./lib');

(async () => {
  await launch();
  const s = await ctx('desktop', 'en');
  await signInOrganiser(s);
  const storage = await s.context().storageState();
  await s.context().close();

  const p = await ctx('desktop', 'en', 'act2', storage);
  await p.goto(`${BASE}/studio/sales/${IDS.promenadaSale}/simulator`);
  if (await p.getByTestId('rehearsal-create').isVisible().catch(() => false)) await p.getByTestId('rehearsal-create').click();
  await p.getByTestId('rehearsal').waitFor({ timeout: 60000 });
  const rehearsalId = await p.getByTestId('rehearsal').getAttribute('data-rehearsal-id');
  mark(p, 'start');
  await pause(p, 1500);
  await show(p, p.getByTestId('knob-fans'), { after: 600 });
  await type(p, p.getByTestId('knob-fans'), '1000');
  await type(p, p.getByTestId('knob-bot-share'), '0.1');
  if (await p.getByTestId('knob-ref').count()) {
    await p.getByTestId('knob-ref').first().check();
    await p.getByTestId('knob-ref-share').fill('0.3');
  }
  await p.getByTestId('knob-opens-in').fill('30');
  await p.getByTestId('knob-duration').fill('120');
  await show(p, p.getByTestId('knob-provider-a'), { after: 500 });
  await tap(p, p.getByTestId('knob-provider-a'), { after: 200 });
  await p.getByTestId('knob-provider-a').selectOption('outage');
  await type(p, p.getByTestId('knob-at'), '0');
  await type(p, p.getByTestId('knob-for'), '45');
  await pause(p, 800);
  // Start (wait if another rehearsal runs in this environment).
  const oldRun = (await p.getByTestId('simulator-run').getAttribute('data-run-id').catch(() => '')) || '';
  log('old run', oldRun);
  for (let i = 0; i < 30; i++) {
    await tap(p, p.getByTestId('simulator-start'));
    const err = p.getByTestId('simulator-start-error');
    await p.waitForFunction((old) => {
      const r = document.querySelector('[data-testid=simulator-run]');
      return document.querySelector('[data-testid=simulator-start-error]') || (r && r.getAttribute('data-run-id') && r.getAttribute('data-run-id') !== old);
    }, oldRun, { timeout: 30000 });
    if (!(await err.isVisible().catch(() => false))) { log('new run', await p.getByTestId('simulator-run').getAttribute('data-run-id')); break; }
    log('start refused:', await err.innerText()); await pause(p, 10000);
  }
  mark(p, 'started');
  await pause(p, 1500);
  await p.reload();
  await p.getByTestId('rehearsal').waitFor({ timeout: 60000 });
  const rid = await p.getByTestId('rehearsal').getAttribute('data-rehearsal-id');
  log('rehearsal', rehearsalId, '->', rid);

  // A phone joins the run's waiting room.
  const phone = await ctx('phone', 'en', 'act2-queue');
  const phoneDone = (async () => {
    await phone.goto(`${BASE}/s/nibiru-resort/en/queue?sale=${rid}`);
    mark(phone, 'start');
    const room = phone.getByTestId('waiting-room');
    await room.waitFor({ timeout: 60000 });
    for (let i = 0; i < 240; i++) {
      const st = await room.getAttribute('data-state').catch(() => null);
      if (i % 10 === 0) log('phone queue state', st);
      if (st === 'admitted' || st === 'ended') { mark(phone, st); break; }
      await pause(phone, 1000);
    }
    await pause(phone, 4000);
    mark(phone, 'end');
    await finish(phone, 'act2-queue');
  })().catch((e) => log('phone failed', e.message.split('\n')[0]));

  await p.goto(`${BASE}/studio/sales/${rid}/live`);
  await p.getByTestId('live-tiles').waitFor({ timeout: 60000 });
  mark(p, 'dashboard');
  const tile = async (id) => (await p.getByTestId(id).textContent().catch(() => '')).trim();
  let failoverAt = null;
  for (let i = 0; i < 360; i++) {
    await pause(p, 1000);
    if (!failoverAt && Number((await tile('tile-failovers')).replace(/\D/g, '')) > 0) { failoverAt = 1; mark(p, 'failover'); }
    if (await p.getByTestId('live-truth').isVisible().catch(() => false)) { mark(p, 'truth'); break; }
    if (i % 15 === 0) log('sold', await tile('tile-sold'), 'failovers', await tile('tile-failovers'));
  }
  await show(p, p.getByTestId('live-truth'), { after: 4000 });
  mark(p, 'dashEnd');
  await p.goto(`${BASE}/studio/sales/${IDS.promenadaSale}/simulator`);
  await p.getByTestId('simulator-summary').waitFor({ timeout: 120000 });
  mark(p, 'summary');
  await show(p, p.getByTestId('simulator-summary'), { block: 'start', after: 5000 });
  const summary = (await p.getByTestId('simulator-summary').innerText()).replace(/\n+/g, ' | ');
  log('summary', summary);
  await p.goto(`${BASE}/studio/events/${IDS.promenada}/promoters`);
  const board = p.getByTestId('leaderboard');
  await board.waitFor();
  mark(p, 'leaderboard');
  await pause(p, 1200);
  await tap(p, board.getByTestId('leaderboard-simulated'));
  await pause(p, 3500);
  log('leaderboard', (await board.innerText()).replace(/\n+/g, ' | '));
  mark(p, 'end');
  await finish(p, 'act2');
  await phoneDone;
  saveState({ act2Summary: summary });
  process.exit(0);
})().catch((e) => { console.error('ERR', e.message.split('\n').slice(0, 4).join(' | ')); process.exit(1); });
