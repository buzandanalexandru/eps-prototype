const { chromium } = require('playwright');
const BASE='https://eps-prototype.vercel.app';
(async()=>{const b=await chromium.launch();const c=await b.newContext({viewport:{width:1440,height:900}});await c.addCookies([{name:'NEXT_LOCALE',value:'en',url:BASE}]);const p=await c.newPage();
await p.goto(BASE+'/sign-in');await p.getByTestId('demo-organiser').click();await p.waitForURL(/\/studio/,{timeout:60000});
for (const path of process.argv.slice(2)) { await p.goto(BASE+path); await p.waitForTimeout(2500);
console.log('=== '+path+'\n'+(await p.locator('main').innerText()).slice(0,3000));
const links=await p.$$eval('main a',as=>as.map(a=>a.getAttribute('href')).filter(h=>h&&h.startsWith('/')));console.log('LINKS',[...new Set(links)].join(' '));}
await b.close();})();
