const { BASE, launch, ctx, log } = require('./lib');
(async()=>{ await launch({slowMo:0}); const p = await ctx('desktop','en');
for (const u of ['/s/nibiru/en/e/galaxia-2027/partner','/s/sample-nights/en/e/sample-night-dec-2026']) { const r = await p.goto(BASE+u); await p.waitForTimeout(2500); log(u, r.status(), (await p.locator('body').innerText()).replace(/\n+/g,' | ').slice(0,500)); }
process.exit(0);})();
