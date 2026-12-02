// Renders docs/deliverables/vision.<lang>.md to a one-page A4 PDF next to it, and checks the page
// count. Usage: node scripts/vision-pdf.js [en|ro|<name>.<lang> ...]   (default: en ro; e.g. part4.ro)
const fs = require('fs');
const path = require('path');
const { chromium } = require(path.join(__dirname, '../node_modules/playwright'));

const esc = (s) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;');
const inline = (s) => esc(s).replace(/\*\*(.+?)\*\*/g, '<strong>$1</strong>').replace(/`(.+?)`/g, '<code>$1</code>');
function html(md, lang) {
  const out = [];
  let list = false;
  for (const line of md.split('\n')) {
    if (line.startsWith('- ')) { if (!list) out.push('<ul>'); list = true; out.push(`<li>${inline(line.slice(2))}</li>`); continue; }
    if (list) { out.push('</ul>'); list = false; }
    if (line.startsWith('# ')) out.push(`<h1>${inline(line.slice(2))}</h1>`);
    else if (line.startsWith('## ')) out.push(`<h2>${inline(line.slice(3))}</h2>`);
    else if (line.trim()) out.push(`<p>${inline(line)}</p>`);
  }
  if (list) out.push('</ul>');
  return `<!doctype html><html lang="${lang}"><meta charset="utf-8"><style>
    @page { size: A4; margin: 12mm 14mm; }
    body { font: 9.6pt/1.36 "DejaVu Sans", Arial, sans-serif; color: #15171c; margin: 0; }
    h1 { font-size: 15pt; margin: 0 0 4pt; color: #5b21b6; }
    h2 { font-size: 11pt; margin: 7pt 0 2pt; color: #5b21b6; }
    p { margin: 0 0 3pt; } ul { margin: 0 0 3pt; padding-left: 13pt; } li { margin: 0 0 1.5pt; }
    code { font-size: 8.8pt; }
  </style><body>${out.join('\n')}</body></html>`;
}

(async () => {
  const langs = process.argv.slice(2).length ? process.argv.slice(2) : ['en', 'ro'];
  const browser = await chromium.launch();
  let bad = 0;
  for (const lang of langs) {
    const base = lang.includes('.') ? lang : `vision.${lang}`;
    const md = fs.readFileSync(path.join(__dirname, `../docs/deliverables/${base}.md`), 'utf8');
    const page = await browser.newPage();
    await page.setContent(html(md, base.split('.').pop()), { waitUntil: 'load' });
    const file = path.join(__dirname, `../docs/deliverables/${base}.pdf`);
    const pdf = await page.pdf({ path: file, format: 'A4', printBackground: true, preferCSSPageSize: true });
    const pages = (pdf.toString('latin1').match(/\/Type\s*\/Page[^s]/g) || []).length;
    console.log(`${lang}: ${pages} page(s), ${md.split(/\s+/).length} words -> ${path.relative(process.cwd(), file)}`);
    if (pages !== 1) bad++;
  }
  await browser.close();
  process.exit(bad ? 1 : 0);
})();
