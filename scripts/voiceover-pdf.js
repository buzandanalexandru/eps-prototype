// Renders docs/deliverables/voiceover-transcript[.ro].md to a PDF for reading aloud while recording:
// large type, one block per scene. Usage: node scripts/voiceover-pdf.js [en|ro ...]   (default: en ro)
const fs = require('fs');
const path = require('path');
const { chromium } = require(path.join(__dirname, '../node_modules/playwright'));

const esc = (s) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;');
const inline = (s) => esc(s).replace(/\*\*(.+?)\*\*/g, '<strong>$1</strong>').replace(/`(.+?)`/g, '<code>$1</code>');
function html(md, lang) {
  const out = [];
  let intro = true;
  for (const line of md.split('\n')) {
    if (line.startsWith('# ')) out.push(`<h1>${inline(line.slice(2))}</h1>`);
    else if (line.startsWith('## ')) { intro = false; out.push(`<h2>${inline(line.slice(3))}</h2>`); }
    else if (line.trim()) out.push(`<p class="${intro ? 'note' : 'vo'}">${inline(line)}</p>`);
  }
  return `<!doctype html><html lang="${lang}"><meta charset="utf-8"><style>
    @page { size: A4; margin: 16mm 18mm; }
    body { font-family: "DejaVu Sans", Arial, sans-serif; color: #15171c; margin: 0; }
    h1 { font-size: 17pt; margin: 0 0 6pt; color: #5b21b6; }
    h2 { font-size: 13pt; margin: 16pt 0 5pt; color: #5b21b6; break-after: avoid; }
    p.note { font-size: 9.5pt; line-height: 1.4; color: #555; margin: 0 0 4pt; }
    p.vo { font-size: 14pt; line-height: 1.6; margin: 0 0 6pt; break-inside: avoid; }
    code { font-size: 90%; }
  </style><body>${out.join('\n')}</body></html>`;
}

(async () => {
  const langs = process.argv.slice(2).length ? process.argv.slice(2) : ['en', 'ro'];
  const browser = await chromium.launch();
  for (const lang of langs) {
    const base = lang === 'en' ? 'voiceover-transcript' : `voiceover-transcript.${lang}`;
    const md = fs.readFileSync(path.join(__dirname, `../docs/deliverables/${base}.md`), 'utf8');
    const page = await browser.newPage();
    await page.setContent(html(md, lang), { waitUntil: 'load' });
    const file = path.join(__dirname, `../docs/deliverables/${base}.pdf`);
    const pdf = await page.pdf({ path: file, format: 'A4', printBackground: true, preferCSSPageSize: true });
    const pages = (pdf.toString('latin1').match(/\/Type\s*\/Page[^s]/g) || []).length;
    console.log(`${lang}: ${pages} page(s) -> ${path.relative(process.cwd(), file)}`);
    await page.close();
  }
  await browser.close();
})();
