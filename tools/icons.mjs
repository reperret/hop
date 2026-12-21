// Génère les icônes d'application PNG (PWA, iOS) à partir de web/assets/icons/logo.svg, via Chrome headless.
//   node tools/icons.mjs
import { execFileSync } from 'node:child_process';
import { mkdtempSync, readFileSync, writeFileSync, existsSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';

const CHROME = [
  'C:/Program Files/Google/Chrome/Application/chrome.exe',
  '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
  '/usr/bin/google-chrome',
].find(existsSync);
if (!CHROME) throw new Error('Chrome introuvable');

const OUT = resolve('web/assets/icons');
const LOGO = readFileSync(join(OUT, 'logo.svg'), 'utf8');

// scale = part du côté occupée par le logo. Maskable : Android peut rogner jusqu'à un cercle
// de 80 % du côté, le logo doit tenir dedans avec de l'air.
const ICONS = [
  { file: 'icon-192.png', size: 192, scale: 0.72 },
  { file: 'icon-512.png', size: 512, scale: 0.72 },
  { file: 'maskable-512.png', size: 512, scale: 0.56 },
  { file: 'apple-touch-icon.png', size: 180, scale: 0.74 },
];

const tmp = mkdtempSync(join(tmpdir(), 'fc-icons-'));
for (const { file, size, scale } of ICONS) {
  const m = Math.round(size * scale);
  const svg = LOGO.replace('<svg ', `<svg width="${m}" height="${m}" `);
  const html = `<!doctype html><html><body style="margin:0;background:#ffffff;width:${size}px;height:${size}px;display:grid;place-items:center">${svg}</body></html>`;
  const page = join(tmp, file + '.html');
  writeFileSync(page, html);
  execFileSync(CHROME, ['--headless=new', '--disable-gpu', '--hide-scrollbars', `--window-size=${size},${size}`,
    `--screenshot=${join(OUT, file)}`, 'file:///' + page.replace(/\\/g, '/')], { stdio: 'ignore' });
  console.log('✓', file);
}
