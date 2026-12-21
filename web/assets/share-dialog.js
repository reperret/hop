// Modale « Partager par lien / e-mail » de hop.
import { icon } from './icons.js';
import { $, el, store, fmtAgo, fmtLeft, plural, locale } from './fmt.js';
import { t } from './i18n.js';
import { state, api, toast, armed, flash, copyText, openDialog, saveBlob } from './ui.js';

let shareItem = null;
let shareBatchIds = null;
let isBatchMode = false;
let activeShare = null;
let historyLoadedToken = null;
let onRefresh = () => {};

function shareTitle(it) {
  if (it.kind === 'file') return it.name;
  if (it.name) return it.name;
  if (it.locked) return t('ce texte');
  const txt = it.text.trim().replace(/\s+/g, ' ');
  return `« ${txt.length > 40 ? `${txt.slice(0, 40)}…` : txt} »`;
}

function showShareBanner(msg) {
  const b = $('#share-banner');
  $('#share-banner-text').textContent = msg;
  b.hidden = false;
  b.style.animation = 'none';
  void b.offsetWidth;
  b.style.animation = '';
}

function setSaveState(text, saved = false) {
  const s = $('#share-save-state');
  s.textContent = text;
  s.classList.toggle('saved', saved);
}

function closestTTL(expiresAt) {
  if (!expiresAt) return 'never';
  const rem = expiresAt - Math.floor(Date.now() / 1000);
  const steps = [
    ['1h', 3600],
    ['1d', 86400],
    ['3d', 3 * 86400],
    ['7d', 7 * 86400],
    ['30d', 30 * 86400],
  ];
  let best = '7d';
  let diff = Infinity;
  for (const [k, s] of steps) {
    const d = Math.abs(rem - s);
    if (d < diff) { diff = d; best = k; }
  }
  return best;
}

function renderShareButton() {
  const mail = !!$('#share-to').value.trim();
  const btn = $('#btn-share-create');
  btn.hidden = !!activeShare && !mail;
  if (btn.hidden) return;
  const label = mail ? t('Envoyer par mail') : isBatchMode ? t('Créer le lot') : t('Créer le lien');
  btn.innerHTML = `${icon(mail ? 'mail' : isBatchMode ? 'package' : 'link')}<span>${label}</span>`;
}

function showShareForm() {
  $('#share-new').hidden = false;
  $('#share-error').hidden = true;
  $('#share-note-field').hidden = !isBatchMode;
  $('#share-pass').value = '';
  $('#btn-share-pass-apply').hidden = true;
  $('#share-pass').placeholder = activeShare?.protected ? t('Inchangé (saisir pour modifier)') : t('Aucun');
  $('#share-clear-pass').checked = false;
  $('#share-clear-pass-wrap').hidden = !activeShare?.protected;
  if (activeShare) {
    $('#share-ttl').value = closestTTL(activeShare.expiresAt);
    $('#share-max').value = String(activeShare.maxDownloads || 0);
    if (isBatchMode) $('#share-note').value = activeShare.note || '';
    if (activeShare.notifyEmail) {
      $('#share-notify-on').checked = true;
      $('#share-notify').value = activeShare.notifyEmail;
      $('#share-notify').hidden = false;
    }
  }
  $('#share-footer').hidden = !activeShare;
  if (activeShare) setSaveState(t('Modification en direct'), false);
  renderShareButton();
}

function shareRules(sh) {
  const parts = [sh.maxDownloads === 1 ? t('Usage unique') : sh.maxDownloads ? t('{n} tél. max', { n: sh.maxDownloads }) : t('Illimité')];
  if (sh.protected) parts.push(t('mot de passe'));
  return parts.join(' · ');
}

function shareSummaryText(sh) {
  const count = sh.maxDownloads ? t('{done}/{max} tél.', { done: sh.downloads, max: sh.maxDownloads }) : plural(sh.downloads, 'téléchargement');
  return [shareRules(sh), sh.expiresAt ? fmtLeft(sh.expiresAt) : t('sans limite'), count].join(' · ');
}

function sixDigits() {
  const a = new Uint32Array(1);
  do { crypto.getRandomValues(a); } while (a[0] >= 4294000000);
  return String(a[0] % 1000000).padStart(6, '0');
}

function fmtDateTime(ts) {
  return new Date(ts * 1000).toLocaleString(locale(), {
    day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit',
  });
}

async function qrSvgToPngBlob(svgEl, size = 512) {
  const clone = svgEl.cloneNode(true);
  clone.setAttribute('xmlns', 'http://www.w3.org/2000/svg');
  clone.setAttribute('width', String(size));
  clone.setAttribute('height', String(size));
  const svgBlob = new Blob([new XMLSerializer().serializeToString(clone)], { type: 'image/svg+xml;charset=utf-8' });
  const url = URL.createObjectURL(svgBlob);
  try {
    const img = await new Promise((ok, ko) => {
      const i = new Image();
      i.onload = () => ok(i);
      i.onerror = () => ko(new Error(t('Conversion QR impossible')));
      i.src = url;
    });
    const canvas = document.createElement('canvas');
    canvas.width = size;
    canvas.height = size;
    const ctx = canvas.getContext('2d');
    ctx.fillStyle = '#ffffff';
    ctx.fillRect(0, 0, size, size);
    const pad = 24;
    ctx.drawImage(img, pad, pad, size - pad * 2, size - pad * 2);
    return await new Promise((ok, ko) => canvas.toBlob((b) => (b ? ok(b) : ko(new Error(t('Export PNG impossible')))), 'image/png'));
  } finally {
    URL.revokeObjectURL(url);
  }
}

async function loadDownloadHistory() {
  if (!activeShare) return;
  const tok = activeShare.token;
  historyLoadedToken = tok;
  const body = $('#share-history-body');
  body.innerHTML = `<div class="share-history-empty">${t('Chargement…')}</div>`;
  try {
    const d = await api('GET', `api/shares/${tok}/downloads`);
    if (!activeShare || activeShare.token !== tok) return;
    const list = d.downloads || [];
    if (!list.length) {
      body.innerHTML = `<div class="share-history-empty">${t('Aucun téléchargement pour l’instant.')}</div>`;
      return;
    }
    const ul = el('ul', 'share-history-list');
    for (const ev of list) {
      const li = el('li', 'share-history-row');
      if (ev.ip) li.title = ev.ip;
      const left = el('span', 'share-history-dev');
      left.textContent = ev.itemName ? `${ev.device || t('Appareil')} · ${ev.itemName}` : (ev.device || t('Appareil'));
      const right = el('span', 'share-history-when');
      right.textContent = `${fmtDateTime(ev.at)} · ${fmtAgo(ev.at)}`;
      li.append(left, right);
      ul.append(li);
    }
    body.innerHTML = '';
    body.append(ul);
  } catch (err) {
    body.innerHTML = '';
    const p = el('div', 'share-history-empty');
    p.textContent = err.message;
    body.append(p);
  }
}

// Affiche un lien existant. Aucune copie automatique : le presse-papier n'est touché
// que par un clic explicite sur « Copier » (ou l'action de partage native).
function showActiveShare(sh, { svg = '', password = '', banner = '' } = {}) {
  activeShare = sh;
  $('#share-result').hidden = false;
  $('#share-sent').hidden = true;
  for (const n of document.querySelectorAll('#share-result [data-link-only]')) n.hidden = false;

  const url = sh.url;
  $('#share-url').value = url;
  $('#share-info').textContent = shareSummaryText(sh);

  $('#share-qr').innerHTML = svg;
  $('#share-qr-wrap').hidden = true;
  $('#btn-share-qr').classList.remove('active');
  $('#btn-share-qr').setAttribute('aria-expanded', 'false');

  const hist = $('#share-history');
  hist.open = false;
  historyLoadedToken = null;
  $('#share-history-body').innerHTML = '';

  const copy = $('#btn-share-copy');
  copy.onclick = () => copyText(url, copy, t('Copié'));
  const native = $('#btn-share-native');
  native.hidden = !navigator.share;
  native.onclick = () => navigator.share({ title: 'hop', url }).catch(() => {});

  if (banner) showShareBanner(banner);

  $('#share-pass-note').hidden = !password;
  if (password) {
    $('#share-pass-value').textContent = password;
    $('#btn-share-pass-copy').onclick = (e) => copyText(password, e.currentTarget);
  }
  showShareForm();
}

export async function openShare(it, batchIds = null, existingShare = null) {
  shareItem = it;
  shareBatchIds = batchIds;
  isBatchMode = !!batchIds;
  activeShare = null;
  $('#share-banner').hidden = true;
  $('#share-result').hidden = true;
  $('#share-footer').hidden = true;
  $('#share-what').textContent = batchIds ? t('Lot de {n} éléments', { n: batchIds.length }) : shareTitle(it);
  $('#share-to-field').hidden = !state.me.mail;
  $('#share-notify-wrap').hidden = !state.me.mail;
  $('#share-notify-on').checked = false;
  $('#share-notify').hidden = true;
  $('#share-notify').value = store.get('fc.share.notify') || state.me.notifyEmail || '';
  $('#share-to').value = '';
  $('#share-note').value = '';
  $('#share-note-field').hidden = !isBatchMode;
  $('#share-ttl').value = store.get('fc.share.ttl') || '7d';
  $('#share-max').value = store.get('fc.share.max') || '0';
  if (!$('#share-ttl').value) $('#share-ttl').value = '7d';
  if (!$('#share-max').value) $('#share-max').value = '0';
  $('#share-error').hidden = true;

  if (existingShare) {
    // Modification en direct d'un lien existant (depuis l'onglet Partages).
    showActiveShare(existingShare, {});
    openDialog($('#dlg-share'));
    return;
  }

  if (!batchIds && it) {
    // Ouverture du dialogue : on retrouve un lien existant pour le modifier en direct,
    // mais on n'en crée aucun et on ne copie rien sans clic explicite.
    try {
      const d = await api('GET', `api/items/${it.id}/shares`);
      const usable = d.shares.find((sh) => !sh.email && (!sh.maxDownloads || sh.downloads < sh.maxDownloads)) || d.shares[0];
      if (usable) {
        showActiveShare(usable, {});
        openDialog($('#dlg-share'));
        return;
      }
    } catch {}
  }
  showShareForm();
  openDialog($('#dlg-share'));
}

export function openShareBatch(batch) {
  shareItem = null;
  shareBatchIds = (batch.items || []).map((x) => x.id);
  isBatchMode = true;
  activeShare = null;
  $('#share-banner').hidden = true;
  $('#share-error').hidden = true;
  $('#share-what').textContent = batch.note || t('Lot de {n} éléments', { n: batch.itemCount });
  $('#share-to-field').hidden = !state.me.mail;
  $('#share-notify-wrap').hidden = !state.me.mail;
  $('#share-notify-on').checked = false;
  $('#share-notify').hidden = true;
  $('#share-notify').value = store.get('fc.share.notify') || state.me.notifyEmail || '';
  $('#share-to').value = '';
  $('#share-note').value = batch.note || '';
  $('#share-note-field').hidden = false;
  $('#share-ttl').value = store.get('fc.share.ttl') || '7d';
  if (!$('#share-ttl').value) $('#share-ttl').value = '7d';
  showActiveShare(batch, {});
  openDialog($('#dlg-share'));
}

async function saveActiveShare({ includeTTL = false, password = '', clearPassword = false } = {}) {
  if (!activeShare) return;
  const err = $('#share-error');
  err.hidden = true;
  if (password && password.length < 6) {
    err.textContent = t('Mot de passe : 6 caractères minimum.');
    err.hidden = false;
    return;
  }
  const notifyEmail = state.me.mail && $('#share-notify-on').checked ? $('#share-notify').value.trim() : '';
  if (notifyEmail) store.set('fc.share.notify', notifyEmail);
  const body = {
    ttl: includeTTL ? $('#share-ttl').value : '',
    maxDownloads: +$('#share-max').value,
    password,
    notifyEmail,
    clearPassword,
  };
  if (isBatchMode) body.note = $('#share-note').value.trim();
  setSaveState(t('Enregistrement…'), false);
  try {
    const d = await api('PATCH', `api/shares/${activeShare.token}`, body);
    activeShare = { ...activeShare, ...d.share };
    $('#share-info').textContent = shareSummaryText(activeShare);
    if (isBatchMode) {
      $('#share-what').textContent = activeShare.note || t('Lot de {n} éléments', { n: activeShare.itemCount || shareBatchIds?.length || 0 });
    }
    $('#share-pass').value = '';
    $('#btn-share-pass-apply').hidden = true;
    $('#share-pass').placeholder = activeShare.protected ? t('Inchangé (saisir pour modifier)') : t('Aucun');
    $('#share-clear-pass').checked = false;
    $('#share-clear-pass-wrap').hidden = !activeShare.protected;
    if (password) {
      $('#share-pass-note').hidden = false;
      $('#share-pass-value').textContent = password;
      $('#btn-share-pass-copy').onclick = (e) => copyText(password, e.currentTarget);
    } else if (clearPassword) {
      $('#share-pass-note').hidden = true;
    }
    setSaveState(t('Enregistré ✓'), true);
    showShareBanner(t('Réglages enregistrés'));
    onRefresh();
  } catch (e) {
    err.textContent = e.message;
    err.hidden = false;
    setSaveState(t('Modification en direct'), false);
  }
}

async function createShare() {
  const ttl = $('#share-ttl').value;
  const maxDownloads = +$('#share-max').value;
  const password = $('#share-pass').value;
  const btn = $('#btn-share-create');
  const err = $('#share-error');
  err.hidden = true;
  if (password && password.length < 6) {
    err.textContent = t('Mot de passe : 6 caractères minimum.');
    err.hidden = false;
    return;
  }
  store.set('fc.share.ttl', ttl);
  store.set('fc.share.max', String(maxDownloads));
  const emails = $('#share-to').value.split(/[\s,;]+/).filter(Boolean);
  const notifyEmail = state.me.mail && $('#share-notify-on').checked ? $('#share-notify').value.trim() : '';
  if (notifyEmail) store.set('fc.share.notify', notifyEmail);
  const body = { ttl, maxDownloads, password, notifyEmail };
  if (isBatchMode) body.note = $('#share-note').value.trim();
  if (emails.length) body.emails = emails;
  if (shareBatchIds) body.itemIds = shareBatchIds;
  btn.disabled = true;
  btn.querySelector('span').textContent = emails.length ? t('Envoi…') : t('Création…');
  let d;
  try {
    const endpoint = shareBatchIds ? 'api/shares' : `api/items/${shareItem.id}/shares`;
    d = await api('POST', endpoint, body);
  } catch (e) {
    err.textContent = e.message;
    err.hidden = false;
    return;
  } finally {
    btn.disabled = false;
    renderShareButton();
  }
  if (d.sent) {
    $('#share-new').hidden = true;
    $('#share-footer').hidden = true;
    $('#share-result').hidden = false;
    for (const n of document.querySelectorAll('#share-result [data-link-only]')) n.hidden = true;
    $('#share-sent').hidden = false;
    $('#share-to').value = '';
    $('#share-sent').textContent = [t('Envoyé à {emails}', { emails: d.sent.map((x) => x.email).join(', ') }),
      ...d.failed.map((f) => t('Non envoyé à {email} : {message}', { email: f.email, message: f.message }))].join('\n');
    $('#share-pass-note').hidden = !password;
    if (password) {
      $('#share-pass-value').textContent = password;
      $('#btn-share-pass-copy').onclick = (e) => copyText(password, e.currentTarget);
    }
  } else {
    if (isBatchMode && d.share) {
      $('#share-what').textContent = d.share.note || t('Lot de {n} éléments', { n: d.share.itemCount || shareBatchIds?.length || 0 });
    }
    // Lien créé au clic : on l'affiche, la copie reste une action explicite de l'utilisateur.
    showActiveShare(d.share, { svg: d.svg || '', password, banner: t('Lien créé') });
  }
  onRefresh();
}

export function bindShareDialog(hooks) {
  onRefresh = hooks.onRefresh;
  $('#btn-share-create').addEventListener('click', createShare);
  $('#btn-share-delete').addEventListener('click', async (e) => {
    if (!activeShare || !armed(e.currentTarget, t('Confirmer ?'))) return;
    try {
      await api('DELETE', `api/shares/${activeShare.token}`);
      activeShare = null;
      historyLoadedToken = null;
      $('#share-result').hidden = true;
      $('#share-banner').hidden = true;
      $('#share-footer').hidden = true;
      showShareForm();
      onRefresh();
      toast(t('Lien supprimé'));
    } catch (err) { toast(err.message); }
  });
  $('#share-ttl').addEventListener('change', (e) => {
    store.set('fc.share.ttl', e.target.value);
    if (activeShare) saveActiveShare({ includeTTL: true });
  });
  $('#share-max').addEventListener('change', (e) => {
    store.set('fc.share.max', e.target.value);
    if (activeShare) saveActiveShare();
  });
  $('#share-clear-pass').addEventListener('change', (e) => {
    if (activeShare && e.target.checked) saveActiveShare({ clearPassword: true });
  });
  $('#share-note').addEventListener('change', () => {
    if (activeShare && isBatchMode) saveActiveShare();
  });
  $('#share-note').addEventListener('keydown', (e) => {
    if (e.key === 'Enter' && activeShare && isBatchMode) { e.preventDefault(); saveActiveShare(); }
  });
  $('#share-pass').addEventListener('input', (e) => {
    $('#share-error').hidden = true;
    $('#btn-share-pass-apply').hidden = !activeShare || !e.target.value.trim();
  });
  $('#share-pass').addEventListener('keydown', (e) => {
    if (e.key === 'Enter' && activeShare && e.target.value.trim()) {
      e.preventDefault();
      saveActiveShare({ password: e.target.value });
    }
  });
  $('#btn-share-pass-apply').addEventListener('click', () => {
    saveActiveShare({ password: $('#share-pass').value });
  });
  $('#share-to').addEventListener('input', renderShareButton);
  $('#share-notify-on').addEventListener('change', (e) => {
    const inp = $('#share-notify');
    inp.hidden = !e.target.checked;
    if (e.target.checked && !inp.value) inp.focus();
    if (activeShare && (!e.target.checked || inp.value.trim())) saveActiveShare();
  });
  $('#share-notify').addEventListener('change', () => {
    if (activeShare && $('#share-notify-on').checked) saveActiveShare();
  });
  $('#btn-share-gen').addEventListener('click', () => {
    const pw = sixDigits();
    $('#share-pass').value = pw;
    $('#share-error').hidden = true;
    if (activeShare) saveActiveShare({ password: pw });
  });
  $('#btn-share-qr').addEventListener('click', async (e) => {
    const btn = e.currentTarget;
    const wrap = $('#share-qr-wrap');
    const qr = $('#share-qr');
    const opening = wrap.hidden;
    if (opening && !qr.innerHTML && activeShare) {
      try {
        const q = await api('GET', `api/shares/${activeShare.token}/qr`);
        qr.innerHTML = q.svg;
      } catch (err) { toast(err.message); return; }
    }
    wrap.hidden = !opening;
    btn.classList.toggle('active', opening);
    btn.setAttribute('aria-expanded', String(opening));
  });
  $('#btn-share-qr-copy').addEventListener('click', async (e) => {
    const btn = e.currentTarget;
    const svg = $('#share-qr svg');
    if (!svg) return;
    if (navigator.clipboard?.write && window.ClipboardItem) {
      try {
        await navigator.clipboard.write([new ClipboardItem({ 'image/png': qrSvgToPngBlob(svg) })]);
        flash(btn, t('Copié'));
        showShareBanner(t('QR code copié dans le presse-papier'));
        return;
      } catch {}
    }
    try {
      const blob = await qrSvgToPngBlob(svg);
      saveBlob(blob, `qr-${activeShare?.token || 'hop'}.png`, 1000);
      toast(t('QR code téléchargé en PNG'));
    } catch (err) { toast(err.message); }
  });
  $('#btn-share-qr-dl').addEventListener('click', async () => {
    const svg = $('#share-qr svg');
    if (!svg) return;
    try {
      const blob = await qrSvgToPngBlob(svg);
      saveBlob(blob, `qr-${activeShare?.token || 'hop'}.png`, 1000);
    } catch (err) { toast(err.message); }
  });
  $('#share-history').addEventListener('toggle', (e) => {
    if (e.currentTarget.open && activeShare && historyLoadedToken !== activeShare.token) {
      loadDownloadHistory();
    }
  });
  $('#share-url').addEventListener('focus', (e) => e.target.select());
}
