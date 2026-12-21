// Utilitaires de formatage, stockage local et création DOM.
import { lang, t } from './i18n.js';

export const $ = (sel, root = document) => root.querySelector(sel);

export const store = {
  get(k) { try { return localStorage.getItem(k); } catch { return null; } },
  set(k, v) { try { localStorage.setItem(k, v); } catch { /* navigation privée */ } },
  json(k) { try { return JSON.parse(localStorage.getItem(k)) || {}; } catch { return {}; } },
  setJSON(k, v) { try { localStorage.setItem(k, JSON.stringify(v)); } catch { /* idem */ } },
};

export const locale = () => (lang() === 'en' ? 'en-US' : 'fr-FR');
export const nf = new Intl.NumberFormat(locale(), { maximumFractionDigits: 1 });

export function fmtSize(n) {
  const en = lang() === 'en';
  if (n < 1024) return `${n} ${en ? 'B' : 'o'}`;
  const units = en ? ['KB', 'MB', 'GB', 'TB'] : ['Ko', 'Mo', 'Go', 'To'];
  let i = -1;
  do { n /= 1024; i++; } while (n >= 1024 && i < units.length - 1);
  return `${nf.format(n)} ${units[i]}`;
}

export const now = () => Date.now() / 1000;

export function fmtAgo(ts) {
  const s = Math.max(0, now() - ts);
  const en = lang() === 'en';
  if (s < 45) return en ? 'just now' : "à l'instant";
  if (s < 3600) { const m = Math.max(1, Math.round(s / 60)); return en ? `${m}m ago` : `il y a ${m} min`; }
  if (s < 86400) { const h = Math.floor(s / 3600); return en ? `${h}h ago` : `il y a ${h} h`; }
  const d = Math.floor(s / 86400);
  return en ? `${d}d ago` : `il y a ${d} j`;
}

export function fmtLeft(ts) {
  const s = ts - now();
  const en = lang() === 'en';
  if (s <= 60) return en ? 'expires soon' : 'expire bientôt';
  if (s < 3600) { const m = Math.ceil(s / 60); return en ? `expires in ${m}m` : `expire dans ${m} min`; }
  if (s < 86400) { const h = Math.round(s / 3600); return en ? `expires in ${h}h` : `expire dans ${h} h`; }
  const d = Math.round(s / 86400);
  return en ? `expires in ${d}d` : `expire dans ${d} j`;
}

export function fmtShortLeft(ts) {
  const s = ts - now();
  const en = lang() === 'en';
  if (s <= 60) return '<1m';
  if (s < 3600) return `${Math.ceil(s / 60)}m`;
  if (s < 86400) return `${Math.round(s / 3600)}h`;
  const d = Math.round(s / 86400);
  if (d >= 30) return `${Math.round(d / 30)}mo`;
  return `${d}${en ? 'd' : 'j'}`;
}

export function fmtEta(s) {
  const en = lang() === 'en';
  if (s < 60) return `${en ? 'about' : 'environ'} ${Math.max(5, Math.ceil(s / 5) * 5)} s`;
  if (s < 3600) return `${en ? 'about' : 'environ'} ${Math.round(s / 60)} min`;
  return `${en ? 'about' : 'environ'} ${Math.round(s / 3600)} h`;
}

export const fmtDate = (ts) => new Date(ts * 1000).toLocaleDateString(locale(), { day: 'numeric', month: 'short' });
export const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// Pluriel localisé : le mot français est la clé, les formes anglaises sont ci-dessous.
// Exporté pour tools/check-i18n.mjs (vérification des mots passés à plural()).
export const PLURAL_EN = {
  'élément': ['item', 'items'],
  'appareil': ['device', 'devices'],
  'téléchargement': ['download', 'downloads'],
  'fichier': ['file', 'files'],
  'sélectionné': ['selected', 'selected'],
  'lecture': ['read', 'reads'],
};
export const plural = (n, word) => {
  if (lang() === 'en') {
    const w = PLURAL_EN[word] || [t(word), `${t(word)}s`];
    return `${n} ${n > 1 ? w[1] : w[0]}`;
  }
  return `${n} ${word}${n > 1 ? 's' : ''}`;
};

// Empreinte courte (FNV-1a 32 bits) : clé de rendu qui change dès que le contenu change,
// même à longueur identique (bug « même longueur » de la clé basée sur text.length).
export function hashStr(s) {
  let h = 0x811c9dc5;
  for (let i = 0; i < s.length; i++) {
    h ^= s.charCodeAt(i);
    h = Math.imul(h, 0x01000193);
  }
  return (h >>> 0).toString(36);
}

// Extension en majuscules et classe d'avatar colorée, partagés par app.js et drop.js.
export function fileExt(name) {
  const m = /\.([a-z0-9]{1,5})$/i.exec(name || '');
  return m ? m[1].toUpperCase() : 'FILE';
}
export function avatarClass(ext) {
  if (ext === 'PDF') return 'av-pdf';
  if (['XLS', 'XLSX', 'ODS', 'CSV'].includes(ext)) return 'av-xls';
  if (['DOC', 'DOCX', 'ODT', 'RTF'].includes(ext)) return 'av-doc';
  if (['PPT', 'PPTX', 'ODP'].includes(ext)) return 'av-ppt';
  if (['ZIP', 'RAR', '7Z', 'TAR', 'GZ'].includes(ext)) return 'av-zip';
  if (['MP4', 'MOV', 'AVI', 'MKV', 'WEBM'].includes(ext)) return 'av-vid';
  if (['MP3', 'WAV', 'FLAC', 'M4A', 'OGG'].includes(ext)) return 'av-aud';
  if (['TXT', 'MD', 'JSON', 'LOG', 'YAML', 'YML'].includes(ext)) return 'av-txt';
  return 'av-def';
}

export function el(tag, cls, html) {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (html) e.innerHTML = html;
  return e;
}
