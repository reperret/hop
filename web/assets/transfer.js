// Envois par morceaux (reprise, 3 en parallèle), téléchargements, copie presse-papier et ZIP de dossiers.
import { $, store, el, fmtSize, fmtEta, sleep } from './fmt.js';
import { t } from './i18n.js';
import { state, api, toast, armed, flash, iconButton, actButton, saveBlob } from './ui.js';

export const DL_MEMORY = 200 * 1024 * 1024;
const PARALLEL = 3;
const queue = [];
let pumping = false;
export const hasActiveUploads = () => pumping || queue.length > 0;

let hooks = {
  onRefresh: () => {},
  onLoggedOut: () => {},
  getOptions: () => ({ ttl: '7d', maxReads: 0 }),
  resetReads: () => {},
};

export function initTransfer(h) { hooks = { ...hooks, ...h }; }

const limitLabel = (n) => (n === 1 ? t('en usage unique') : t('limité à {n} téléchargements', { n }));
const fingerprint = (f) => `${f.name}|${f.size}|${f.lastModified}`;

export function uploadFiles(files) {
  if (!state.me) return;
  const opts = hooks.getOptions();
  let n = 0;
  for (const f of files) {
    if (!f.size) { toast(t('{name} est vide.', { name: f.name })); continue; }
    if (f.size > state.me.maxFile) { toast(t('{name} dépasse {size}.', { name: f.name, size: fmtSize(state.me.maxFile) })); continue; }
    queue.push(uploadJob(f, opts));
    n++;
  }
  if (n && opts.maxReads) {
    hooks.resetReads();
    toast(`${n > 1 ? t('{n} fichiers envoyés', { n }) : t('Fichier envoyé')} ${limitLabel(opts.maxReads)}`);
  }
  pump();
}

async function pump() {
  if (pumping) return;
  pumping = true;
  while (queue.length) {
    const job = queue.shift();
    if (!job.cancelled) await runUpload(job);
  }
  pumping = false;
}

function uploadJob(file, opts) {
  const row = el('div', 'up');
  const head = el('div', 'up-head');
  const loader = el('span', 'hop-loader', '<img src="assets/icons/logo.svg" alt="" aria-hidden="true">');
  const name = el('span', 'up-name');
  name.textContent = file.name;
  const stat = el('span', 'up-stat');
  stat.textContent = t('En attente');
  const job = { file, opts, row, stat, loader, xhrs: new Set(), cancelled: false, failed: false, id: null, pct: 0 };
  const retry = iconButton('retry', t('Réessayer'), () => {
    row.classList.remove('err');
    loader.hidden = false;
    retry.hidden = true;
    stat.textContent = t('En attente');
    job.failed = false;
    queue.push(job);
    pump();
  });
  retry.hidden = true;
  job.retry = retry;
  const cancel = iconButton('close', t("Annuler l'envoi de {name}", { name: file.name }), (e) => {
    if (job.pct > 10 && !armed(e.currentTarget, t('Annuler ?'))) return;
    cancelUpload(job);
  });
  head.append(loader, name, stat, retry, cancel);
  row.append(head, el('div', 'up-bar', '<i></i>'));
  $('#uploads').append(row);
  return job;
}

async function cancelUpload(job) {
  job.cancelled = true;
  for (const x of job.xhrs) x.abort();
  job.row.remove();
  const resumes = store.json('fc.uploads');
  delete resumes[fingerprint(job.file)];
  store.setJSON('fc.uploads', resumes);
  if (job.id) api('DELETE', `api/items/${job.id}`).catch(() => {});
}

function putChunk(job, i, blob, onProgress) {
  return new Promise((resolve, reject) => {
    const x = new XMLHttpRequest();
    job.xhrs.add(x);
    x.open('PUT', `api/uploads/${job.id}/${i}`);
    x.setRequestHeader('X-FC', '1');
    x.setRequestHeader('Content-Type', 'application/octet-stream');
    x.upload.onprogress = (e) => onProgress(e.loaded);
    x.onload = () => {
      job.xhrs.delete(x);
      if (x.status >= 200 && x.status < 300) return resolve();
      let msg;
      try { msg = JSON.parse(x.responseText).message; } catch { /* corps non JSON */ }
      reject(Object.assign(new Error(msg || t('Erreur {status}', { status: x.status })), { status: x.status }));
    };
    x.onerror = () => { job.xhrs.delete(x); reject(new Error(t('Réseau indisponible'))); };
    x.onabort = () => { job.xhrs.delete(x); reject(Object.assign(new Error(t('Annulé')), { aborted: true })); };
    x.send(blob);
  });
}

async function runUpload(job) {
  const f = job.file;
  const fp = fingerprint(f);
  const resumes = store.json('fc.uploads');
  let up = null;
  let received = [];
  job.stat.textContent = t('Préparation…');
  try {
    if (resumes[fp]) {
      try {
        up = await api('GET', `api/uploads/${resumes[fp]}`);
        received = up.received;
      } catch { delete resumes[fp]; }
    }
    if (!up) {
      up = await api('POST', 'api/uploads', { name: f.name, size: f.size, mime: f.type, ...job.opts });
      resumes[fp] = up.id;
      store.setJSON('fc.uploads', resumes);
    }
  } catch (err) {
    return failUpload(job, err);
  }
  if (job.cancelled) return;
  job.id = up.id;

  const cs = up.chunkSize;
  const len = (i) => Math.min(cs, f.size - i * cs);
  const have = new Set(received);
  const todo = [];
  for (let i = 0; i < up.chunks; i++) if (!have.has(i)) todo.push(i);
  let done = received.reduce((s, i) => s + len(i), 0);
  const inflight = new Map();
  const t0 = performance.now();
  const start = done;
  const bar = job.row.querySelector('.up-bar');

  const tick = () => {
    let loaded = done;
    for (const v of inflight.values()) loaded += v;
    const secs = (performance.now() - t0) / 1000;
    const speed = secs > 0.5 ? (loaded - start) / secs : 0;
    job.pct = (loaded / f.size) * 100;
    bar.style.setProperty('--p', `${job.pct}%`);
    const eta = speed ? (f.size - loaded) / speed : 0;
    job.stat.textContent = t('{pct} % de {size}', { pct: Math.floor(job.pct), size: fmtSize(f.size) })
      + (speed ? ` · ${fmtSize(Math.round(speed))}/s` : '')
      + (eta > 3 ? ` · ${fmtEta(eta)}` : '');
  };
  const timer = setInterval(tick, 250);

  const sendOne = async (i) => {
    const blob = f.slice(i * cs, i * cs + len(i));
    for (let attempt = 0; ; attempt++) {
      try {
        await putChunk(job, i, blob, (n) => inflight.set(i, n));
        inflight.delete(i);
        done += len(i);
        return;
      } catch (err) {
        inflight.delete(i);
        if (job.cancelled || job.failed || err.aborted) throw err;
        const fatal = err.status && err.status < 500 && err.status !== 408 && err.status !== 429 && err.status !== 400;
        if (fatal || attempt >= 6) throw err;
        job.stat.textContent = t('Connexion perdue, nouvel essai…');
        await sleep(Math.min(30000, 1000 * 2 ** attempt));
      }
    }
  };
  const worker = async () => {
    while (todo.length && !job.cancelled && !job.failed) await sendOne(todo.shift());
  };

  try {
    await Promise.all(Array.from({ length: Math.min(PARALLEL, todo.length) }, worker));
    if (job.cancelled) return;
    await api('POST', `api/uploads/${up.id}/complete`);
    const r = store.json('fc.uploads');
    delete r[fp];
    store.setJSON('fc.uploads', r);
    job.row.remove();
    hooks.onRefresh();
  } catch (err) {
    if (!job.cancelled) failUpload(job, err);
  } finally {
    clearInterval(timer);
  }
}

function failUpload(job, err) {
  job.failed = true;
  for (const x of job.xhrs) x.abort();
  job.row.classList.add('err');
  if (job.loader) job.loader.hidden = true;
  job.stat.textContent = err.message || t("Échec de l'envoi");
  job.retry.hidden = false;
}

/* ---------- Téléchargements ---------- */
const ua = navigator.userAgent;
const ios = /iPhone|iPad|iPod/.test(ua) || (/Macintosh/.test(ua) && navigator.maxTouchPoints > 1);
export const whereSaved = ios || /Android/.test(ua) ? t('App Fichiers › Téléchargements.')
  : /Macintosh/.test(ua) ? t('Dossier Téléchargements (⌥⌘L dans le navigateur).')
  : t('Dossier Téléchargements (Ctrl+J dans le navigateur).');

export function dlRow(name, size) {
  const panel = $('#downloads');
  const row = el('div', 'up');
  const head = el('div', 'up-head');
  const loader = el('span', 'hop-loader', '<img src="assets/icons/logo.svg" alt="" aria-hidden="true">');
  const label = el('span', 'up-name');
  label.textContent = name;
  const stat = el('span', 'up-stat');
  stat.textContent = t('Téléchargement…');
  const bar = el('div', 'up-bar', '<i></i>');
  const note = el('p', 'dl-note');
  const ctl = new AbortController();
  const close = iconButton('close', t('Fermer {name}', { name }), () => {
    ctl.abort();
    row.remove();
    if (!panel.children.length && panel.hidePopover && panel.matches(':popover-open')) panel.hidePopover();
  });
  head.append(loader, label, stat, close);
  row.append(head, bar);
  panel.append(row);
  if (panel.showPopover && !panel.matches(':popover-open')) panel.showPopover();
  return {
    signal: ctl.signal,
    progress(got) {
      const p = Math.min(100, (got / size) * 100);
      bar.style.setProperty('--p', `${p}%`);
      stat.textContent = t('{pct} % de {size}', { pct: Math.floor(p), size: fmtSize(size) });
    },
    done(msg, where, action) {
      loader.remove();
      bar.remove();
      stat.textContent = msg;
      note.textContent = where;
      note.hidden = !where;
      row.append(note);
      head.querySelector('.act')?.remove();
      if (action) close.before(action);
    },
    fail(msg) {
      loader.remove();
      bar.remove();
      row.classList.add('err');
      stat.textContent = msg;
    },
  };
}

export async function downloadFile(it, raw) {
  const r = dlRow(it.name, it.size);
  try {
    const res = await fetch(raw, { credentials: 'same-origin', signal: r.signal });
    if (!res.ok) {
      let msg;
      try { msg = (await res.json()).message; } catch { /* corps non JSON */ }
      if (res.status === 401 && state.me) hooks.onLoggedOut(t('Session expirée, reconnectez-vous.'));
      throw new Error(msg || t('Erreur {status}', { status: res.status }));
    }
    const parts = [];
    let got = 0;
    const reader = res.body.getReader();
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      parts.push(value);
      got += value.length;
      r.progress(got);
    }
    const file = new File(parts, it.name, { type: res.headers.get('Content-Type') || 'application/octet-stream' });
    if (ios && navigator.canShare?.({ files: [file] })) {
      const save = actButton('download', t('Enregistrer…'), () => navigator.share({ files: [file] }).catch(() => {}));
      r.done(t('Prêt'), t('« Enregistrer… » puis « Enregistrer dans Fichiers ».'), save);
    } else {
      const save = () => {
        saveBlob(file, it.name, 60000);
        r.done(t('Téléchargé'), whereSaved);
      };
      if (navigator.userActivation?.isActive === false) {
        r.done(t('Prêt'), '', actButton('download', t('Enregistrer'), save));
      } else {
        save();
      }
    }
  } catch (err) {
    if (err.name === 'AbortError') return;
    r.fail(err instanceof TypeError ? t('Connexion perdue.') : err.message);
  } finally {
    if (it.maxReads) hooks.onRefresh();
  }
}

export function downloadAll() {
  const d = new Date();
  const p = (n) => String(n).padStart(2, '0');
  const name = `hop-${state.me.space}-${d.getFullYear()}${p(d.getMonth() + 1)}${p(d.getDate())}.zip`;
  const { size, left } = state.zip;
  if (left) toast(t(left > 1 ? '{n} fichiers à téléchargement limité non inclus.' : '{n} fichier à téléchargement limité non inclus.', { n: left }));
  if (size > DL_MEMORY) {
    const a = el('a');
    a.href = 'api/zip';
    a.download = name;
    a.click();
    dlRow(name, size).done(t('Confié au navigateur'), whereSaved);
    return;
  }
  downloadFile({ name, size }, 'api/zip');
}

export async function copyFile(raw, image, btn) {
  const type = image ? 'image/png' : 'text/plain';
  const blob = (async () => {
    const res = await fetch(image ? `${raw}?inline=1` : raw, { credentials: 'same-origin' });
    if (!res.ok) throw new Error();
    if (!image) return new Blob([await res.text()], { type });
    const b = await res.blob();
    return b.type === type ? b : toPng(b);
  })();
  blob.catch(() => {});
  try {
    await navigator.clipboard.write([new ClipboardItem({ [type]: blob })]);
    flash(btn);
  } catch {
    toast(t('Copie impossible : téléchargez le fichier.'));
  }
}

async function toPng(blob) {
  const bmp = await createImageBitmap(blob);
  const c = el('canvas');
  c.width = bmp.width;
  c.height = bmp.height;
  c.getContext('2d').drawImage(bmp, 0, 0);
  bmp.close();
  return new Promise((ok, ko) => c.toBlob((b) => (b ? ok(b) : ko(new Error())), 'image/png'));
}

/* ---------- Glisser-déposer de dossiers (ZIP stocké sans compression) ---------- */
export async function collectDroppedFiles(dt) {
  const items = [...(dt.items || [])];
  const entries = items.map((i) => i.webkitGetAsEntry?.()).filter(Boolean);
  if (!entries.some((e) => e.isDirectory)) return [...dt.files];
  const out = [];
  for (const entry of entries) {
    if (entry.isFile) {
      out.push(await new Promise((ok, ko) => entry.file(ok, ko)));
    } else if (entry.isDirectory) {
      toast(t('Compression de « {name} »…', { name: entry.name }));
      const list = [];
      const walk = async (dir, prefix) => {
        const reader = dir.createReader();
        const batch = () => new Promise((ok, ko) => reader.readEntries(ok, ko));
        for (let chunk = await batch(); chunk.length; chunk = await batch()) {
          for (const c of chunk) {
            if (c.isFile) {
              const f = await new Promise((ok, ko) => c.file(ok, ko));
              list.push({ path: `${prefix}${f.name}`, file: f });
            } else if (c.isDirectory) {
              await walk(c, `${prefix}${c.name}/`);
            }
          }
        }
      };
      await walk(entry, `${entry.name}/`);
      if (list.length) out.push(await buildStoreZip(`${entry.name}.zip`, list));
    }
  }
  return out;
}

const crcTable = (() => {
  const t = new Uint32Array(256);
  for (let i = 0; i < 256; i++) {
    let c = i;
    for (let k = 0; k < 8; k++) c = (c & 1) ? (0xEDB88320 ^ (c >>> 1)) : (c >>> 1);
    t[i] = c >>> 0;
  }
  return t;
})();

// CRC32 incrémental : l'état (non finalisé) se transmet d'un morceau à l'autre.
function crc32(buf, c = 0xFFFFFFFF) {
  for (let i = 0; i < buf.length; i++) c = crcTable[(c ^ buf[i]) & 0xFF] ^ (c >>> 8);
  return c;
}

const ZIP_CHUNK = 4 << 20; // 4 Mio lus à la fois pour le CRC, quel que soit le fichier

async function buildStoreZip(zipName, entries) {
  const enc = new TextEncoder();
  const parts = [];
  const central = [];
  let offset = 0;
  for (const { path, file } of entries) {
    const nameBytes = enc.encode(path);
    // Le CRC se calcule morceau par morceau, et le contenu n'est jamais copié : le Blob
    // fichier est référencé tel quel dans l'assemblage final. Un dossier de plusieurs Go
    // ne fait plus tenir tout le ZIP en mémoire JS (bug de bufferisation totale corrigé).
    let crc = 0xFFFFFFFF;
    for (let off = 0; off < file.size; off += ZIP_CHUNK) {
      crc = crc32(new Uint8Array(await file.slice(off, off + ZIP_CHUNK).arrayBuffer()), crc);
    }
    crc = (crc ^ 0xFFFFFFFF) >>> 0;
    const lh = new ArrayBuffer(30);
    const lv = new DataView(lh);
    lv.setUint32(0, 0x04034b50, true);
    lv.setUint16(4, 20, true);
    lv.setUint16(6, 0x0800, true);
    lv.setUint32(14, crc, true);
    lv.setUint32(18, file.size, true);
    lv.setUint32(22, file.size, true);
    lv.setUint16(26, nameBytes.length, true);
    parts.push(new Uint8Array(lh), nameBytes, file);

    const ch = new ArrayBuffer(46);
    const cv = new DataView(ch);
    cv.setUint32(0, 0x02014b50, true);
    cv.setUint16(4, 20, true);
    cv.setUint16(6, 20, true);
    cv.setUint16(8, 0x0800, true);
    cv.setUint32(16, crc, true);
    cv.setUint32(20, file.size, true);
    cv.setUint32(24, file.size, true);
    cv.setUint16(28, nameBytes.length, true);
    cv.setUint32(42, offset, true);
    central.push(new Uint8Array(ch), nameBytes);
    offset += 30 + nameBytes.length + file.size;
  }
  const cdSize = central.reduce((s, a) => s + a.length, 0);
  const eocd = new ArrayBuffer(22);
  const ev = new DataView(eocd);
  ev.setUint32(0, 0x06054b50, true);
  ev.setUint16(8, entries.length, true);
  ev.setUint16(10, entries.length, true);
  ev.setUint32(12, cdSize, true);
  ev.setUint32(16, offset, true);
  return new File([...parts, ...central, new Uint8Array(eocd)], zipName, { type: 'application/zip' });
}

export async function zipFolderFiles(fileList) {
  const files = [...fileList];
  if (!files.length) return null;
  const firstPath = files[0].webkitRelativePath || files[0].name;
  const rootName = firstPath.includes('/') ? firstPath.split('/')[0] : 'dossier';
  toast(t('Compression de « {name} »…', { name: rootName }));
  const entries = files.map((file) => ({
    path: file.webkitRelativePath || `${rootName}/${file.name}`,
    file,
  }));
  return buildStoreZip(`${rootName}.zip`, entries);
}
