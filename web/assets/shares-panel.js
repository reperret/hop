// Onglet « Partages » : lots multi-éléments et liens simples actifs.
import { icon } from './icons.js';
import { $, el, fmtSize, fmtLeft, plural } from './fmt.js';
import { t } from './i18n.js';
import { api, toast, armed, copyText, iconButton } from './ui.js';
import { openShare, openShareBatch } from './share-dialog.js';

let shareFilter = 'all';
let cached = { batches: [], links: [] };
let panelHooks = { onRefresh: () => {}, startBatchSelection: () => {} };

function shareMeta(sh) {
  const parts = [
    sh.expiresAt ? fmtLeft(sh.expiresAt) : t('sans expiration'),
    sh.maxDownloads ? t('{done}/{max} tél.', { done: sh.downloads, max: sh.maxDownloads }) : plural(sh.downloads, 'téléchargement'),
  ];
  if (sh.protected) parts.push(t('mot de passe'));
  if (sh.email) parts.push(t('envoyé à {email}', { email: sh.email }));
  return parts.join(' · ');
}

async function revoke(url, btn, confirmLabel, doneMsg) {
  if (!armed(btn, confirmLabel)) return;
  try {
    await api('DELETE', url);
    toast(doneMsg);
    await loadShares();
    panelHooks.onRefresh();
  } catch (e) { toast(e.message); }
}

function sectionHeader(titleText, kind, confirmLabel, doneMsg) {
  const row = el('div', 'shares-section-head');
  const h = el('h3', 'shares-section-title');
  h.textContent = titleText;
  const delAll = el('button', 'btn btn-ghost btn-sm danger', `${icon('trash')}<span>${t('Tout supprimer')}</span>`);
  delAll.type = 'button';
  delAll.addEventListener('click', () => revoke(`api/shares?kind=${kind}`, delAll, confirmLabel, doneMsg));
  row.append(h, delAll);
  return row;
}

const batchTitle = (n, note) => note || t(n > 1 ? 'Lot de {n} éléments' : 'Lot de {n} élément', { n });

function batchCard(b) {
  const card = el('article', 'share-batch-card');
  const head = el('div', 'share-card-head');

  const badge = el('div', 'share-card-icon', icon('package'));
  const info = el('div', 'share-card-info');
  const title = el('div', 'share-card-title');
  title.textContent = batchTitle(b.itemCount, b.note);
  const sub = el('div', 'share-card-meta');
  sub.textContent = `${plural(b.itemCount, 'élément')} · ${fmtSize(b.totalSize || 0)} · ${shareMeta(b)}`;
  info.append(title, sub);

  const actions = el('div', 'share-card-actions');
  const copyBtn = iconButton('copy', t('Copier le lien'), () => copyText(b.url, copyBtn, t('Copié')));
  const editBtn = iconButton('edit', t('Modifier ou afficher le QR code'), () => openShareBatch(b));
  const delBtn = iconButton('trash', t('Supprimer le lot (conserve les fichiers)'), () =>
    revoke(`api/shares/${b.token}`, delBtn, t('Supprimer ?'), t('Lot supprimé (fichiers conservés)')), 'danger');
  actions.append(copyBtn, editBtn, delBtn);

  head.append(badge, info, actions);
  card.append(head);

  if (b.items && b.items.length) {
    const details = el('details', 'share-batch-contents');
    const summary = el('summary');
    summary.textContent = t('Contenu ({n})', { n: b.items.length });
    const list = el('ul', 'share-batch-items');
    for (const it of b.items) {
      const li = el('li');
      const kIcon = el('span', 'share-mini-icon', icon(it.kind === 'file' ? 'file' : 'text'));
      const nm = el('span', 'share-mini-name');
      nm.textContent = it.name || t('Texte');
      const sz = el('span', 'share-mini-size');
      sz.textContent = fmtSize(it.size || 0);
      li.append(kIcon, nm, sz);
      list.append(li);
    }
    details.append(summary, list);
    card.append(details);
  }
  return card;
}

function linkRow(lv) {
  const row = el('div', 'share-link-row');
  const kIcon = el('div', 'share-card-icon share-card-icon-sm', icon(lv.itemKind === 'file' ? 'file' : 'text'));
  const info = el('div', 'share-card-info');
  const title = el('div', 'share-card-title');
  title.textContent = lv.itemName || t('Note texte');
  const sub = el('div', 'share-card-meta');
  sub.textContent = `${fmtSize(lv.itemSize || 0)} · ${shareMeta(lv)}`;
  info.append(title, sub);

  const actions = el('div', 'share-card-actions');
  const copyBtn = iconButton('copy', t('Copier le lien'), () => copyText(lv.url, copyBtn, t('Copié')));
  const editBtn = iconButton('edit', t('Réglages du lien'), () => openShare(
    { id: lv.itemId, kind: lv.itemKind, name: lv.itemName, text: lv.itemName },
    null,
    lv,
  ));
  const delBtn = iconButton('trash', t('Supprimer le lien'), () =>
    revoke(`api/shares/${lv.token}`, delBtn, t('Supprimer ?'), t('Lien supprimé')), 'danger');
  actions.append(copyBtn, editBtn, delBtn);

  row.append(kIcon, info, actions);
  return row;
}

export function renderShares() {
  const host = $('#shares-list');
  const empty = $('#shares-empty');
  if (!host) return;
  host.innerHTML = '';

  const batches = shareFilter === 'links' ? [] : cached.batches;
  const links = shareFilter === 'batches' ? [] : cached.links;

  if (batches.length) {
    const sec = el('section', 'shares-section');
    const confirmLabel = batches.length === 1 ? t('Supprimer ce lot ?') : t('Supprimer les {n} lots ?', { n: batches.length });
    sec.append(sectionHeader(t('Lots ({n})', { n: batches.length }), 'batches', confirmLabel, t('Tous les lots supprimés (fichiers conservés)')));
    for (const b of batches) sec.append(batchCard(b));
    host.append(sec);
  }

  if (links.length) {
    const sec = el('section', 'shares-section');
    const confirmLabel = links.length === 1 ? t('Supprimer ce lien ?') : t('Supprimer les {n} liens ?', { n: links.length });
    sec.append(sectionHeader(t('Liens simples ({n})', { n: links.length }), 'links', confirmLabel, t('Tous les liens simples supprimés (fichiers conservés)')));
    const box = el('div', 'share-links-box');
    for (const lv of links) box.append(linkRow(lv));
    sec.append(box);
    host.append(sec);
  }

  empty.hidden = !!(batches.length || links.length);
}

export async function loadShares() {
  try {
    const d = await api('GET', 'api/shares');
    cached = {
      batches: d.batches || d.shares || [],
      links: d.links || [],
    };
    const total = cached.batches.length + cached.links.length;
    const badge = $('#tab-shares-count');
    if (badge) {
      badge.textContent = total;
      badge.hidden = total === 0;
    }
    renderShares();
  } catch (e) { toast(e.message); }
}

export function bindSharesPanel(hooks) {
  panelHooks = { ...panelHooks, ...hooks };
  $('#shares-filter')?.addEventListener('click', (e) => {
    const btn = e.target.closest('.pill');
    if (!btn) return;
    shareFilter = btn.dataset.shareFilter;
    for (const b of $('#shares-filter').querySelectorAll('.pill')) {
      b.classList.toggle('active', b === btn);
    }
    renderShares();
  });
  $('#btn-new-batch')?.addEventListener('click', () => panelHooks.startBatchSelection());
}
