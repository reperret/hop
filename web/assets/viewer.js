// Visionneuse modale intégrée (desktop + plein écran mobile/PWA) avec zoom (boutons, pinch, double-tap, Ctrl+molette).
import { icon } from './icons.js';
import { $, el, fmtSize } from './fmt.js';
import { t } from './i18n.js';
import { coarse, openDialog, copyText } from './ui.js';

const mobilePdf = coarse || /Android|iPhone|iPad|iPod/i.test(navigator.userAgent);
const ZOOM_MIN = 1;
const ZOOM_MAX = 4;

let activeBlobUrl = null;
let activeAbort = null;
let activePdfDoc = null;
let pdfjsPromise = null;
let zoomLevel = 1;
let applyZoomFn = null;
let onViewerResize = null;

function setZoom(next) {
  zoomLevel = Math.max(ZOOM_MIN, Math.min(ZOOM_MAX, Math.round(next * 100) / 100));
  const reset = $('#btn-zoom-reset');
  const out = $('#btn-zoom-out');
  const inBtn = $('#btn-zoom-in');
  if (reset) reset.textContent = `${Math.round(zoomLevel * 100)} %`;
  if (out) out.disabled = zoomLevel <= ZOOM_MIN;
  if (inBtn) inBtn.disabled = zoomLevel >= ZOOM_MAX;
  applyZoomFn?.(zoomLevel);
}

function enableZoom(fn) {
  applyZoomFn = fn;
  const zb = $('#viewer-zoom');
  if (zb) zb.hidden = false;
  setZoom(1);
}

function loadPdfJs() {
  if (!pdfjsPromise) {
    pdfjsPromise = import('./vendor/pdf.min.js').then((mod) => {
      mod.GlobalWorkerOptions.workerSrc = new URL('assets/vendor/pdf.worker.min.js', location.href).href;
      return mod;
    });
  }
  return pdfjsPromise;
}

async function renderPdfMobile(body, arrayBuffer, ac) {
  const pdfjs = await loadPdfJs();
  const doc = await pdfjs.getDocument({ data: new Uint8Array(arrayBuffer), isEvalSupported: false, useSystemFonts: true }).promise;
  if (ac.signal.aborted) {
    doc.destroy().catch(() => {});
    return;
  }
  activePdfDoc = doc;
  const pages = el('div', 'viewer-pdf-pages');
  if (doc.numPages > 1) pages.append(el('div', 'viewer-pdf-count', t('{n} pages', { n: doc.numPages })));
  body.replaceChildren(pages);

  enableZoom((z) => {
    for (const c of pages.querySelectorAll('canvas.viewer-pdf-page')) {
      c.style.width = `${Math.round(+c.dataset.bw * z)}px`;
      c.style.height = `${Math.round(+c.dataset.bh * z)}px`;
    }
  });

  const targetW = Math.max(260, Math.min(820, (body.clientWidth || window.innerWidth) - 24));
  const dpr = Math.min((window.devicePixelRatio || 1) * 1.5, 2.5);
  const renderRange = async (from, to) => {
    const end = Math.min(to, doc.numPages);
    for (let p = from; p <= end; p++) {
      if (ac.signal.aborted) return;
      const page = await doc.getPage(p);
      if (ac.signal.aborted) return;
      const vp1 = page.getViewport({ scale: 1 });
      const cssScale = targetW / vp1.width;
      const vp = page.getViewport({ scale: cssScale * dpr });
      const bw = Math.round(vp1.width * cssScale);
      const bh = Math.round(vp1.height * cssScale);
      const canvas = document.createElement('canvas');
      canvas.className = 'viewer-pdf-page';
      canvas.width = Math.round(vp.width);
      canvas.height = Math.round(vp.height);
      canvas.dataset.bw = String(bw);
      canvas.dataset.bh = String(bh);
      canvas.style.width = `${Math.round(bw * zoomLevel)}px`;
      canvas.style.height = `${Math.round(bh * zoomLevel)}px`;
      pages.append(canvas);
      await page.render({ canvasContext: canvas.getContext('2d'), viewport: vp }).promise;
    }
  };
  await renderRange(1, 30);
  let nextPage = 31;
  if (doc.numPages > 30 && !ac.signal.aborted) {
    const more = el('button', 'btn btn-ghost', t('Afficher les pages suivantes'));
    more.type = 'button';
    more.addEventListener('click', async () => {
      more.remove();
      const end = Math.min(doc.numPages, nextPage + 29);
      await renderRange(nextPage, end);
      nextPage = end + 1;
      if (nextPage <= doc.numPages && !ac.signal.aborted) pages.append(more);
    });
    pages.append(more);
  }
}

function cleanup() {
  activeAbort?.abort();
  activeAbort = null;
  applyZoomFn = null;
  onViewerResize = null;
  zoomLevel = 1;
  const zb = $('#viewer-zoom');
  if (zb) zb.hidden = true;
  if (activePdfDoc) {
    activePdfDoc.destroy().catch(() => {});
    activePdfDoc = null;
  }
  if (activeBlobUrl) {
    URL.revokeObjectURL(activeBlobUrl);
    activeBlobUrl = null;
  }
  $('#viewer-body')?.replaceChildren();
}

export function bindViewer() {
  const dlg = $('#dlg-viewer');
  const body = $('#viewer-body');
  if (!dlg || !body) return;
  dlg.addEventListener('close', cleanup);
  dlg.addEventListener('click', (e) => {
    if (e.target === dlg) dlg.close();
  });

  $('#btn-zoom-out')?.addEventListener('click', () => setZoom(zoomLevel - (zoomLevel <= 1.5 ? 0.25 : 0.5)));
  $('#btn-zoom-reset')?.addEventListener('click', () => setZoom(1));
  $('#btn-zoom-in')?.addEventListener('click', () => setZoom(zoomLevel + (zoomLevel < 1.5 ? 0.25 : 0.5)));

  body.addEventListener('dblclick', (e) => {
    if (!applyZoomFn || e.target.closest('button, a, video, audio')) return;
    setZoom(zoomLevel > 1.05 ? 1 : 2);
  });

  let pinchDist = 0;
  let pinchStart = 1;
  let lastTap = 0;
  let hadMulti = false;
  const touchDist = (t) => Math.hypot(t[0].clientX - t[1].clientX, t[0].clientY - t[1].clientY);

  body.addEventListener('touchstart', (e) => {
    if (!applyZoomFn) return;
    if (e.touches.length === 2) {
      hadMulti = true;
      pinchDist = touchDist(e.touches);
      pinchStart = zoomLevel;
    } else if (e.touches.length === 1) {
      hadMulti = false;
    }
  }, { passive: true });

  body.addEventListener('touchmove', (e) => {
    if (!applyZoomFn || e.touches.length !== 2 || pinchDist <= 0) return;
    e.preventDefault();
    setZoom(pinchStart * (touchDist(e.touches) / pinchDist));
  }, { passive: false });

  body.addEventListener('touchend', (e) => {
    if (e.touches.length < 2) pinchDist = 0;
    if (!applyZoomFn || hadMulti || e.touches.length > 0 || e.changedTouches.length !== 1) return;
    if (e.target.closest('button, a, video, audio')) return;
    const tNow = Date.now();
    if (tNow - lastTap < 300) {
      e.preventDefault();
      lastTap = 0;
      setZoom(zoomLevel > 1.05 ? 1 : 2);
    } else {
      lastTap = tNow;
    }
  }, { passive: false });

  body.addEventListener('touchcancel', () => { pinchDist = 0; });

  body.addEventListener('wheel', (e) => {
    if (!e.ctrlKey || !applyZoomFn) return;
    e.preventDefault();
    setZoom(zoomLevel + (e.deltaY < 0 ? 0.25 : -0.25));
  }, { passive: false });

  window.addEventListener('resize', () => onViewerResize?.());
}

function renderFallback(body, it, ext, avatarCls, onDownload, msg = t('Aperçu non disponible pour ce format.')) {
  cleanup();
  const wrap = el('div', 'viewer-fallback');
  const av = el('div', `drop-avatar viewer-av ${avatarCls}`);
  av.textContent = (ext || 'FILE').slice(0, 4);
  const title = el('strong');
  title.textContent = it.name;
  const meta = el('p', 'viewer-meta');
  meta.textContent = `${fmtSize(it.size)} · ${msg}`;
  const btn = el('button', 'btn btn-primary', `${icon('download')}<span>${t('Télécharger')}</span>`);
  btn.type = 'button';
  btn.addEventListener('click', onDownload);
  wrap.append(av, title, meta, btn);
  body.replaceChildren(wrap);
}

export async function openViewer(it, { raw, ext, avatarCls, onShare, onDownload }) {
  cleanup();
  $('#viewer-name').textContent = it.name;
  $('#viewer-size').textContent = fmtSize(it.size);
  $('#btn-viewer-share').onclick = () => onShare(it);
  $('#btn-viewer-dl').onclick = () => onDownload();

  const body = $('#viewer-body');
  const isImg = /^image\/(png|jpeg|gif|webp)$/.test(it.mime) || /\.(png|jpe?g|gif|webp)$/i.test(it.name);
  const isPdf = it.mime === 'application/pdf' || /\.pdf$/i.test(it.name);
  const isVideo = /^video\/(mp4|webm)$/.test(it.mime) || /\.(mp4|webm)$/i.test(it.name);
  const isAudio = /^audio\/(mpeg|ogg|wav|wave)$/.test(it.mime) || /\.(mp3|ogg|wav)$/i.test(it.name);
  const isText = it.size <= (1 << 20) && (/^text\/plain/.test(it.mime) || /\.(txt|md|csv|tsv|json|log|ya?ml)$/i.test(it.name));

  const showLoading = () => {
    body.replaceChildren(el('div', 'viewer-loading', '<span class="hop-loader"><img src="assets/icons/logo.svg" alt="" aria-hidden="true"></span>'));
  };

  openDialog($('#dlg-viewer'));

  if (isImg) {
    let baseW = 0;
    const img = el('img', 'viewer-img');
    const applyImgZoom = (z) => {
      if (z <= 1.001) {
        img.classList.remove('zoomed');
        img.style.width = '';
        img.style.maxWidth = '';
        img.style.maxHeight = '';
        return;
      }
      if (!baseW) {
        baseW = img.getBoundingClientRect().width
          || Math.min(img.naturalWidth || 0, (body.clientWidth || window.innerWidth) - 24)
          || 320;
      }
      img.classList.add('zoomed');
      img.style.width = `${Math.round(baseW * z)}px`;
      img.style.maxWidth = 'none';
      img.style.maxHeight = 'none';
    };
    img.src = `${raw}?inline=1`;
    img.alt = it.name;
    img.addEventListener('load', () => {
      if (zoomLevel <= 1.001) {
        baseW = img.getBoundingClientRect().width || Math.min(img.naturalWidth, (body.clientWidth || window.innerWidth) - 24) || 320;
      } else {
        applyImgZoom(zoomLevel);
      }
    });
    img.addEventListener('error', () => renderFallback(body, it, ext, avatarCls, onDownload, t("Impossible d'afficher l'image.")));
    onViewerResize = () => { if (zoomLevel <= 1.001) baseW = 0; };
    body.replaceChildren(img);
    enableZoom(applyImgZoom);
    return;
  }

  if (isPdf) {
    showLoading();
    const ac = new AbortController();
    activeAbort = ac;
    try {
      const res = await fetch(`${raw}?inline=1`, { credentials: 'same-origin', signal: ac.signal });
      if (!res.ok) throw new Error();
      const buf = await res.arrayBuffer();
      if (ac.signal.aborted) return;
      if (mobilePdf) {
        await renderPdfMobile(body, buf, ac);
      } else {
        const blob = new Blob([buf], { type: 'application/pdf' });
        activeBlobUrl = URL.createObjectURL(blob);
        const frame = el('iframe', 'viewer-pdf');
        frame.src = activeBlobUrl;
        frame.title = it.name;
        body.replaceChildren(frame);
      }
    } catch (err) {
      if (err?.name !== 'AbortError') renderFallback(body, it, ext, avatarCls, onDownload, t("Impossible d'afficher le PDF."));
    }
    return;
  }

  if (isVideo) {
    const video = el('video', 'viewer-video');
    video.src = `${raw}?inline=1`;
    video.controls = true;
    video.playsInline = true;
    video.preload = 'metadata';
    video.addEventListener('error', () => renderFallback(body, it, ext, avatarCls, onDownload, t('Lecture vidéo impossible dans ce navigateur.')));
    body.replaceChildren(video);
    return;
  }

  if (isAudio) {
    const wrap = el('div', 'viewer-fallback');
    const av = el('div', `drop-avatar viewer-av ${avatarCls}`);
    av.textContent = (ext || 'AUD').slice(0, 4);
    const title = el('strong');
    title.textContent = it.name;
    const audio = el('audio', 'viewer-audio');
    audio.src = `${raw}?inline=1`;
    audio.controls = true;
    wrap.append(av, title, audio);
    body.replaceChildren(wrap);
    return;
  }

  if (isText) {
    showLoading();
    const ac = new AbortController();
    activeAbort = ac;
    try {
      const res = await fetch(`${raw}?inline=1`, { credentials: 'same-origin', signal: ac.signal });
      if (!res.ok) throw new Error();
      const txt = await res.text();
      if (ac.signal.aborted) return;
      const wrap = el('div', 'viewer-text-wrap');
      const bar = el('div', 'viewer-text-bar');
      const cp = el('button', 'btn btn-ghost btn-sm', `${icon('copy')}<span>${t('Copier')}</span>`);
      cp.type = 'button';
      cp.addEventListener('click', () => copyText(txt, cp));
      bar.append(cp);
      const pre = el('pre', 'viewer-text');
      pre.textContent = txt;
      wrap.append(bar, pre);
      body.replaceChildren(wrap);
    } catch (err) {
      if (err?.name !== 'AbortError') renderFallback(body, it, ext, avatarCls, onDownload, t('Impossible de lire le fichier texte.'));
    }
    return;
  }

  renderFallback(body, it, ext, avatarCls, onDownload);
}
