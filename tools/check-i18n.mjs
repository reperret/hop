// Vérification de la couverture des traductions FR/EN (le français est la langue source).
//
//   node tools/check-i18n.mjs        (depuis la racine)
//
// Contrôles :
//   A. HTML (index/share/drop/api.html) : chaque nœud texte et attribut visible
//      (placeholder, title, aria-label, alt) doit être couvert — dictionnaire, ou motif
//      dans les zones PATTERN_ROOTS (chaînes dynamiques rendues par le serveur).
//      Les blocs <script>/<style>/<pre>/<code>/<textarea>/<svg> sont ignorés, comme au runtime.
//   B. JS : chaque chaîne passée à t() ou armed() doit être une clé EXACTE du dictionnaire.
//   C. JS : chaque mot passé à plural() doit être dans PLURAL_EN ou le dictionnaire.
//   D. JS : les codes tError('code') doivent avoir une entrée error.<code> (avertissement
//      sinon : le repli sur le message serveur existe, mais la traduction manquera).
//   E. JS : chaîne française passée SANS t() à une fonction UI (toast, announce, formError,
//      flash, iconButton, actButton, copyText, el, setAttribute) ou à .title/.placeholder — erreur.
//      fmt.js est exclu de ce contrôle (localisation inline via lang(), volontairement hors dictionnaire).
//   F. Fragments de templates Go ({{…}}) et chunks de template literals non couverts —
//      avertissements pour revue manuelle.
//
// Limites assumées : les regex JavaScript contenant des guillemets ou des accolades
// non appariées peuvent fausser l'analyse (aucun cas connu dans web/assets) ; le contenu
// des template literals sans accents français n'est pas vérifié.
//
// Code de sortie : 0 = pas d'erreur (avertissements possibles), 1 = erreurs.
import { readFileSync, readdirSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { dictionary, patterns, lookupEn, PATTERN_ROOTS } from '../web/assets/i18n.js';
import { PLURAL_EN } from '../web/assets/fmt.js';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const webDir = join(root, 'web');
const assetsDir = join(webDir, 'assets');

const HTML_FILES = ['index.html', 'share.html', 'drop.html', 'api.html'];
const SKIP_TAGS = new Set(['script', 'style', 'pre', 'code', 'textarea', 'svg', 'noscript']);
const VOID_TAGS = new Set(['area', 'base', 'br', 'col', 'embed', 'hr', 'img', 'input', 'link', 'meta', 'param', 'source', 'track', 'wbr', 'path', 'circle', 'rect', 'line', 'polyline', 'polygon', 'ellipse', 'stop', 'use']);
const ATTRS = ['placeholder', 'title', 'aria-label', 'alt'];
const TEMPLATE_RE = /\{\{[\s\S]*?\}\}/g;
const FR_CHARS = /[àâäéèêëîïôöùûüçœ«»’]/u;

// Chaînes volontairement non traduites (marque, exemples génériques, unités, symboles).
const SKIP = new Set([
  'hop', 'FR', 'EN', 'ZIP', 'Zip', 'PNG', 'TXT', 'PDF', 'SVG', 'QR', 'MIT',
  'Build', 'Open Source', 'Camille', 'DURAND', 'XXXX-XXXX-XXXX',
  'o', 'Ko', 'Mo', 'Go', 'To', 'B', 'KB', 'MB', 'GB', 'TB',
]);

// Reproduit PATTERN_ROOTS (i18n.js) ; la synchronisation est vérifiée au démarrage.
const ZONE_SEL = '.share-meta span, .drop-subtitle span, #drop-quota-text, .share-card h1, .batch-size, .share-muted';

const errors = [];
const warnings = [];
const stats = [];

function lineOf(src, idx) { return src.slice(0, idx).split('\n').length; }
function norm(s) { return s.replace(/\u00a0/g, ' ').replace(/\s+/g, ' ').trim(); }
function short(s) { const n = norm(s); return n.length > 90 ? `${n.slice(0, 90)}…` : n; }
function decodeEntities(s) {
  return s
    .replace(/&#x([0-9a-fA-F]+);/g, (_, h) => String.fromCodePoint(parseInt(h, 16)))
    .replace(/&#(\d+);/g, (_, d) => String.fromCodePoint(+d))
    .replace(/&(nbsp|amp|lt|gt|quot|apos);/g, (m, n) => ({ nbsp: '\u00a0', amp: '&', lt: '<', gt: '>', quot: '"', apos: "'" }[n]));
}
function unescapeJs(s) {
  return s.replace(/\\(u[0-9a-fA-F]{4}|.)/g, (m, c) => {
    if (c[0] === 'u') return String.fromCodePoint(parseInt(c.slice(1), 16));
    return { n: '\n', t: '\t', r: '\r', '\\': '\\', "'": "'", '"': '"', '`': '`' }[c] ?? c;
  });
}
function isSkippable(key) {
  if (!key) return true;
  if (!/\p{L}/u.test(key)) return true;           // ponctuation, chiffres, symboles
  if (SKIP.has(key)) return true;
  if (key.includes('@')) return true;              // e-mails d'exemple
  if (/^https?:\/\//i.test(key)) return true;      // URL
  return false;
}

/* ---------- A. HTML ---------- */

function hasCls(e, c) { return !!e && e.cls.split(/\s+/).includes(c); }
function inPatternZone(stack) {
  for (let i = 0; i < stack.length; i++) {
    const e = stack[i], parent = stack[i - 1];
    if (e.id === 'drop-quota-text') return true;
    if (hasCls(e, 'batch-size') || hasCls(e, 'share-muted')) return true;
    if (e.tag === 'span' && (hasCls(parent, 'share-meta') || hasCls(parent, 'drop-subtitle'))) return true;
    if (e.tag === 'h1' && hasCls(parent, 'share-card')) return true;
  }
  return false;
}

// Découpe un nœud texte (ou une valeur d'attribut) en « chaînes logiques » : les actions
// de contrôle Go ({{if}}/{{else}}/{{end}}…) séparent des chaînes indépendantes (chaque
// branche est rendue seule par le serveur) ; les actions de valeur ({{.Champ}}) restent
// dans la chaîne et sont remplacées par un espace (forme dictionnaire) ou « X » (forme
// motifs), comme le ferait le rendu serveur suivi de applyI18n().
const CONTROL_RE = /^\s*(if|else|end|range|define|template|block|with)\b/;
function splitLogical(raw) {
  const out = [];
  let curSpace = '', curX = '', dynamic = false;
  const flush = () => {
    if (curSpace.trim() || dynamic) out.push({ space: curSpace, x: curX, dynamic });
    curSpace = ''; curX = ''; dynamic = false;
  };
  let last = 0, m;
  TEMPLATE_RE.lastIndex = 0;
  while ((m = TEMPLATE_RE.exec(raw))) {
    const lit = raw.slice(last, m.index);
    curSpace += lit; curX += lit;
    if (CONTROL_RE.test(m[0].slice(2, -2))) flush();
    else { curSpace += ' '; curX += 'X'; dynamic = true; }
    last = m.index + m[0].length;
  }
  const tail = raw.slice(last);
  curSpace += tail; curX += tail;
  flush();
  return out;
}

// 'ok' | 'skip' | 'missing' | 'warning' (+ détail)
function classifyLogical(log, inZone) {
  const spaceForm = decodeEntities(log.space);
  const key = norm(spaceForm);
  if (isSkippable(key)) return { status: 'skip' };
  if (lookupEn(spaceForm) !== null) return { status: 'ok', via: 'dictionnaire' };
  const xKey = norm(decodeEntities(log.x));
  const patMatch = patterns.some(([re]) => re.test(xKey) || re.test(key));
  if (inZone && patMatch) return { status: 'ok', via: 'motif' };
  if (log.dynamic) return { status: 'warning', why: 'chaîne dynamique (template Go) non couverte — revue manuelle (zone PATTERN_ROOTS, motif ou clé ?)' };
  if (patMatch) return { status: 'missing', why: 'correspond à un motif mais hors zone PATTERN_ROOTS (non traduit au runtime)' };
  return { status: 'missing', why: 'absent du dictionnaire et des motifs' };
}

function scanHtmlFile(name) {
  const path = join(webDir, name);
  let src = readFileSync(path, 'utf8');
  src = src.replace(/<!--[\s\S]*?-->/g, (m) => m.replace(/[^\n]/g, ' ')); // commentaires, lignes préservées
  const findings = [];
  const stack = []; // {tag, cls, id}
  const tokenRe = /<(?:[^>"']|"[^"]*"|'[^']*')*>|[^<]+/g;
  let m;
  while ((m = tokenRe.exec(src))) {
    const tok = m[0];
    const line = lineOf(src, m.index);
    if (tok.startsWith('<')) {
      const tm = /^<\s*(\/?)\s*([a-zA-Z][\w-]*)([\s\S]*?)\/?>\s*$/.exec(tok);
      if (!tm) continue; // doctype, etc.
      const [, closing, tagRaw, attrs] = tm;
      const tag = tagRaw.toLowerCase();
      if (closing) {
        for (let k = stack.length - 1; k >= 0; k--) {
          if (stack[k].tag === tag) { stack.length = k; break; }
        }
        continue;
      }
      const attrVal = (a) => {
        const r = new RegExp(`(?:^|\\s)${a}\\s*=\\s*"([^"]*)"`).exec(attrs) || new RegExp(`(?:^|\\s)${a}\\s*=\\s*'([^']*)'`).exec(attrs);
        return r ? r[1] : '';
      };
      const entry = { tag, cls: attrVal('class'), id: attrVal('id') };
      if (!stack.some((e) => SKIP_TAGS.has(e.tag))) {
        for (const a of ATTRS) {
          const val = attrVal(a);
          if (!val || !val.trim()) continue;
          for (const log of splitLogical(val)) {
            findings.push({ line, kind: a, log, zone: inPatternZone([...stack, entry]) });
          }
        }
      }
      if (!/\/\s*>$/.test(tok) && !VOID_TAGS.has(tag)) stack.push(entry);
    } else {
      if (stack.some((e) => SKIP_TAGS.has(e.tag))) continue;
      if (!tok.trim()) continue;
      const parent = stack[stack.length - 1];
      const zone = inPatternZone(stack);
      const pushText = (raw, kind) => {
        for (const log of splitLogical(raw)) findings.push({ line, kind, log, zone });
      };
      if (parent && parent.tag === 'title') {
        // applyI18n traduit document.title segment par segment (« · »).
        for (const seg of tok.split(' · ')) if (seg.trim()) pushText(seg, 'title');
      } else {
        pushText(tok, 'texte');
      }
    }
  }
  let ok = 0, skip = 0;
  for (const f of findings) {
    const r = classifyLogical(f.log, f.zone);
    if (r.status === 'ok') { ok++; continue; }
    if (r.status === 'skip') { skip++; continue; }
    const msg = `${name}:${f.line} [${f.kind}] « ${short(f.log.space)} » — ${r.why}`;
    if (r.status === 'missing') errors.push(msg); else warnings.push(msg);
  }
  stats.push(`  ${name} : ${findings.length} chaînes (${ok} traduites, ${skip} ignorées)`);
}

/* ---------- Tokenizer JS (chaînes, commentaires, template literals) ---------- */

function tokenize(src) {
  const chars = src.split('');
  const strings = [];   // {start, end, raw} — chaînes '…' et "…"
  const tplChunks = []; // {start, end, raw} — morceaux littéraux des template literals
  const blankRange = (a, b) => { for (let k = a; k < b && k < chars.length; k++) if (chars[k] !== '\n') chars[k] = ' '; };

  function scanString(i, quote) {
    let j = i + 1, raw = '';
    while (j < src.length) {
      const d = src[j];
      if (d === '\\') { raw += src.slice(j, j + 2); j += 2; continue; }
      if (d === quote) { j++; break; }
      raw += d; j++;
    }
    return [j, raw];
  }

  function scanTpl(i) {
    let j = i + 1;
    blankRange(i, i + 1);
    let chunkStart = j;
    while (j < src.length) {
      const d = src[j];
      if (d === '\\') { j += 2; continue; }
      if (d === '`') {
        tplChunks.push({ start: chunkStart, end: j, raw: src.slice(chunkStart, j) });
        blankRange(chunkStart, j + 1);
        return j + 1;
      }
      if (d === '$' && src[j + 1] === '{') {
        tplChunks.push({ start: chunkStart, end: j, raw: src.slice(chunkStart, j) });
        blankRange(chunkStart, j + 2);
        let depth = 1, k = j + 2;
        while (k < src.length && depth > 0) {
          const e = src[k];
          if (e === '{') { depth++; k++; continue; }
          if (e === '}') { depth--; k++; if (depth === 0) break; continue; }
          if (e === '"' || e === "'") {
            const [rj, raw] = scanString(k, e);
            strings.push({ start: k, end: rj, raw });
            blankRange(k, rj); k = rj; continue;
          }
          if (e === '`') { k = scanTpl(k); continue; }
          if (e === '/' && src[k + 1] === '/') { let z = k; while (z < src.length && src[z] !== '\n') z++; blankRange(k, z); k = z; continue; }
          if (e === '/' && src[k + 1] === '*') { let z = k + 2; while (z < src.length && !(src[z] === '*' && src[z + 1] === '/')) z++; z = Math.min(z + 2, src.length); blankRange(k, z); k = z; continue; }
          k++;
        }
        j = k; chunkStart = j;
        continue;
      }
      j++;
    }
    tplChunks.push({ start: chunkStart, end: j, raw: src.slice(chunkStart, j) });
    blankRange(chunkStart, j);
    return j;
  }

  let i = 0;
  while (i < src.length) {
    const c = src[i], n2 = src[i + 1];
    if (c === '/' && n2 === '/') { let j = i; while (j < src.length && src[j] !== '\n') j++; blankRange(i, j); i = j; continue; }
    if (c === '/' && n2 === '*') { let j = i + 2; while (j < src.length && !(src[j] === '*' && src[j + 1] === '/')) j++; j = Math.min(j + 2, src.length); blankRange(i, j); i = j; continue; }
    if (c === '"' || c === "'") {
      const [j, raw] = scanString(i, c);
      strings.push({ start: i, end: j, raw });
      blankRange(i, j); i = j; continue;
    }
    if (c === '`') { i = scanTpl(i); continue; }
    i++;
  }
  return { masked: chars.join(''), strings, tplChunks };
}

// Appels name(…), parenthèsage calculé sur la source masquée (chaînes déjà blanchies).
function findCalls(masked, names) {
  const calls = [];
  for (const name of names) {
    const re = new RegExp(`(?<![\\w$.])${name}\\s*\\(`, 'g');
    let m;
    while ((m = re.exec(masked))) {
      const openIdx = m.index + m[0].length - 1;
      let depth = 1, j = openIdx + 1;
      while (j < masked.length && depth > 0) {
        if (masked[j] === '(') depth++;
        else if (masked[j] === ')') depth--;
        j++;
      }
      calls.push({ name, start: m.index, argStart: openIdx + 1, end: j });
    }
  }
  return calls.sort((a, b) => a.start - b.start);
}

function stringsIn(call, strings, excludeSpans = []) {
  return strings.filter((s) => s.start >= call.argStart && s.end <= call.end
    && !excludeSpans.some((sp) => s.start >= sp.argStart && s.end <= sp.end));
}

/* ---------- B–F. JS ---------- */

const KEY_CALLS = ['t', 'armed'];       // chaînes clés du dictionnaire
const NESTED = ['t', 'armed', 'tError', 'plural']; // spans à exclure pour le contrôle E
const SINKS = ['toast', 'announce', 'formError', 'flash', 'iconButton', 'actButton', 'copyText', 'el', 'setAttribute'];

function scanJsFile(name) {
  const src = readFileSync(join(assetsDir, name), 'utf8');
  const { masked, strings, tplChunks } = tokenize(src);
  const calls = findCalls(masked, [...KEY_CALLS, 'tError', 'plural', ...SINKS]);
  const byName = (n) => calls.filter((c) => c.name === n);
  const nestedSpans = calls.filter((c) => NESTED.includes(c.name));
  let keys = 0, keysOk = 0, plurals = 0;

  // B. clés t() / armed() — correspondance EXACTE (le runtime fait EN[fr]).
  for (const c of calls.filter((x) => KEY_CALLS.includes(x.name))) {
    for (const s of stringsIn(c, strings)) {
      const key = unescapeJs(s.raw);
      if (isSkippable(norm(key))) continue;
      keys++;
      if (dictionary[key] !== undefined) { keysOk++; continue; }
      const hint = dictionary[key.trim()] !== undefined ? ' (la version sans espaces est une clé : espaces de bord intentionnels ?)' : '';
      errors.push(`${name}:${lineOf(src, s.start)} [${c.name}()] « ${short(key)} » — clé absente du dictionnaire${hint}`);
    }
  }

  // C. mots de plural().
  for (const c of byName('plural')) {
    for (const s of stringsIn(c, strings)) {
      const word = unescapeJs(s.raw);
      if (isSkippable(norm(word))) continue;
      plurals++;
      if (PLURAL_EN[word] || dictionary[word] !== undefined) continue;
      errors.push(`${name}:${lineOf(src, s.start)} [plural()] « ${short(word)} » — mot absent de PLURAL_EN et du dictionnaire`);
    }
  }

  // D. codes tError().
  for (const c of byName('tError')) {
    for (const s of stringsIn(c, strings)) {
      const code = unescapeJs(s.raw);
      if (!/^[a-z_]+$/.test(code)) continue;
      if (dictionary[`error.${code}`] === undefined) {
        warnings.push(`${name}:${lineOf(src, s.start)} [tError()] code « ${code} » — pas d'entrée error.${code} (repli sur le message serveur)`);
      }
    }
  }

  // E. français passé sans t() aux fonctions UI (fmt.js exclu : lang() inline volontaire).
  if (name !== 'fmt.js') {
    for (const c of calls.filter((x) => SINKS.includes(x.name))) {
      for (const s of stringsIn(c, strings, nestedSpans)) {
        const lit = unescapeJs(s.raw);
        const key = norm(lit);
        if (isSkippable(key)) continue;
        if (lookupEn(lit) !== null || FR_CHARS.test(lit)) {
          errors.push(`${name}:${lineOf(src, s.start)} [${c.name}()] « ${short(lit)} » — chaîne française sans t()`);
        }
      }
    }
    // .title = '…' / .placeholder = '…'
    const assignRe = /\.(title|placeholder)\s*=\s*('([^'\\]|\\.)*'|"([^"\\]|\\.)*")/g;
    let am;
    while ((am = assignRe.exec(masked))) {
      const lit = unescapeJs(am[2].slice(1, -1));
      const key = norm(lit);
      if (isSkippable(key)) continue;
      if (lookupEn(lit) !== null || FR_CHARS.test(lit)) {
        errors.push(`${name}:${lineOf(src, am.index)} [.${am[1]}] « ${short(lit)} » — chaîne française sans t()`);
      }
    }
  }

  // F. chunks de template literals avec français apparent hors t().
  const keySpans = calls.filter((c) => KEY_CALLS.includes(c.name));
  for (const ch of tplChunks) {
    if (keySpans.some((c) => ch.start >= c.argStart && ch.end <= c.end)) continue;
    const lit = ch.raw;
    const key = norm(lit);
    if (isSkippable(key)) continue;
    if (lookupEn(lit) !== null || FR_CHARS.test(lit)) {
      warnings.push(`${name}:${lineOf(src, ch.start)} [template] « ${short(lit)} » — français dans un template literal hors t() (revue manuelle)`);
    }
  }

  stats.push(`  ${name} : ${keys} clés t()/armed() (${keysOk} ok), ${plurals} plural()`);
}

/* ---------- Exécution ---------- */

console.log('Vérification des traductions FR/EN — hop v2');
console.log(`Dictionnaire : ${Object.keys(dictionary).length} clés · ${patterns.length} motifs · ${Object.keys(PLURAL_EN).length} pluriels`);
if (PATTERN_ROOTS.replace(/\s+/g, ' ').trim() !== ZONE_SEL) {
  warnings.push(`PATTERN_ROOTS (i18n.js) = « ${PATTERN_ROOTS} » ≠ liste de l'outil « ${ZONE_SEL} » — synchroniser inPatternZone()`);
}

console.log('\nHTML :');
for (const f of HTML_FILES) scanHtmlFile(f);
console.log(stats.splice(0).join('\n'));

console.log('\nJS :');
const jsFiles = readdirSync(assetsDir).filter((f) => f.endsWith('.js') && f !== 'i18n.js').sort();
for (const f of jsFiles) scanJsFile(f);
console.log(stats.join('\n'));

if (warnings.length) {
  console.log(`\nAVERTISSEMENTS (${warnings.length}) :`);
  for (const w of warnings) console.log(`  ${w}`);
}
if (errors.length) {
  console.log(`\nERREURS (${errors.length}) :`);
  for (const e of errors) console.log(`  ${e}`);
  console.log(`\nRésultat : ÉCHEC — ${errors.length} erreur(s), ${warnings.length} avertissement(s)`);
  process.exit(1);
}
console.log(`\nRésultat : OK — 0 erreur, ${warnings.length} avertissement(s)`);
