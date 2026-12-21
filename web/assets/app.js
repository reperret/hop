// hop — interface (ES modules natifs, sans dépendance ni étape de compilation).
// Toutes les URL sont relatives : l'app ignore sous quel préfixe Nginx la sert.
import { icon } from './icons.js';
import { $, store, nf, fmtSize, now, fmtAgo, fmtLeft, fmtShortLeft, fmtDate, plural, el, hashStr, fileExt, avatarClass, locale } from './fmt.js';
import { applyI18n, initLangSelectors, t } from './i18n.js';
import {
  coarse, canCopyFiles, state, api, setOnLoggedOut, toast, armed, copyText,
  openDialog, iconButton, formError, formatFirstCase, formatLastCase,
  arrowTabKeys, syncTabIndex,
} from './ui.js';
import { openShare, bindShareDialog } from './share-dialog.js';
import { renderIdentity, stopPair, checkPaired, bindAccountDialog } from './account-dialog.js';
import { loadDrops, renderDropGroups, bindDropsPanel } from './drops-panel.js';
import { loadShares, bindSharesPanel } from './shares-panel.js';
import {
  DL_MEMORY, whereSaved, hasActiveUploads, initTransfer,
  uploadFiles, dlRow, downloadFile, downloadAll, copyFile, collectDroppedFiles, zipFolderFiles,
} from './transfer.js';
import { openViewer, bindViewer } from './viewer.js';

applyI18n();

/* ---------- Connexion ---------- */
function showForm(id) {
  for (const f of document.querySelectorAll('#auth form')) f.hidden = f.id !== id;
  const first = [...$(`#${id}`).elements].find((x) => x.tagName === 'INPUT' && !x.value);
  first?.focus();
}

async function showAuth() {
  stopEvents();
  $('#boot').hidden = true;
  $('#app').hidden = true;
  $('#auth').hidden = false;
  const last = store.get('fc.space');
  if (last) $('#login-form').elements.space.value = last;
  if (state.invite) {
    // Arrivée par un lien d'invitation : directement sur la création, code prérempli.
    const f = $('#signup-form');
    f.elements.invite.value = state.invite;
    showForm('signup-form');
    return;
  }
  showForm('login-form');
  try {
    const p = await api('GET', 'api/public');
    const free = !!(p.setup || p.demo);
    $('#signup-invite-field').hidden = free;
    $('#signup-invite-field input').required = !free;
    // Le formulaire d'inscription ne doit jamais être inaccessible : lien visible
    // dès que la création de compte est possible (y compris en mode démo).
    $('#login-alt').hidden = !(p.signup || p.demo || p.setup);
    const note = $('#signup-note');
    if (p.setup) {
      note.textContent = t('Premier démarrage : créez votre espace administrateur.');
      note.hidden = false;
      $('#signup-submit').textContent = t("Créer l'espace administrateur");
      $('#signup-alt').hidden = true;
      showForm('signup-form');
    } else if (p.demo) {
      note.textContent = t('Mode démo : inscription libre, conservation 24 h max.');
      note.hidden = false;
      $('#signup-submit').textContent = t("Créer l'espace");
      $('#signup-alt').hidden = false;
    } else {
      note.hidden = true;
      $('#signup-submit').textContent = t("Créer l'espace");
      $('#signup-alt').hidden = false;
    }
  } catch { /* hors ligne : le lien reste masqué */ }
}

function bindAuthForm(form, path, fields) {
  form.addEventListener('submit', async (e) => {
    e.preventDefault();
    formError(form, '');
    const btn = form.querySelector('button[type=submit]');
    const body = Object.fromEntries(fields.map((f) => [f, form.elements[f]?.value || '']));
    if (body.space) body.space = body.space.trim().toLowerCase();
    if (body.email) body.email = body.email.trim().toLowerCase();
    if (body.firstName) body.firstName = formatFirstCase(body.firstName);
    if (body.lastName) body.lastName = formatLastCase(body.lastName);
    btn.disabled = true;
    try {
      await api('POST', path, body);
      store.set('fc.space', body.email || body.space || '');
      form.elements.password.value = '';
      state.invite = '';
      await enter();
    } catch (err) {
      formError(form, err.message);
    } finally {
      btn.disabled = false;
    }
  });
}

async function enter() {
  state.me = await api('GET', 'api/me');
  showApp();
}

function loggedOut(msg) {
  state.me = null;
  state.lastSig = '';
  stopPair();
  $('#items').replaceChildren();
  for (const d of document.querySelectorAll('dialog[open]')) d.close();
  showAuth();
  if (msg) toast(msg);
}

/* ---------- Application ---------- */
function switchMainView(view) {
  state.view = view;
  for (const b of document.querySelectorAll('.main-tab')) {
    const on = b.dataset.view === view;
    b.classList.toggle('active', on);
    b.setAttribute('aria-selected', String(on));
  }
  syncTabIndex(document.querySelector('.main-tabs'));
  $('#view-hop').hidden = view !== 'hop';
  $('#view-shares').hidden = view !== 'shares';
  $('#view-drops').hidden = view !== 'drops';
  if (view === 'shares') loadShares();
  if (view === 'drops') {
    $('#drop-notify-wrap').hidden = !state.me.mail;
    $('#drop-notify').value = store.get('fc.share.notify') || state.me.notifyEmail || '';
    loadDrops();
  }
}

function showApp() {
  $('#boot').hidden = true;
  $('#auth').hidden = true;
  $('#app').hidden = false;
  renderIdentity();
  $('#ttl').value = store.get('fc.ttl') || '7d';
  if (!$('#ttl').value) $('#ttl').value = '7d'; // valeur mémorisée qui n'existe plus dans la liste
  $('#opt-once').checked = false; // une limite ne se mémorise jamais (cf. resetReads)
  renderOptions();
  renderUsage(state.me.usage);
  switchMainView('hop');
  refresh();
  loadShares();
  loadDrops();
  startEvents();
  if (state.pendingShare) receiveShare();
  if (state.approve) promptApprove();
}

function renderUsage(usage) {
  if (!state.me) return;
  state.me.usage = usage;
  const p = Math.min(100, (usage / state.me.quota) * 100);
  $('#usage-bar').style.setProperty('--p', `${p}%`);
  $('#usage-text').textContent = t('{used} sur {max}', { used: fmtSize(usage), max: fmtSize(state.me.quota) });
}

// Indicateur hors ligne discret : aucune notification sonore ou toast repeté.
function setOffline(on) {
  const pill = $('#offline-pill');
  if (pill) pill.hidden = !on;
}

let refreshing = null;
let refreshAgain = false;
async function refresh() {
  if (refreshing) { refreshAgain = true; return refreshing; }
  refreshing = (async () => {
    do {
      refreshAgain = false;
      try {
        const d = await api('GET', 'api/items');
        setOffline(false);
        renderUsage(d.usage);
        renderItems(d.items);
        loadShares();
      } catch { setOffline(true); /* hors ligne : on garde l'affichage */ }
    } while (refreshAgain && state.me);
  })();
  await refreshing;
  refreshing = null;
}

function visibleItems() {
  let arr = state.items;
  if (state.filter !== 'all') arr = arr.filter((i) => i.kind === state.filter);
  if (state.query) {
    arr = arr.filter((i) => `${i.name || ''} ${i.text || ''} ${i.dropAuthor || ''} ${i.dropLabel || ''} ${i.dropNote || ''}`.toLowerCase().includes(state.query));
  }
  const byName = (i) => (i.name || i.text || '').toLowerCase();
  return [...arr].sort((a, b) => {
    if (state.sort === 'name') return byName(a).localeCompare(byName(b), locale());
    if (state.sort === 'size') return (b.size || 0) - (a.size || 0);
    if (state.sort === 'expiry') return (a.expiresAt ?? Infinity) - (b.expiresAt ?? Infinity);
    return b.createdAt - a.createdAt;
  });
}

// Clé de rendu : empreinte du contenu (FNV-1a) et non sa longueur, pour qu'une édition
// de même longueur rafraîchisse quand même le nœud.
function itemKey(it, isSel) {
  return `${it.id}:${it.reads}:${it.shares}:${it.pinned ? 1 : 0}:${it.name || ''}:${hashStr(it.text || '')}:${it.dropAuthor || ''}:${it.dropNote || ''}:${isSel ? 1 : 0}`;
}

function renderItems(items) {
  state.items = items;
  const visible = visibleItems();
  const pinned = visible.filter((i) => i.pinned && !i.dropToken);
  const mine = visible.filter((i) => !i.pinned && !i.dropToken);
  const allDropped = items.filter((i) => !!i.dropToken);
  const dropped = state.selectedDrop
    ? allDropped.filter((i) => i.dropToken === state.selectedDrop)
    : [];

  // Prune selection to still-existing items
  const ids = new Set(items.map((i) => i.id));
  for (const id of [...state.selected]) if (!ids.has(id)) state.selected.delete(id);
  if (items.length < 2 && state.selecting) state.selecting = false;

  const hasFiles = items.some((i) => !i.dropToken && i.kind === 'file');
  const hasTexts = items.some((i) => !i.dropToken && i.kind === 'text');
  const ownCount = items.filter((i) => !i.dropToken).length;
  const showSearch = ownCount >= 1 || !!state.query;
  const showPills = (hasFiles && hasTexts) || state.filter !== 'all';
  const showSort = ownCount >= 2;
  const showSelect = ownCount >= 2;
  $('#search-input').hidden = !showSearch;
  $('#filter-pills').hidden = !showPills;
  $('#sort-select').hidden = !showSort;
  $('#sort-select').value = state.sort;
  $('#btn-select').hidden = !showSelect;
  $('#btn-select').textContent = state.selecting ? t('Terminer') : t('Sélectionner');
  $('#list-bar').hidden = !showSearch && !showPills && !showSort && !showSelect;
  const activeSel = state.selecting || state.selected.size > 0;
  $('#view-hop').classList.toggle('is-selecting', activeSel);
  $('#select-bar').hidden = !activeSel;
  updateSelectBar();

  // La clé inclut les champs modifiables pour forcer le rafraîchissement du nœud.
  const key = (i) => itemKey(i, state.selected.has(i.id));
  const sig = `${pinned.map(key).join(',')}||${mine.map(key).join(',')}||${state.selectedDrop}:${dropped.map(key).join(',')}`;
  $('#empty').hidden = ownCount > 0;
  $('#btn-clear').hidden = items.filter((i) => !i.dropToken && !i.pinned).length === 0;
  // Le zip ne prend pas les fichiers à téléchargements limités (cf. handleZip) ; utile dès deux fichiers.
  const files = items.filter((i) => i.kind === 'file');
  const zipped = files.filter((i) => !i.maxReads);
  state.zip = { size: zipped.reduce((s, i) => s + i.size, 0), left: files.length - zipped.length };
  $('#btn-zip').hidden = zipped.length < 2;

  $('#pinned-items-wrap').hidden = pinned.length === 0;
  $('#pinned-items-count').textContent = String(pinned.length);
  syncPinnedCollapsed();
  $('#drop-items-wrap').hidden = !state.selectedDrop;
  const selDropObj = state.drops.find((d) => d.token === state.selectedDrop);
  $('#drop-items-title').textContent = selDropObj ? selDropObj.label : t('Éléments reçus');
  $('#drop-items-count').textContent = String(dropped.length);

  if (sig === state.lastSig) { updateTimes(); return; }
  state.lastSig = sig;
  const syncList = (container, arr) => {
    const old = new Map([...container.children].map((n) => [n.dataset.key, n]));
    container.replaceChildren(...arr.map((it) => old.get(key(it)) || itemNode(it)));
  };
  syncList($('#pinned-items'), pinned);
  syncList($('#items'), mine);
  renderDropGroups($('#drop-items'), dropped, itemNode);
  updateTimes();
}

let pinnedCollapsed = store.get('fc.pinned.collapsed') === '1';

function syncPinnedCollapsed() {
  const collapsed = pinnedCollapsed && !state.query;
  $('#pinned-items-wrap').classList.toggle('collapsed', collapsed);
  $('#pinned-items').hidden = collapsed;
  $('#btn-pinned-toggle').setAttribute('aria-expanded', String(!collapsed));
}

function updateSelectBar() {
  const n = state.selected.size;
  const vis = visibleItems().filter((i) => !i.dropToken);
  const allSelected = vis.length > 0 && vis.every((i) => state.selected.has(i.id));
  $('#btn-sel-all').textContent = allSelected ? t('Tout désélectionner') : t('Tout sélectionner');
  $('#select-count').textContent = `${plural(n, 'sélectionné')}`;
  const selItems = state.items.filter((i) => state.selected.has(i.id));
  const selFiles = selItems.filter((i) => i.kind === 'file' && !i.maxReads);
  $('#btn-sel-share').disabled = n < 2;
  $('#btn-sel-zip').disabled = selFiles.length === 0;
  $('#btn-sel-del').disabled = n === 0;
}

function looksLikeCode(txt) {
  if (!txt || txt.length < 16) return false;
  if (/^\s*[\[{][\s\S]*[\]}]\s*$/.test(txt)) return true;
  if (/^(curl|ssh|git|docker|npm|go|python|bash|sudo|SELECT|INSERT|UPDATE|CREATE|function|const|let|import|package)\b/m.test(txt)) return true;
  const lines = txt.split('\n');
  return lines.length >= 3 && lines.filter((l) => /^(\s{2,}|\t)/.test(l)).length >= 2;
}

function updateTimes() {
  for (const n of document.querySelectorAll('[data-ago]')) n.textContent = fmtAgo(+n.dataset.ago);
  for (const n of document.querySelectorAll('[data-left]')) n.textContent = fmtLeft(+n.dataset.left);
  for (const n of document.querySelectorAll('[data-ring-exp]')) {
    const exp = +n.dataset.ringExp;
    const created = +n.dataset.ringStart;
    const total = Math.max(1, exp - created);
    const pct = Math.max(0, Math.min(100, ((exp - now()) / total) * 100));
    n.style.setProperty('--p-num', pct.toFixed(1));
    n.classList.toggle('warn', pct > 10 && pct <= 25);
    n.classList.toggle('soon', pct <= 10);
    n.title = fmtLeft(exp);
    n.querySelector('b').textContent = fmtShortLeft(exp);
  }
}

function linkify(node, text) {
  let last = 0;
  for (const m of text.matchAll(/\bhttps?:\/\/[^\s<>"']+/g)) {
    const url = m[0].replace(/[.,;:!?)\]]+$/, '');
    node.append(text.slice(last, m.index));
    const a = document.createElement('a');
    a.href = url;
    a.textContent = url;
    a.target = '_blank';
    a.rel = 'noopener noreferrer';
    node.append(a);
    last = m.index + url.length;
  }
  node.append(text.slice(last));
}

function readsLeft(it) {
  const n = it.maxReads - it.reads;
  if (it.maxReads === 1) return t(it.kind === 'text' ? 'lecture unique' : 'téléchargement unique');
  const key = it.kind === 'text'
    ? (n > 1 ? '{n} lectures restantes' : '{n} lecture restante')
    : (n > 1 ? '{n} téléchargements restants' : '{n} téléchargement restant');
  return t(key, { n });
}

function closeItemMenus(except = null) {
  for (const m of document.querySelectorAll('.item-menu:not([hidden])')) {
    if (m !== except) m.hidden = true;
  }
}

function menuRow(iconName, label, onClick, cls = '') {
  const b = el('button', `menu-item ${cls}`.trim(), `${icon(iconName)}<span>${label}</span>`);
  b.type = 'button';
  b.addEventListener('click', (e) => {
    e.stopPropagation();
    onClick(e);
  });
  return b;
}

function itemNode(it) {
  const canChk = !it.dropToken;
  const isSel = canChk && state.selected.has(it.id);
  const node = el('article', `item new${it.pinned ? ' pinned' : ''}${canChk ? ' can-chk' : ''}${isSel ? ' is-selected' : ''}`);
  node.dataset.key = itemKey(it, isSel);
  node.title = t('Ajouté le {date}', { date: fmtDate(it.createdAt) });
  node.addEventListener('animationend', () => node.classList.remove('new'), { once: true });
  const body = el('div', 'item-body');
  const meta = el('div', 'item-meta');
  const sizeCol = el('div', 'item-size');
  const expCol = el('div', 'item-exp');
  const actions = el('div', 'item-actions');
  const menuEntries = [];
  const raw = `api/items/${it.id}/raw`;
  const what = it.name || (it.kind === 'file' ? it.name : t('ce texte'));
  let ic;

  if (canChk) {
    const chk = el('input', 'item-check');
    chk.type = 'checkbox';
    chk.checked = isSel;
    chk.setAttribute('aria-label', t('Sélectionner {name}', { name: what }));
    chk.addEventListener('change', () => {
      if (chk.checked) {
        state.selected.add(it.id);
        state.selecting = true;
      } else {
        state.selected.delete(it.id);
        if (state.selected.size === 0 && !coarse) state.selecting = false;
      }
      renderItems(state.items);
    });
    node.append(chk);
  }

  if (it.kind === 'text' && it.locked) {
    ic = el('div', 'item-ic', icon('lock'));
    if (it.name) { const t2 = el('div', 'item-title'); t2.textContent = it.name; body.append(t2); }
    const p = el('p', 'item-locked');
    p.textContent = t('Texte masqué');
    body.append(p, meta);
    const last = it.maxReads - it.reads === 1;
    actions.append(iconButton('eye', last ? t('Lire (dernière lecture)') : t('Lire'), () => revealText(it), 'item-direct-act'));
    menuEntries.push(menuRow('lock', last ? t('Lire (dernière lecture)') : t('Lire le texte'), () => { closeItemMenus(); revealText(it); }, 'menu-mobile-only'));
  } else if (it.kind === 'text') {
    ic = el('div', 'item-ic drop-avatar av-txt');
    ic.textContent = 'TXT';
    if (it.name) { const t2 = el('div', 'item-title'); t2.textContent = it.name; body.append(t2); }
    const p = el('p', `item-text${looksLikeCode(it.text) ? ' mono' : ''}`);
    linkify(p, it.text);
    body.append(p);
    if (it.text.split('\n').length > 6 || it.text.length > 420) {
      const more = el('button', 'link link-muted item-more');
      more.type = 'button';
      more.textContent = t('Afficher tout');
      more.addEventListener('click', () => {
        more.textContent = p.classList.toggle('open') ? t('Réduire') : t('Afficher tout');
      });
      body.append(more);
    }
    body.append(meta);
    sizeCol.textContent = `${nf.format([...it.text].length)} ${t('car.')}`;
    actions.append(iconButton('copy', t('Copier le texte'), (e) => copyText(it.text, e.currentTarget), 'item-direct-act'));
    menuEntries.push(menuRow('copy', t('Copier le texte'), (e) => { copyText(it.text, e.currentTarget); closeItemMenus(); }, 'menu-mobile-only'));
  } else {
    const isImg = (/^image\/(png|jpeg|gif|webp)$/.test(it.mime) || /\.(png|jpe?g|gif|webp)$/i.test(it.name)) && !it.maxReads;
    const isTextFile = !it.maxReads && it.size <= 1 << 20
      && (/^text\/plain/.test(it.mime) || /\.(txt|md|csv|tsv|json|log|ya?ml)$/i.test(it.name));
    const canView = !it.maxReads;
    const ext = fileExt(it.name);
    const avCls = avatarClass(ext);
    const triggerDownload = () => {
      if (it.size > DL_MEMORY) { dlRow(it.name, it.size).done(t('Confié au navigateur'), whereSaved); return; }
      downloadFile(it, raw);
    };
    const launchViewer = (e) => {
      e.preventDefault();
      openViewer(it, { raw, ext, avatarCls: avCls, onShare: openShare, onDownload: triggerDownload });
    };
    if (isImg) {
      ic = el('a', 'item-ic item-thumb');
      ic.href = `${raw}?inline=1`;
      ic.title = t('Ouvrir {name}', { name: it.name });
      ic.addEventListener('click', launchViewer);
      const img = el('img');
      img.loading = 'lazy';
      img.alt = it.name;
      img.src = `${raw}?thumb=1`;
      img.addEventListener('error', () => { ic.classList.remove('item-thumb'); ic.innerHTML = icon('image'); });
      ic.append(img);
    } else if (it.maxReads) {
      ic = el('div', 'item-ic', icon('lock'));
    } else {
      ic = el('a', `item-ic drop-avatar ${avCls}`);
      ic.textContent = ext.slice(0, 4);
      ic.href = `${raw}?inline=1`;
      ic.title = t('Ouvrir {name}', { name: it.name });
      ic.addEventListener('click', launchViewer);
    }
    const name = el(canView ? 'a' : 'div', 'item-name');
    name.textContent = it.name;
    if (canView) {
      name.href = `${raw}?inline=1`;
      name.title = t('Ouvrir {name}', { name: it.name });
      name.addEventListener('click', launchViewer);
    }
    body.append(name, meta);
    sizeCol.textContent = fmtSize(it.size);
    const dl = el('a', 'icon-btn item-direct-act', icon('download'));
    dl.href = raw;
    dl.download = it.name;
    dl.title = t('Télécharger {name}', { name: it.name });
    dl.setAttribute('aria-label', t('Télécharger {name}', { name: it.name }));
    dl.addEventListener('click', (e) => {
      if (e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
      e.preventDefault();
      triggerDownload();
    });
    menuEntries.push(menuRow('download', t('Télécharger'), () => {
      closeItemMenus();
      triggerDownload();
    }, 'menu-mobile-only'));
    if (canCopyFiles && (isImg || isTextFile)) {
      menuEntries.push(menuRow('copy', isImg ? t("Copier l'image") : t('Copier le contenu'), (e) => {
        copyFile(raw, isImg, e.currentTarget);
        closeItemMenus();
      }));
    }
    actions.append(dl);
  }

  if (it.maxReads) meta.append(el('span', 'badge', readsLeft(it)));
  // Anneau d'expiration 30x30 dans sa propre colonne alignée (zéro bruit).
  if (it.expiresAt && !it.pinned) {
    const ring = el('span', 'exp-ring-lg',
      '<svg viewBox="0 0 36 36" aria-hidden="true"><circle class="exp-ring-track" cx="18" cy="18" r="15.5"/><circle class="exp-ring-arc" cx="18" cy="18" r="15.5" pathLength="100"/></svg><b></b>');
    ring.dataset.ringExp = it.expiresAt;
    ring.dataset.ringStart = it.createdAt;
    expCol.append(ring);
  }

  // Action partage avec micro-point vert discret si un lien public est actif.
  if (!actions.childElementCount) actions.append(el('span', 'item-act-spacer item-direct-act'));
  const shareBtn = iconButton('link', it.shares ? t('Lien actif ({name}) — cliquer pour copier ou régler', { name: what }) : t('Partager {name} par lien', { name: what }), () => openShare(it), it.shares ? 'has-share item-direct-act' : 'item-direct-act');
  actions.append(shareBtn);
  menuEntries.push(
    menuRow('link', it.shares ? t('Lien de partage (actif)') : t('Partager par lien'), () => { closeItemMenus(); openShare(it); }, it.shares ? 'menu-mobile-only menu-has-share' : 'menu-mobile-only'),
    el('div', 'menu-sep menu-mobile-only'),
  );

  // Actions directes en icônes sur desktop (> 640 px) ; menu « ⋯ » compact sur mobile.
  const inlineActs = el('div', 'item-inline-acts');
  if (!it.maxReads) {
    const togglePin = async () => {
      closeItemMenus();
      try { await api('PATCH', `api/items/${it.id}`, { pinned: !it.pinned }); refresh(); } catch (err) { toast(err.message); }
    };
    const pinLabel = it.pinned ? t('Désépingler') : t('Épingler');
    inlineActs.append(iconButton('pin', pinLabel, togglePin, it.pinned ? 'active' : ''));
    menuEntries.push(menuRow('pin', pinLabel, togglePin));
  } else {
    inlineActs.append(el('span', 'item-act-spacer'));
  }
  if (!it.locked) {
    const editLabel = it.kind === 'file' ? t('Renommer') : t('Modifier');
    const doEdit = () => { closeItemMenus(); openEdit(it); };
    inlineActs.append(iconButton('edit', editLabel, doEdit));
    menuEntries.push(menuRow('edit', editLabel, doEdit));
  } else {
    inlineActs.append(el('span', 'item-act-spacer'));
  }
  const doDel = async (e) => {
    if (!armed(e.currentTarget, t('Supprimer ?'))) return;
    closeItemMenus();
    try { await api('DELETE', `api/items/${it.id}`); refresh(); } catch (err) { toast(err.message); }
  };
  inlineActs.append(iconButton('trash', t('Supprimer {name}', { name: what }), doDel, 'danger'));
  actions.append(inlineActs);

  if (menuEntries.length) menuEntries.push(el('div', 'menu-sep'));
  menuEntries.push(menuRow('trash', t('Supprimer'), async (e) => {
    if (!armed(e.currentTarget, t('Confirmer ?'))) return;
    closeItemMenus();
    try { await api('DELETE', `api/items/${it.id}`); refresh(); } catch (err) { toast(err.message); }
  }, 'danger'));

  const wrap = el('div', 'item-more-wrap');
  const menu = el('div', 'item-menu');
  menu.hidden = true;
  menu.append(...menuEntries);
  const trigger = iconButton('dots', t("Plus d'actions pour {name}", { name: what }), (e) => {
    e.stopPropagation();
    const opening = menu.hidden;
    closeItemMenus(menu);
    menu.hidden = !opening;
    if (opening) {
      const rect = trigger.getBoundingClientRect();
      menu.classList.toggle('open-up', rect.bottom + 260 > window.innerHeight && rect.top > 260);
    }
  }, it.shares ? 'has-share' : '');
  wrap.append(trigger, menu);
  actions.append(wrap);

  node.append(ic, body, sizeCol, expCol, actions);
  return node;
}

let editItem = null;
let editExt = '';
function splitFileExt(name) {
  const low = name.toLowerCase();
  for (const multi of ['.tar.gz', '.tar.bz2', '.tar.xz', '.tar.zst']) {
    if (low.endsWith(multi) && name.length > multi.length) {
      const cut = name.length - multi.length;
      return { base: name.slice(0, cut), ext: name.slice(cut) };
    }
  }
  const dot = name.lastIndexOf('.');
  if (dot > 0 && dot < name.length - 1) {
    return { base: name.slice(0, dot), ext: name.slice(dot) };
  }
  return { base: name, ext: '' };
}

function openEdit(it) {
  editItem = it;
  $('#edit-error').hidden = true;
  $('#edit-title').textContent = it.kind === 'file' ? t('Renommer le fichier') : t('Modifier le texte');
  $('#edit-name-label').textContent = it.kind === 'file' ? t('Nom du fichier') : t('Titre (facultatif)');
  if (it.kind === 'file') {
    const { base, ext } = splitFileExt(it.name || '');
    editExt = ext;
    $('#edit-name').value = base;
    $('#edit-ext').textContent = ext;
    $('#edit-ext').hidden = !ext;
  } else {
    editExt = '';
    $('#edit-name').value = it.name || '';
    $('#edit-ext').hidden = true;
  }
  const canText = it.kind === 'text' && !it.maxReads;
  $('#edit-text-field').hidden = !canText;
  $('#edit-text').value = canText ? it.text : '';
  openDialog($('#dlg-edit'));
}

// Le serveur décompte la lecture (et efface le texte à la dernière) : on l'affiche dans un
// dialogue, indépendant de la liste qui va le voir disparaître.
async function revealText(it) {
  let d;
  try { d = await api('POST', `api/items/${it.id}/reveal`); } catch (err) { toast(err.message); refresh(); return; }
  // Seule la dernière lecture mérite un mot : le texte vient d'être effacé du serveur.
  const last = it.maxReads - it.reads <= 1;
  $('#reveal-note').textContent = last ? t('Dernière lecture : copiez-le avant de fermer.') : '';
  $('#reveal-note').hidden = !last;
  $('#reveal-text').textContent = d.text;
  $('#btn-reveal-copy').onclick = (e) => copyText(d.text, e.currentTarget);
  openDialog($('#dlg-text'));
  refresh();
}

/* ---------- Saisie ---------- */
const textarea = $('#text');

function autosize() {
  textarea.style.height = 'auto';
  textarea.style.height = `${textarea.scrollHeight}px`;
  textarea.style.overflowY = textarea.scrollHeight > textarea.clientHeight + 2 ? 'auto' : 'hidden';
  const has = !!textarea.value.trim();
  $('#btn-send').disabled = !has;
}

// Options des prochains envois. La durée est mémorisée ; usage unique ne vaut que pour l'envoi suivant.
const options = () => ({ ttl: $('#ttl').value, maxReads: $('#opt-once').checked ? 1 : 0 });

function renderOptions() {
  const o = options();
  $('#once-pill').classList.toggle('active', o.maxReads > 0);
  store.set('fc.ttl', o.ttl);
}

function resetReads() {
  if (!$('#opt-once').checked) return;
  $('#opt-once').checked = false;
  renderOptions();
}

const limitLabel = (n) => (n === 1 ? t('en usage unique') : t('limité à {n} téléchargements', { n }));

async function sendText(text, okMsg = t('Texte envoyé'), { undoable = false } = {}) {
  const opts = options();
  try {
    const created = await api('POST', 'api/texts', { text, ttl: opts.ttl, maxReads: opts.maxReads });
    resetReads();
    if (undoable && created?.id) {
      toast(opts.maxReads ? `${okMsg} ${limitLabel(opts.maxReads)}` : okMsg, t("Annuler l'envoi"), async () => {
        try { await api('DELETE', `api/items/${created.id}`); refresh(); toast(t('Envoi annulé')); } catch {}
      });
    } else {
      toast(opts.maxReads ? `${okMsg} ${limitLabel(opts.maxReads)}` : okMsg);
    }
    refresh();
    return true;
  } catch (err) {
    toast(err.message);
    return false;
  }
}

async function sendComposer() {
  const text = textarea.value;
  if (!text.trim()) return;
  $('#btn-send').disabled = true;
  if (await sendText(text)) textarea.value = '';
  autosize();
}

// Une capture collée s'appelle « image.png » partout : on lui donne un nom daté.
function stampName(type) {
  const d = new Date();
  const p = (n) => String(n).padStart(2, '0');
  const ext = (type.split('/')[1] || 'bin').replace('jpeg', 'jpg');
  return `capture-${d.getFullYear()}${p(d.getMonth() + 1)}${p(d.getDate())}-${p(d.getHours())}${p(d.getMinutes())}${p(d.getSeconds())}.${ext}`;
}

function renamePasted(files) {
  return files.map((f) => (!f.name || f.name === 'image.png') ? new File([f], stampName(f.type || 'image/png'), { type: f.type }) : f);
}

async function pasteFromClipboard() {
  try {
    if (navigator.clipboard?.read) {
      const files = [];
      let text = '';
      for (const ci of await navigator.clipboard.read()) {
        const img = ci.types.find((t2) => t2.startsWith('image/'));
        if (img) files.push(new File([await ci.getType(img)], stampName(img), { type: img }));
        else if (ci.types.includes('text/plain')) text += await (await ci.getType('text/plain')).text();
      }
      if (files.length) uploadFiles(files);
      if (text.trim()) await sendText(text);
      if (!files.length && !text.trim()) toast(t('Le presse-papier est vide.'));
    } else if (navigator.clipboard?.readText) {
      const text = await navigator.clipboard.readText();
      if (!text.trim()) toast(t('Le presse-papier est vide.'));
      else await sendText(text);
    } else {
      throw new Error();
    }
  } catch {
    toast(t('Accès au presse-papier refusé : collez dans la zone de texte.'));
  }
}

/* ---------- Temps réel ---------- */
let refreshTimer;
const soon = () => { clearTimeout(refreshTimer); refreshTimer = setTimeout(refresh, 120); };

function startEvents() {
  stopEvents();
  const es = new EventSource('api/events');
  state.es = es;
  es.addEventListener('changed', () => { soon(); checkPaired(); });
  es.addEventListener('revoked', () => loggedOut(t('Cet appareil a été déconnecté.')));
  es.onopen = soon; // rattrape ce qui a pu être manqué pendant une coupure
  es.onerror = () => {
    if (es.readyState !== EventSource.CLOSED) return; // EventSource se reconnecte tout seul
    stopEvents();
    setTimeout(async () => {
      try { await api('GET', 'api/me'); startEvents(); } catch (e) { if (e.status !== 401) setTimeout(startEvents, 10000); }
    }, 3000);
  };
}

function stopEvents() {
  state.es?.close();
  state.es = null;
}

/* ---------- Partage Android (Web Share Target) ---------- */
// Le service worker a reçu le partage et l'a rangé dans le cache « fc-share » (cf. sw.js).
async function receiveShare() {
  state.pendingShare = false;
  history.replaceState(null, '', location.pathname);
  if (!('caches' in window)) return;
  const cache = await caches.open('fc-share');
  const files = [];
  let text = '';
  for (const req of await cache.keys()) {
    const res = await cache.match(req);
    if (req.url.endsWith('/share/text')) {
      const d = await res.json();
      const parts = [d.title, d.text];
      if (d.url && !(d.text || '').includes(d.url)) parts.push(d.url);
      text = [...new Set(parts.filter(Boolean))].join('\n');
    } else {
      const blob = await res.blob();
      files.push(new File([blob], decodeURIComponent(res.headers.get('X-Name') || 'fichier'), { type: blob.type }));
    }
    await cache.delete(req);
  }
  if (text.trim()) await sendText(text, t('Partage reçu'));
  if (files.length) uploadFiles(files);
}

/* ---------- Thème (clair par défaut, sombre au choix ; posé avant affichage par theme.js) ---------- */
function renderTheme() {
  const dark = document.documentElement.dataset.theme === 'dark';
  const b = $('#btn-theme');
  b.innerHTML = icon(dark ? 'sun' : 'moon');
  b.title = dark ? t('Thème clair') : t('Thème sombre');
  b.setAttribute('aria-label', b.title);
  b.setAttribute('aria-pressed', String(dark));
  document.querySelector('meta[name="theme-color"]').content = dark ? '#2c2c2e' : '#ffffff';
  document.querySelector('meta[name="color-scheme"]').content = dark ? 'dark' : 'light';
}

function toggleTheme() {
  const dark = document.documentElement.dataset.theme !== 'dark';
  document.documentElement.dataset.theme = dark ? 'dark' : 'light';
  store.set('fc.theme', dark ? 'dark' : 'light');
  renderTheme();
}

/* ---------- Événements ---------- */
function bind() {
  for (const node of document.querySelectorAll('[data-icon]')) node.insertAdjacentHTML('afterbegin', icon(node.dataset.icon));
  for (const b of document.querySelectorAll('[data-show]')) b.addEventListener('click', () => showForm(b.dataset.show));
  for (const b of document.querySelectorAll('[data-close]')) b.addEventListener('click', () => b.closest('dialog').close());
  for (const b of document.querySelectorAll('[data-reveal]')) {
    b.addEventListener('click', () => {
      const input = b.previousElementSibling;
      const show = input.type === 'password';
      input.type = show ? 'text' : 'password';
      b.textContent = show ? t('Masquer') : t('Afficher');
    });
  }

  bindAuthForm($('#login-form'), 'api/login', ['space', 'password']);
  bindAuthForm($('#signup-form'), 'api/spaces', ['firstName', 'lastName', 'email', 'password', 'invite']);
  for (const inp of document.querySelectorAll('input[name="firstName"]')) {
    inp.addEventListener('blur', () => { if (inp.value) inp.value = formatFirstCase(inp.value); });
  }
  for (const inp of document.querySelectorAll('input[name="lastName"]')) {
    inp.addEventListener('blur', () => { if (inp.value) inp.value = formatLastCase(inp.value); });
  }

  textarea.placeholder = coarse || window.innerWidth <= 640 ? t('Écrivez ou collez…') : t('Écrivez, collez ou déposez un fichier…');
  textarea.addEventListener('input', autosize);
  textarea.addEventListener('keydown', (e) => {
    if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) { e.preventDefault(); sendComposer(); }
  });
  $('#btn-send').addEventListener('click', sendComposer);
  $('#btn-attach').addEventListener('click', () => $('#file-input').click());
  $('#file-input').addEventListener('change', (e) => { uploadFiles([...e.target.files]); e.target.value = ''; });
  const folderInput = $('#folder-input');
  $('#btn-folder').hidden = !('webkitdirectory' in folderInput);
  $('#btn-folder').addEventListener('click', () => folderInput.click());
  folderInput.addEventListener('change', async (e) => {
    const files = [...e.target.files];
    e.target.value = '';
    if (!files.length) return;
    const zip = await zipFolderFiles(files);
    if (zip) uploadFiles([zip]);
  });
  $('#btn-paste').addEventListener('click', pasteFromClipboard);
  $('#ttl').addEventListener('change', renderOptions);
  $('#opt-once').addEventListener('change', renderOptions);

  // Recherche, filtre type, tri et sélection multiple
  $('#search-input').addEventListener('input', (e) => {
    state.query = e.target.value.trim().toLowerCase();
    renderItems(state.items);
  });
  for (const b of document.querySelectorAll('#filter-pills .pill')) {
    b.addEventListener('click', () => {
      state.filter = b.dataset.filter;
      for (const p of document.querySelectorAll('#filter-pills .pill')) p.classList.toggle('active', p === b);
      renderItems(state.items);
    });
  }
  $('#sort-select').addEventListener('change', (e) => {
    state.sort = e.target.value;
    store.set('fc.sort', state.sort);
    renderItems(state.items);
  });
  $('#btn-select').addEventListener('click', () => {
    state.selecting = !state.selecting;
    if (!state.selecting) state.selected.clear();
    renderItems(state.items);
  });
  $('#btn-sel-all').addEventListener('click', () => {
    const vis = visibleItems().filter((i) => !i.dropToken);
    const allSelected = vis.length > 0 && vis.every((i) => state.selected.has(i.id));
    if (allSelected) {
      for (const i of vis) state.selected.delete(i.id);
      if (!coarse && state.selected.size === 0) state.selecting = false;
    } else {
      for (const i of vis) state.selected.add(i.id);
      state.selecting = true;
    }
    renderItems(state.items);
  });
  $('#btn-sel-cancel').addEventListener('click', () => {
    state.selected.clear();
    state.selecting = false;
    renderItems(state.items);
  });
  $('#btn-sel-share').addEventListener('click', () => {
    const ids = [...state.selected];
    if (ids.length >= 2) openShare(null, ids);
  });
  $('#btn-sel-zip').addEventListener('click', () => {
    const selFiles = state.items.filter((i) => state.selected.has(i.id) && i.kind === 'file' && !i.maxReads);
    if (!selFiles.length) return;
    const size = selFiles.reduce((s, i) => s + i.size, 0);
    const url = `api/zip?ids=${encodeURIComponent(selFiles.map((i) => i.id).join(','))}`;
    const name = `hop-selection-${selFiles.length}.zip`;
    if (size > DL_MEMORY) {
      const a = el('a'); a.href = url; a.download = name; a.click();
      dlRow(name, size).done(t('Confié au navigateur'), whereSaved);
    } else {
      downloadFile({ name, size }, url);
    }
  });
  $('#btn-sel-del').addEventListener('click', async (e) => {
    const ids = [...state.selected];
    if (!ids.length || !armed(e.currentTarget, t('Supprimer ({n}) ?', { n: ids.length }))) return;
    try {
      await api('POST', 'api/items/delete', { ids });
      state.selected.clear();
      state.selecting = false;
      refresh();
      toast(t('Éléments supprimés'));
    } catch (err) { toast(err.message); }
  });

  // Édition / renommage
  $('#edit-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    if (!editItem) return;
    const errEl = $('#edit-error');
    errEl.hidden = true;
    const patch = {};
    if (editItem.kind === 'file') {
      let raw = $('#edit-name').value.trim();
      if (!raw) {
        errEl.textContent = t('Le nom du fichier ne peut pas être vide.');
        errEl.hidden = false;
        return;
      }
      if (editExt && !raw.toLowerCase().endsWith(editExt.toLowerCase())) raw += editExt;
      patch.name = raw;
    } else {
      patch.name = $('#edit-name').value;
    }
    if (!$('#edit-text-field').hidden) patch.text = $('#edit-text').value;
    try {
      await api('PATCH', `api/items/${editItem.id}`, patch);
      $('#dlg-edit').close();
      refresh();
      toast(t('Enregistré'));
    } catch (err) {
      errEl.textContent = err.message;
      errEl.hidden = false;
    }
  });

  // Appairage inversé (PC non connecté ← téléphone connecté)
  $('#btn-login-qr').addEventListener('click', startLoginQR);
  $('#btn-login-qr-new').addEventListener('click', startLoginQR);
  $('#btn-login-qr-cancel').addEventListener('click', stopLoginQR);
  $('#btn-approve-ok').addEventListener('click', async () => {
    const id = state.approve;
    state.approve = '';
    try {
      await api('POST', 'api/pair/approve', { id });
      $('#dlg-approve').close();
      toast(t('Appareil connecté'));
    } catch (err) {
      $('#dlg-approve').close();
      toast(err.message);
    }
  });

  setOnLoggedOut(loggedOut);
  initTransfer({ onRefresh: refresh, onLoggedOut: loggedOut, getOptions: options, resetReads });
  bindAccountDialog({ onLoggedOut: loggedOut, onEnter: enter });
  bindDropsPanel({ onRenderItems: () => renderItems(state.items) });
  bindSharesPanel({
    onRefresh: refresh,
    startBatchSelection: () => {
      switchMainView('hop');
      if (state.items.filter((i) => !i.dropToken).length < 2) {
        toast(t('Ajoutez au moins 2 éléments dans « Mon hop » pour créer un lot'));
        return;
      }
      state.selecting = true;
      state.selected.clear();
      renderItems(state.items);
      toast(t('Sélectionnez au moins 2 éléments puis cliquez sur « Créer un lot »'));
    },
  });
  bindShareDialog({ onRefresh: refresh });
  bindViewer();
  document.addEventListener('click', () => closeItemMenus());
  renderTheme();
  $('#btn-theme').addEventListener('click', toggleTheme);
  for (const b of document.querySelectorAll('.main-tab')) {
    b.addEventListener('click', () => switchMainView(b.dataset.view));
  }
  // Navigation clavier dans les onglets (flèches, Home/End) + roving tabindex.
  const mainTabs = document.querySelector('.main-tabs');
  arrowTabKeys(mainTabs);
  syncTabIndex(mainTabs);
  syncPinnedCollapsed();
  $('#btn-pinned-toggle').addEventListener('click', () => {
    pinnedCollapsed = !pinnedCollapsed;
    store.set('fc.pinned.collapsed', pinnedCollapsed ? '1' : '0');
    syncPinnedCollapsed();
  });
  $('#btn-zip').addEventListener('click', downloadAll);
  $('#btn-clear').addEventListener('click', async (e) => {
    if (!armed(e.currentTarget, t('Tout supprimer ?'))) return;
    try { await api('DELETE', 'api/items'); refresh(); toast(t('Espace vidé')); } catch (err) { toast(err.message); }
  });

  // Retour de réseau : on efface l'indicateur et on rafraîchit sans attendre le prochain événement.
  window.addEventListener('online', () => { setOffline(false); soon(); });

  // Coller : Maj+Ctrl+V colle dans le compositeur sans envoyer ; sinon envoi direct avec toast « Annuler ».
  let shiftDown = false;
  document.addEventListener('keydown', (e) => { if (e.key === 'Shift') shiftDown = true; });
  document.addEventListener('keyup', (e) => { if (e.key === 'Shift') shiftDown = false; });
  document.addEventListener('paste', (e) => {
    if ($('#app').hidden || !e.clipboardData || document.querySelector('dialog[open]')) return;
    const files = [...e.clipboardData.files];
    if (files.length) { e.preventDefault(); uploadFiles(renamePasted(files)); return; }
    if (e.target.closest?.('input, textarea, select, [contenteditable]')) return;
    const text = e.clipboardData.getData('text/plain');
    if (text.trim()) {
      e.preventDefault();
      if (shiftDown) {
        textarea.value = text;
        autosize();
        textarea.focus();
      } else {
        sendText(text, t('Texte envoyé'), { undoable: true });
      }
    }
  });

  const drop = $('#drop');
  const hasFiles = (e) => [...(e.dataTransfer?.types || [])].includes('Files');
  let depth = 0;
  window.addEventListener('dragenter', (e) => {
    if (!hasFiles(e) || $('#app').hidden) return;
    e.preventDefault();
    depth++;
    drop.hidden = false;
  });
  window.addEventListener('dragover', (e) => { if (hasFiles(e)) e.preventDefault(); });
  window.addEventListener('dragleave', (e) => {
    if (!hasFiles(e)) return;
    depth = Math.max(0, depth - 1);
    if (!depth) drop.hidden = true;
  });
  window.addEventListener('drop', async (e) => {
    if (!hasFiles(e)) return;
    e.preventDefault();
    depth = 0;
    drop.hidden = true;
    if ($('#app').hidden) return;
    const files = await collectDroppedFiles(e.dataTransfer);
    if (files.length) uploadFiles(files);
  });

  // Fermer l'onglet pendant un envoi le couperait : le navigateur demande confirmation.
  window.addEventListener('beforeunload', (e) => {
    if (hasActiveUploads()) e.preventDefault();
  });
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'visible' && state.me) { soon(); if (!state.es) startEvents(); }
  });
  setInterval(updateTimes, 30000);
}

async function boot() {
  bind();
  initLangSelectors();
  if ('serviceWorker' in navigator) navigator.serviceWorker.register('sw.js').catch(() => {});
  const q = new URLSearchParams(location.search);
  state.pendingShare = q.has('share');
  state.invite = q.get('invite') || '';
  state.approve = q.get('approve') || '';
  const paired = q.has('paired');
  if (q.has('invite') || q.has('paired') || q.has('pair') || q.has('approve')) history.replaceState(null, '', location.pathname);
  if (q.get('pair') === 'expired') toast(t("Ce lien d'appairage a expiré ou a déjà servi."));
  try {
    await enter();
    if (paired) toast(t('Cet appareil est connecté à l’espace « {space} ».', { space: state.me.space }));
  } catch (err) {
    showAuth();
    if (err.status !== 401) toast(err.message);
  }
}

/* ---------- Appairage inversé (PC ← téléphone) ---------- */
const loginQR = { timer: null, poll: null };

async function startLoginQR() {
  stopLoginQR();
  let d;
  try { d = await api('POST', 'api/pair/request'); } catch (err) { toast(err.message); return; }
  $('#btn-login-qr').hidden = true;
  $('#login-qr-panel').hidden = false;
  $('#btn-login-qr-new').hidden = true;
  const qr = $('#login-qr');
  qr.innerHTML = d.svg;
  qr.classList.remove('expired');
  const meta = $('#login-qr-meta');
  const tick = () => {
    const s = Math.round(d.expiresAt - now());
    if (s <= 0) {
      clearInterval(loginQR.timer);
      clearInterval(loginQR.poll);
      qr.classList.add('expired');
      meta.textContent = t('Code expiré.');
      $('#btn-login-qr-new').hidden = false;
      return;
    }
    meta.textContent = t('Scannez avec un appareil connecté · {min} min {sec} s', { min: Math.floor(s / 60), sec: String(s % 60).padStart(2, '0') });
  };
  tick();
  loginQR.timer = setInterval(tick, 1000);
  loginQR.poll = setInterval(async () => {
    try {
      const r = await api('POST', 'api/pair/claim', { id: d.id, secret: d.secret });
      if (r.ok) {
        stopLoginQR();
        await enter();
        toast(t('Connecté à l\'espace « {space} ».', { space: state.me.space }));
      }
    } catch { stopLoginQR(); }
  }, 2000);
}

function stopLoginQR() {
  clearInterval(loginQR.timer);
  clearInterval(loginQR.poll);
  $('#login-qr-panel').hidden = true;
  $('#btn-login-qr').hidden = false;
}

function promptApprove() {
  $('#approve-space').textContent = state.me.space;
  openDialog($('#dlg-approve'));
}


boot();
