// Onglet « Les dépôts » : gestion des boîtes de dépôt (/d/) et affichage groupé par contributeur.
import { icon } from './icons.js';
import { $, store, el, fmtSize, fmtLeft, plural } from './fmt.js';
import { t } from './i18n.js';
import { state, api, toast, armed, copyText, iconButton, primaryOnTouch } from './ui.js';

const collapsedDropGroups = new Set();
let onRenderItems = () => {};

export function renderDropGroups(container, arr, renderItem) {
  if (!arr.length) {
    container.replaceChildren(el('p', 'empty-drops', t('Aucun élément reçu dans cette boîte.')));
    return;
  }
  const groups = [];
  const byKey = new Map();
  for (const it of arr) {
    const author = (it.dropAuthor || '').trim();
    const note = (it.dropNote || '').trim();
    const gk = `${state.selectedDrop}\0${author}\0${note}`;
    let g = byKey.get(gk);
    if (!g) {
      g = { key: gk, author, note, items: [] };
      byKey.set(gk, g);
      groups.push(g);
    }
    g.items.push(it);
  }
  container.replaceChildren(...groups.map((g, idx) => {
    const collapsed = collapsedDropGroups.has(g.key);
    const wrap = el('div', `drop-batch${collapsed ? ' collapsed' : ''}`);
    const body = el('div', 'drop-batch-body');
    body.hidden = collapsed;

    const head = el('button', `drop-pub-head tone-${idx % 6}`);
    head.type = 'button';
    head.setAttribute('aria-expanded', String(!collapsed));
    const top = el('span', 'drop-pub-top');
    const who = el('span', 'drop-pub-author');
    who.textContent = g.author || t('Anonyme');
    top.append(who, el('span', 'badge drop-pub-count', plural(g.items.length, 'élément')));
    head.append(top);
    head.insertAdjacentHTML('beforeend', icon('chevron', 'drop-pub-chev'));
    head.addEventListener('click', () => {
      const closed = !body.hidden;
      body.hidden = closed;
      wrap.classList.toggle('collapsed', closed);
      head.setAttribute('aria-expanded', String(!closed));
      if (closed) collapsedDropGroups.add(g.key);
      else collapsedDropGroups.delete(g.key);
    });
    wrap.append(head);

    if (g.note) {
      const noteBox = el('div', 'drop-pub-note-box');
      const note = el('p', 'drop-pub-note');
      note.textContent = `« ${g.note} »`;
      noteBox.append(note);
      body.append(noteBox);
    }
    const list = el('div', 'items');
    list.append(...g.items.map((it) => renderItem(it)));
    body.append(list);
    wrap.append(body);
    return wrap;
  }));
}

export async function loadDrops() {
  let d;
  try { d = await api('GET', 'api/drops'); } catch { return; }
  state.drops = d.drops || [];
  const badge = $('#tab-drops-count');
  badge.textContent = String(state.drops.length);
  badge.hidden = state.drops.length === 0;
  if (state.selectedDrop && !state.drops.some((x) => x.token === state.selectedDrop)) state.selectedDrop = '';
  $('#drops-empty').hidden = state.drops.length > 0;
  $('#drops').replaceChildren(...state.drops.map((dr) => {
    const li = el('li', state.selectedDrop === dr.token ? 'selected' : '');
    const count = state.items.filter((i) => i.dropToken === dr.token).length;
    const b = el('div', 'dev-body');
    const n = el('div', 'dev-name');
    n.textContent = dr.label;
    if (count) n.append(' ', el('span', 'badge', `${count}`));
    if (dr.protected) n.append(' ', el('span', 'badge', t('Mot de passe')));
    const m = el('div', 'dev-meta');
    const parts = [`${fmtSize(dr.usedBytes)} / ${fmtSize(dr.maxBytes)}`, dr.expiresAt ? fmtLeft(dr.expiresAt) : t('sans limite')];
    m.textContent = parts.join(' · ');
    b.append(n, m);
    li.append(el('div', 'item-ic', icon('inbox')), b);
    li.addEventListener('click', () => {
      state.selectedDrop = state.selectedDrop === dr.token ? '' : dr.token;
      loadDrops();
      onRenderItems();
    });
    li.append(iconButton('copy', t('Copier le lien de dépôt'), (e) => {
      e.stopPropagation();
      copyText(dr.url, e.currentTarget);
    }));
    li.append(iconButton('trash', t('Supprimer cette boîte de dépôt'), async (e) => {
      e.stopPropagation();
      if (!armed(e.currentTarget, t('Supprimer ?'))) return;
      try {
        await api('DELETE', `api/drops/${dr.token}`);
        if (state.selectedDrop === dr.token) state.selectedDrop = '';
        await loadDrops();
        onRenderItems();
        toast(t('Boîte supprimée'));
      } catch (err) { toast(err.message); }
    }, 'danger'));
    return li;
  }));
}

async function createDrop(e) {
  const btn = e.currentTarget;
  btn.disabled = true;
  const notifyEmail = state.me.mail && $('#drop-notify-on').checked ? $('#drop-notify').value.trim() : '';
  if (notifyEmail) store.set('fc.share.notify', notifyEmail);
  const body = {
    label: $('#drop-label').value.trim() || t('Dépôt'),
    ttl: $('#drop-ttl').value,
    maxMB: +$('#drop-max').value,
    password: $('#drop-pass-in').value,
    notifyEmail,
  };
  let d;
  try { d = await api('POST', 'api/drops', body); } catch (err) { toast(err.message); return; } finally { btn.disabled = false; }
  $('#drop-label').value = '';
  $('#drop-pass-in').value = '';
  const url = d.drop.url;
  $('#drop-url').value = url;
  $('#drop-qr').innerHTML = d.svg;
  $('#drop-qr').hidden = true;
  $('#btn-drop-qr').textContent = t('Afficher le QR code');
  const copy = $('#btn-drop-copy');
  copy.onclick = (ev) => copyText(url, ev.currentTarget, t('Lien copié'));
  const native = $('#btn-drop-share');
  native.hidden = !navigator.share;
  native.onclick = () => navigator.share({ title: d.drop.label, url }).catch(() => {});
  primaryOnTouch(copy, native);
  $('#drop-result').hidden = false;
  // Pas de copie automatique : le presse-papier n'est touché que par un clic sur « Copier ».
  loadDrops();
}

export function bindDropsPanel(hooks) {
  onRenderItems = hooks.onRenderItems;
  $('#btn-drop-toggle').addEventListener('click', () => {
    $('#drop-form').hidden = false;
    $('#btn-drop-toggle').hidden = true;
    $('#drop-label').focus();
  });
  $('#btn-drop-cancel').addEventListener('click', () => {
    $('#drop-form').hidden = true;
    $('#btn-drop-toggle').hidden = false;
  });
  $('#btn-drop-create').addEventListener('click', async (e) => {
    await createDrop(e);
    if (!$('#drop-result').hidden) {
      $('#drop-form').hidden = true;
      $('#btn-drop-toggle').hidden = false;
    }
  });
  $('#drop-url').addEventListener('focus', (e) => e.target.select());
  $('#btn-drop-qr').addEventListener('click', (e) => {
    const qr = $('#drop-qr');
    qr.hidden = !qr.hidden;
    e.currentTarget.textContent = qr.hidden ? t('Afficher le QR code') : t('Masquer le QR code');
  });
  $('#drop-notify-on').addEventListener('change', (e) => {
    const inp = $('#drop-notify');
    inp.hidden = !e.target.checked;
    if (e.target.checked && !inp.value) inp.focus();
  });
}
