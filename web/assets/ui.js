// Primitives UI, état partagé et client API pour hop.
import { icon } from './icons.js';
import { $, store, el } from './fmt.js';
import { t, tError } from './i18n.js';

export const coarse = matchMedia('(pointer: coarse)').matches;
export const canCopyFiles = !!(window.ClipboardItem && navigator.clipboard?.write);

export const state = {
  me: null, lastSig: '', es: null, pendingShare: false, invite: '', approve: '',
  deviceCount: 0, items: [], drops: [], selectedDrop: '', view: 'hop',
  query: '', filter: 'all', sort: store.get('fc.sort') || 'recent',
  selecting: false, selected: new Set(),
};

let onLoggedOut = () => {};
export function setOnLoggedOut(fn) { onLoggedOut = fn; }

// Annonce discrète pour lecteurs d'écran (confirmations armed, changements d'état).
let liveRegion = null;
export function announce(msg) {
  if (!liveRegion) {
    liveRegion = el('div', 'sr-only');
    liveRegion.setAttribute('role', 'status');
    liveRegion.setAttribute('aria-live', 'polite');
    document.body.append(liveRegion);
  }
  liveRegion.textContent = msg;
}

export function toast(msg, actionLabel, onAction) {
  const t = $('#toast');
  t.replaceChildren(document.createTextNode(msg));
  t.classList.toggle('interactive', !!actionLabel);
  if (actionLabel && onAction) {
    const b = el('button', 'toast-act');
    b.type = 'button';
    b.textContent = actionLabel;
    b.addEventListener('click', () => {
      onAction();
      t.classList.remove('show', 'interactive');
      if (t.hidePopover && t.matches(':popover-open')) t.hidePopover();
    });
    t.append(b);
  }
  if (t.showPopover && !t.matches(':popover-open')) t.showPopover();
  requestAnimationFrame(() => t.classList.add('show'));
  clearTimeout(toast.t);
  toast.t = setTimeout(() => {
    t.classList.remove('show', 'interactive');
    setTimeout(() => { if (!t.classList.contains('show') && t.hidePopover && t.matches(':popover-open')) t.hidePopover(); }, 300);
  }, actionLabel ? 4200 : 2600);
}

export function armed(btn, label = t('Supprimer ?')) {
  label = t(label); // t() est idempotent sur une chaîne déjà traduite
  if (btn.classList.contains('armed')) { disarm(btn); return true; }
  btn.dataset.rest = btn.innerHTML;
  btn.dataset.restLabel = btn.getAttribute('aria-label') || '';
  btn.classList.add('armed');
  if (btn.classList.contains('icon-btn')) btn.insertAdjacentHTML('beforeend', `<span>${label}</span>`);
  else btn.textContent = label;
  // La confirmation doit être perceptible : aria-label synchronisé + annonce live.
  btn.setAttribute('aria-label', label);
  announce(label);
  btn.armTimer = setTimeout(() => disarm(btn), 3500);
  return false;
}

export function disarm(btn) {
  clearTimeout(btn.armTimer);
  if (!btn.classList.contains('armed')) return;
  btn.classList.remove('armed');
  btn.innerHTML = btn.dataset.rest;
  if (btn.dataset.restLabel) btn.setAttribute('aria-label', btn.dataset.restLabel);
  else btn.removeAttribute('aria-label');
  delete btn.dataset.restLabel;
}

export function flash(btn, label = t('Copié')) {
  clearTimeout(btn.flashTimer);
  if (btn.dataset.idle === undefined) btn.dataset.idle = btn.innerHTML;
  btn.innerHTML = icon('check') + (btn.classList.contains('icon-btn') ? '' : `<span>${label}</span>`);
  btn.flashTimer = setTimeout(() => { btn.innerHTML = btn.dataset.idle; delete btn.dataset.idle; }, 1600);
}

export async function copyText(text, btn, label) {
  try {
    await navigator.clipboard.writeText(text);
  } catch {
    const ta = el('textarea');
    ta.value = text;
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    document.body.append(ta);
    ta.select();
    const ok = document.execCommand('copy');
    ta.remove();
    if (!ok) { toast(t('Copie impossible')); return false; }
  }
  if (btn) flash(btn, label);
  else toast(t('Copié'));
  return true;
}

// Télécharge un blob via une ancre temporaire ; l'URL objet est révoquée après revokeMs ms.
export function saveBlob(blob, name, revokeMs) {
  const u = URL.createObjectURL(blob);
  const a = el('a');
  a.href = u;
  a.download = name;
  a.click();
  setTimeout(() => URL.revokeObjectURL(u), revokeMs);
}

export function openDialog(dlg) {
  dlg.showModal();
  dlg.focus();
}

export function iconButton(name, label, onClick, cls = '') {
  const b = el('button', `icon-btn ${cls}`, icon(name));
  b.type = 'button';
  b.title = label;
  b.setAttribute('aria-label', label);
  b.addEventListener('click', onClick);
  return b;
}

export function actButton(name, label, onClick, title) {
  const b = el('button', 'act', `${icon(name)}<span>${label}</span>`);
  b.type = 'button';
  if (title) b.title = title;
  b.addEventListener('click', onClick);
  return b;
}

export function formError(form, msg) {
  const e = form.querySelector('.form-error');
  e.textContent = msg;
  e.hidden = !msg;
}

// Navigation clavier dans un tablist ARIA : flèches gauche/droite, Home/End.
// Le clic est rejoué sur l'onglet cible pour réutiliser la logique de sélection existante.
export function arrowTabKeys(list) {
  if (!list) return;
  list.addEventListener('keydown', (e) => {
    const tabs = [...list.querySelectorAll('[role="tab"]')].filter((x) => !x.hidden && !x.disabled);
    const i = tabs.indexOf(document.activeElement);
    if (i < 0) return;
    let j = -1;
    if (e.key === 'ArrowRight') j = (i + 1) % tabs.length;
    else if (e.key === 'ArrowLeft') j = (i - 1 + tabs.length) % tabs.length;
    else if (e.key === 'Home') j = 0;
    else if (e.key === 'End') j = tabs.length - 1;
    if (j < 0) return;
    e.preventDefault();
    tabs[j].focus();
    tabs[j].click();
  });
}

// Roving tabindex : seul l'onglet sélectionné est dans l'ordre de tabulation.
export function syncTabIndex(list) {
  if (!list) return;
  for (const tab of list.querySelectorAll('[role="tab"]')) {
    tab.tabIndex = tab.getAttribute('aria-selected') === 'true' ? 0 : -1;
  }
}

// Sur mobile/tablette (où navigator.share existe), « Partager… » est l'action principale.
export function primaryOnTouch(copyBtn, shareBtn) {
  const share = coarse && !!navigator.share;
  shareBtn.hidden = !navigator.share;
  shareBtn.classList.toggle('btn-primary', share);
  shareBtn.classList.toggle('btn-ghost', !share);
  copyBtn.classList.toggle('btn-primary', !share);
  copyBtn.classList.toggle('btn-ghost', share);
}

export function formatFirstCase(s) {
  return (s || '').trim().replace(/\s+/g, ' ')
    .replace(/(^|[\s\-’'])(\p{L})/gu, (_, sep, ch) => sep + ch.toUpperCase())
    .replace(/(\p{L})(\p{L}+)/gu, (m, a, b) => a + b.toLowerCase());
}

export function formatLastCase(s) {
  return (s || '').trim().replace(/\s+/g, ' ').toUpperCase();
}

export function userInitials(me) {
  if (me.firstName && me.lastName) return (me.firstName[0] + me.lastName[0]).toUpperCase();
  const s = (me.displayName || me.space || '?').trim();
  return s.slice(0, 2).toUpperCase();
}

export async function api(method, path, body) {
  const opts = { method, headers: { 'X-FC': '1' }, credentials: 'same-origin' };
  if (body !== undefined) {
    opts.headers['Content-Type'] = 'application/json';
    opts.body = JSON.stringify(body);
  }
  let res;
  try { res = await fetch(path, opts); } catch {
    throw Object.assign(new Error(t('Connexion impossible. Vérifiez le réseau.')), { network: true });
  }
  let data = null;
  try { data = await res.json(); } catch { /* corps vide */ }
  if (!res.ok) {
    if (res.status === 401 && state.me) onLoggedOut(t('Session expirée, reconnectez-vous.'));
    // Erreur traduite par son code quand le dictionnaire la connaît, sinon message serveur.
    const msg = tError(data?.error, data?.message) || t('Erreur {status}', { status: res.status });
    throw Object.assign(new Error(msg), { status: res.status, code: data?.error });
  }
  return data;
}
