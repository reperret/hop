// Page publique d'une boîte de dépôt (/d/<token>).
// Module ES natif : i18n FR/EN, icônes et formats partagés avec le reste de l'interface.
import { applyI18n, initLangSelectors, t, tError } from './i18n.js';
import { fmtSize, fileExt, avatarClass, plural } from './fmt.js';
import { icon } from './icons.js';
import { armed, arrowTabKeys, syncTabIndex, saveBlob } from './ui.js';

applyI18n();
initLangSelectors();

const card = document.querySelector('[data-drop]');
if (card) {
  const token = card.dataset.drop;
  const base = card.dataset.base || '';
  const maxBytes = Number(card.dataset.max || 0);
  let leftBytes = Number(card.dataset.left || 0);
  const quotaText = document.getElementById('drop-quota-text');
  const quotaBar = document.getElementById('drop-quota-bar');
  const passEl = document.getElementById('drop-pass');
  const authorEl = document.getElementById('drop-author');
  const noteEl = document.getElementById('drop-note');
  const errEl = document.getElementById('drop-err');

  function updateQuota() {
    if (!maxBytes) return;
    const used = Math.max(0, maxBytes - leftBytes);
    const pct = Math.min(100, Math.round((used / maxBytes) * 100));
    if (quotaBar) quotaBar.style.setProperty('--p', `${pct}%`);
    if (quotaText) quotaText.textContent = t('{left} disponibles sur {max}', { left: fmtSize(Math.max(0, leftBytes)), max: fmtSize(maxBytes) });
  }
  updateQuota();

  function makeMedia(file, isText) {
    if (!isText && file && /^image\//i.test(file.type || '')) {
      const url = URL.createObjectURL(file);
      const a = document.createElement('a');
      a.className = 'drop-thumb';
      a.href = url;
      a.target = '_blank';
      a.rel = 'noopener';
      a.title = t('Ouvrir en taille réelle');
      const img = document.createElement('img');
      img.src = url;
      img.alt = file.name;
      a.append(img);
      return a;
    }
    const ext = isText ? 'TXT' : fileExt(file?.name);
    const div = document.createElement('div');
    div.className = `drop-avatar ${avatarClass(ext)}`;
    div.textContent = ext.slice(0, 4);
    return div;
  }
  if (authorEl) {
    try { authorEl.value = localStorage.getItem('hop.drop.author') || ''; } catch {}
    authorEl.addEventListener('input', () => { try { localStorage.setItem('hop.drop.author', authorEl.value); } catch {} });
  }
  const okEl = document.getElementById('drop-ok');
  const uploadsEl = document.getElementById('drop-uploads');
  const fileInput = document.getElementById('drop-file');
  const pickBtn = document.getElementById('drop-pick');
  const zone = document.getElementById('drop-zone');
  const textArea = document.getElementById('drop-text');
  const textBtn = document.getElementById('drop-send-text');
  const textForm = document.getElementById('drop-text-form');
  const filesPanel = document.getElementById('drop-panel-files');
  const modeTabs = document.querySelector('.drop-mode-pills');
  for (const tab of document.querySelectorAll('[data-drop-tab]')) {
    tab.addEventListener('click', () => {
      const mode = tab.dataset.dropTab;
      for (const t2 of document.querySelectorAll('[data-drop-tab]')) {
        const on = t2.dataset.dropTab === mode;
        t2.classList.toggle('active', on);
        t2.setAttribute('aria-selected', String(on));
      }
      syncTabIndex(modeTabs);
      if (filesPanel) filesPanel.hidden = mode !== 'files';
      if (textForm) textForm.hidden = mode !== 'text';
      if (mode === 'text' && textArea) textArea.focus();
    });
  }
  arrowTabKeys(modeTabs);
  syncTabIndex(modeTabs);

  const showErr = (m) => { errEl.textContent = m; errEl.hidden = !m; };
  const showOk = (m) => { okEl.textContent = m; okEl.hidden = !m; };
  const getPass = () => (passEl ? passEl.value : '');
  const getAuthor = () => (authorEl ? authorEl.value.trim() : '');
  const getNote = () => (noteEl ? noteEl.value.trim() : '');

  async function req(method, path, body) {
    const hdr = {};
    if (getPass()) hdr['X-Drop-Pass'] = getPass();
    const opts = { method, headers: hdr };
    if (body !== undefined) {
      hdr['Content-Type'] = 'application/json';
      opts.body = JSON.stringify(body);
    }
    const res = await fetch(`${base}/d/${token}${path}`, opts);
    let data = null;
    try { data = await res.json(); } catch {}
    // Erreur traduite par son code quand le dictionnaire la connaît, sinon message serveur.
    if (!res.ok) throw new Error(tError(data?.error, data?.message) || t('Erreur {status}', { status: res.status }));
    return data;
  }

  function attachDelete(target, row, id, sizeBytes) {
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'icon-btn danger drop-del';
    btn.title = t('Supprimer');
    btn.setAttribute('aria-label', t('Supprimer'));
    btn.innerHTML = icon('trash');
    btn.addEventListener('click', async () => {
      if (!armed(btn, t('Confirmer ?'))) return;
      btn.disabled = true;
      try {
        await req('DELETE', `/items/${id}`);
        row.remove();
        if (sizeBytes) { leftBytes = Math.min(maxBytes, leftBytes + sizeBytes); updateQuota(); }
        showOk(t('Élément supprimé.'));
        loadExisting();
      } catch (err) {
        btn.disabled = false;
        showErr(err.message);
      }
    });
    target.append(btn);
  }

  textArea.addEventListener('input', () => { textBtn.disabled = !textArea.value.trim(); });
  textForm.addEventListener('submit', async (e) => {
    e.preventDefault();
    showErr('');
    const text = textArea.value;
    if (!text.trim()) return;
    textBtn.disabled = true;
    try {
      await req('POST', '/text', { text, author: getAuthor(), note: getNote(), password: getPass() });
      textArea.value = '';
      if (noteEl) noteEl.value = '';
      showOk(t('Texte déposé.'));
      await loadExisting();
    } catch (err) {
      showErr(err.message);
    } finally {
      textBtn.disabled = !textArea.value.trim();
    }
  });

  async function uploadFile(file) {
    showErr('');
    const row = document.createElement('div');
    row.className = 'drop-item';
    const inner = document.createElement('div');
    inner.className = 'drop-item-row';
    inner.append(makeMedia(file, false));
    const info = document.createElement('div');
    info.className = 'drop-item-info';
    const title = document.createElement('div');
    title.className = 'drop-item-name';
    title.textContent = file.name;
    const meta = document.createElement('div');
    meta.className = 'drop-item-meta';
    const stat = document.createElement('span');
    stat.textContent = `${fmtSize(file.size)} · ${t('Préparation…')}`;
    meta.append(stat);
    info.append(title, meta);
    const loader = document.createElement('span');
    loader.className = 'hop-loader';
    loader.innerHTML = `<img src="${base}/assets/icons/logo.svg" alt="" aria-hidden="true">`;
    inner.append(info, loader);
    const bar = document.createElement('div');
    bar.className = 'up-bar';
    bar.innerHTML = '<i></i>';
    row.append(inner, bar);
    uploadsEl.prepend(row);
    try {
      const up = await req('POST', '/uploads', {
        name: file.name, size: file.size, mime: file.type, author: getAuthor(), note: getNote(), password: getPass(),
      });
      const cs = up.chunkSize;
      let done = 0;
      for (let i = 0; i < up.chunks; i++) {
        const blob = file.slice(i * cs, Math.min(file.size, (i + 1) * cs));
        const hdr = { 'Content-Type': 'application/octet-stream' };
        if (getPass()) hdr['X-Drop-Pass'] = getPass();
        const res = await fetch(`${base}/d/${token}/uploads/${up.id}/${i}`, { method: 'PUT', headers: hdr, body: blob });
        if (!res.ok) {
          let m = t('Erreur {status}', { status: res.status });
          try { m = (await res.json()).message || m; } catch {}
          throw new Error(m);
        }
        done += blob.size;
        const pct = Math.floor((done / file.size) * 100);
        bar.style.setProperty('--p', `${pct}%`);
        stat.textContent = `${fmtSize(file.size)} · ${pct} %`;
      }
      await req('POST', `/uploads/${up.id}/complete`);
      row.remove();
      showOk(t('{name} déposé.', { name: file.name }));
      await loadExisting();
    } catch (err) {
      loader.remove();
      row.classList.add('err');
      stat.textContent = err.message;
      showErr(err.message);
    }
  }

  pickBtn.addEventListener('click', () => fileInput.click());
  fileInput.addEventListener('change', async () => {
    for (const f of [...fileInput.files]) await uploadFile(f);
    fileInput.value = '';
  });
  zone.addEventListener('dragover', (e) => { e.preventDefault(); zone.classList.add('over'); });
  zone.addEventListener('dragleave', () => zone.classList.remove('over'));
  zone.addEventListener('drop', async (e) => {
    e.preventDefault();
    zone.classList.remove('over');
    for (const f of [...(e.dataTransfer?.files || [])]) await uploadFile(f);
  });

  function makeSavedMedia(it) {
    if (it.image) {
      const previewUrl = `${base}/d/${token}/items/${it.id}/preview`;
      const a = document.createElement('a');
      a.className = 'drop-thumb';
      a.target = '_blank';
      a.rel = 'noopener';
      a.title = t('Ouvrir en taille réelle');
      const img = document.createElement('img');
      img.loading = 'lazy';
      img.alt = it.name || t('Image');
      if (getPass()) {
        fetch(`${previewUrl}?thumb=1`, { headers: { 'X-Drop-Pass': getPass() } })
          .then((r) => (r.ok ? r.blob() : null))
          .then((b) => {
            if (!b) return;
            img.src = URL.createObjectURL(b);
          }).catch(() => {});
        a.href = '#';
        a.addEventListener('click', (e) => {
          e.preventDefault();
          openDropFile(it);
        });
      } else {
        img.src = `${previewUrl}?thumb=1`;
        a.href = previewUrl;
      }
      a.append(img);
      return a;
    }
    const ext = it.kind === 'text' ? 'TXT' : fileExt(it.name);
    const div = document.createElement('div');
    div.className = `drop-avatar ${avatarClass(ext)}`;
    div.textContent = ext.slice(0, 4);
    return div;
  }

  async function downloadDropFile(it) {
    const url = `${base}/d/${token}/items/${it.id}/raw`;
    if (!getPass()) {
      const a = document.createElement('a');
      a.href = url;
      a.download = it.name || 'fichier';
      a.click();
      return;
    }
    try {
      const res = await fetch(url, { headers: { 'X-Drop-Pass': getPass() } });
      if (!res.ok) throw new Error(t('Erreur {status}', { status: res.status }));
      const b = await res.blob();
      saveBlob(b, it.name || 'fichier', 30000);
    } catch (err) { showErr(err.message); }
  }

  async function openDropFile(it) {
    const url = `${base}/d/${token}/items/${it.id}/preview`;
    if (!getPass()) { window.open(url, '_blank', 'noopener'); return; }
    try {
      const res = await fetch(url, { headers: { 'X-Drop-Pass': getPass() } });
      if (!res.ok) throw new Error(t('Erreur {status}', { status: res.status }));
      const b = await res.blob();
      const u = URL.createObjectURL(b);
      window.open(u, '_blank', 'noopener');
    } catch (err) { showErr(err.message); }
  }

  function renderSavedRow(it) {
    const row = document.createElement('div');
    row.className = 'drop-item';
    const inner = document.createElement('div');
    inner.className = 'drop-item-row';
    inner.append(makeSavedMedia(it));
    const info = document.createElement('div');
    info.className = 'drop-item-info';
    if (it.kind === 'text') {
      const txt = document.createElement('p');
      txt.className = 'drop-pub-text';
      txt.textContent = it.text || '';
      info.append(txt);
    } else {
      const title = document.createElement('div');
      title.className = 'drop-item-name';
      title.textContent = it.name;
      const meta = document.createElement('div');
      meta.className = 'drop-item-meta';
      const sizeSpan = document.createElement('span');
      sizeSpan.textContent = fmtSize(it.size || 0);
      meta.append(sizeSpan);
      info.append(title, meta);
    }
    const acts = document.createElement('div');
    acts.className = 'drop-item-acts';
    if (it.kind === 'text') {
      const cp = document.createElement('button');
      cp.type = 'button';
      cp.className = 'btn btn-ghost btn-sm';
      cp.innerHTML = `${icon('copy')}<span>${t('Copier')}</span>`;
      cp.addEventListener('click', async () => {
        try {
          await navigator.clipboard.writeText(it.text || '');
          cp.innerHTML = `${icon('copy')}<span>${t('Copié')}</span>`;
          setTimeout(() => { cp.innerHTML = `${icon('copy')}<span>${t('Copier')}</span>`; }, 1500);
        } catch {}
      });
      acts.append(cp);
    } else {
      if (it.previewable || it.image) {
        const openBtn = document.createElement('button');
        openBtn.type = 'button';
        openBtn.className = 'icon-btn';
        openBtn.title = t('Ouvrir');
        openBtn.setAttribute('aria-label', t('Ouvrir'));
        openBtn.innerHTML = icon('zoom');
        openBtn.addEventListener('click', () => openDropFile(it));
        acts.append(openBtn);
      }
      const dl = document.createElement('button');
      dl.type = 'button';
      dl.className = 'icon-btn';
      dl.title = t('Télécharger');
      dl.setAttribute('aria-label', t('Télécharger'));
      dl.innerHTML = icon('download');
      dl.addEventListener('click', () => downloadDropFile(it));
      acts.append(dl);
    }
    attachDelete(acts, row, it.id, it.size);
    inner.append(info, acts);
    row.append(inner);
    return row;
  }

  const collapsedGroups = new Set();

  async function loadExisting() {
    if (passEl && !getPass()) return;
    try {
      const d = await req('GET', '/items');
      if (typeof d.leftBytes === 'number') { leftBytes = d.leftBytes; updateQuota(); }
      const list = d.items || [];
      uploadsEl.innerHTML = '';
      if (!list.length) return;

      const groups = [];
      const byKey = new Map();
      for (const it of list) {
        const author = (it.author || '').trim();
        const note = (it.note || '').trim();
        const gk = `${author}\0${note}`;
        let g = byKey.get(gk);
        if (!g) { g = { key: gk, author, note, items: [] }; byKey.set(gk, g); groups.push(g); }
        g.items.push(it);
      }
      groups.forEach((g, idx) => {
        const wrap = document.createElement('div');
        wrap.className = `drop-pub-group${collapsedGroups.has(g.key) ? ' collapsed' : ''}`;
        const body = document.createElement('div');
        body.className = 'drop-pub-body';
        body.hidden = collapsedGroups.has(g.key);

        const head = document.createElement('button');
        head.type = 'button';
        head.className = `drop-pub-head tone-${idx % 6}`;
        head.setAttribute('aria-expanded', String(!body.hidden));
        const top = document.createElement('span');
        top.className = 'drop-pub-top';
        const who = document.createElement('span');
        who.className = 'drop-pub-author';
        who.textContent = g.author || t('Anonyme');
        const cnt = document.createElement('span');
        cnt.className = 'badge drop-pub-count';
        cnt.textContent = plural(g.items.length, 'élément');
        top.append(who, cnt);
        head.append(top);
        head.insertAdjacentHTML('beforeend', icon('chevron', 'drop-pub-chev'));
        head.addEventListener('click', () => {
          const closed = !body.hidden;
          body.hidden = closed;
          wrap.classList.toggle('collapsed', closed);
          head.setAttribute('aria-expanded', String(!closed));
          if (closed) collapsedGroups.add(g.key);
          else collapsedGroups.delete(g.key);
        });
        wrap.append(head);

        if (g.note) {
          const noteBox = document.createElement('div');
          noteBox.className = 'drop-pub-note-box';
          const p = document.createElement('p');
          p.className = 'drop-pub-note';
          p.textContent = `« ${g.note} »`;
          noteBox.append(p);
          body.append(noteBox);
        }
        const itemsBox = document.createElement('div');
        itemsBox.className = 'drop-pub-list';
        for (const it of g.items) itemsBox.append(renderSavedRow(it));
        body.append(itemsBox);
        wrap.append(body);
        uploadsEl.append(wrap);
      });
    } catch {
      // mot de passe pas encore saisi ou erroné
    }
  }

  if (passEl) passEl.addEventListener('change', loadExisting);
  else loadExisting();
}
