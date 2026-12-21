// Vérifie la syntaxe et les imports/exports ES des modules dans web/assets/*.js (sans dépendance).
//   node tools/check-js.mjs
import { readdirSync, readFileSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import vm from 'node:vm';

const dir = resolve(dirname(fileURLToPath(import.meta.url)), '../web/assets');
const files = readdirSync(dir).filter((f) => f.endsWith('.js')).sort();
const exportsMap = new Map();
let errs = 0;

for (const f of files) {
  const src = readFileSync(join(dir, f), 'utf8');
  const ex = new Set();
  for (const m of src.matchAll(/\bexport\s+(?:async\s+)?(?:function|const|let|var)\s+([$\w]+)/g)) {
    ex.add(m[1]);
  }
  exportsMap.set(f, ex);

  const stripped = src
    .replace(/^import\s+[\s\S]*?from\s+['"][^'"]+['"];?/gm, '')
    .replace(/^export\s+(?=(?:async\s+)?(?:function|const|let|var))/gm, '');
  try {
    new vm.Script(stripped, { filename: f });
  } catch (e) {
    console.error(`ERREUR syntaxe dans ${f}:`, e.message);
    errs++;
  }
}

for (const f of files) {
  const src = readFileSync(join(dir, f), 'utf8');
  for (const m of src.matchAll(/import\s*\{([^}]+)\}\s*from\s*['"]\.\/([^'"]+)['"]/g)) {
    const target = m[2];
    const ex = exportsMap.get(target);
    if (!ex) {
      console.error(`ERREUR ${f}: module cible introuvable ./${target}`);
      errs++;
      continue;
    }
    for (const part of m[1].split(',')) {
      const sym = part.trim().split(/\s+as\s+/)[0]?.trim();
      if (sym && !ex.has(sym)) {
        console.error(`ERREUR ${f}: symbole "${sym}" non exporté par ./${target}`);
        errs++;
      }
    }
  }
}

const allExports = new Map();
for (const [f, ex] of exportsMap) {
  for (const sym of ex) {
    if (sym.length >= 2) allExports.set(sym, f);
  }
}

for (const f of files) {
  const src = readFileSync(join(dir, f), 'utf8');
  const imported = new Set();
  for (const m of src.matchAll(/import\s*\{([^}]+)\}\s*from\s*['"][^'"]+['"]/g)) {
    for (const part of m[1].split(',')) {
      const a = part.trim().split(/\s+as\s+/);
      imported.add((a[1] || a[0]).trim());
    }
  }
  const declared = new Set();
  for (const m of src.matchAll(/\b(?:function|const|let|var)\s+([$\w]+)/g)) {
    declared.add(m[1]);
  }
  const clean = src.replace(/\/\/.*$/gm, '').replace(/\/\*[\s\S]*?\*\//g, '');
  for (const [sym, fromFile] of allExports) {
    if (fromFile === f || imported.has(sym) || declared.has(sym)) continue;
    const re = new RegExp(`(?<![.\\w$])${sym.replace('$', '\\$')}\\s*[(.]`, 'g');
    if (re.test(clean)) {
      console.error(`ERREUR ${f}: symbole "${sym}" utilisé sans import depuis ./${fromFile}`);
      errs++;
    }
  }
}

if (errs) process.exit(1);
console.log(`✓ ${files.length} modules ES vérifiés sans erreur`);
