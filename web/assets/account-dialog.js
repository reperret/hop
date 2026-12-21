// Modale « Mon compte » : profil, avatar, appareils/appairage, invitations, API, admin et à propos.
import { icon } from './icons.js';
import { $, el, fmtSize, fmtAgo, fmtLeft, fmtDate, now, plural } from './fmt.js';
import { t } from './i18n.js';
import {
  state, api, toast, armed, copyText, openDialog, iconButton, formError,
  primaryOnTouch, formatFirstCase, formatLastCase, userInitials,
  arrowTabKeys, syncTabIndex,
} from './ui.js';

let avatarBust = 0;
let onLoggedOut = () => {};
let onEnter = () => {};

export function renderIdentity() {
  if (!state.me) return;
  const label = state.me.displayName || state.me.space;
  $('#space-name').textContent = label;
  $('#space-title').textContent = label;
  const fillAv = (node) => {
    if (!node) return;
    if (state.me.hasAvatar) {
      node.innerHTML = `<img src="api/account/avatar?v=${avatarBust}" alt="">`;
    } else {
      node.textContent = userInitials(state.me);
    }
  };
  fillAv($('#nav-avatar'));
  fillAv($('#profile-avatar'));
  $('#btn-avatar-del').hidden = !state.me.hasAvatar;
}

export function switchSpaceTab(name) {
  for (const b of document.querySelectorAll('.account-tab[data-tab]')) {
    const on = b.dataset.tab === name;
    b.classList.toggle('active', on);
    b.setAttribute('aria-selected', String(on));
  }
  syncTabIndex(document.querySelector('.account-nav'));
  for (const p of document.querySelectorAll('#dlg-space .dlg-panel')) {
    p.hidden = p.dataset.panel !== name;
  }
  if (name === 'admin' && state.me?.admin) loadAdminSpaces();
}

export async function openSpace(tab = 'account') {
  renderIdentity();
  $('#account-tab-invites').hidden = !state.me.admin;
  $('#account-tab-admin').hidden = !state.me.admin;
  $('#about-version').textContent = state.me.version || 'dev';
  const pf = $('#profile-form');
  pf.elements.firstName.value = state.me.firstName || '';
  pf.elements.lastName.value = state.me.lastName || '';
  pf.elements.email.value = state.me.email || '';
  formError(pf, '');
  $('#invite-result').hidden = true;
  $('#token-result').hidden = true;
  switchSpaceTab(tab);
  stopPair();
  await Promise.all([loadDevices(), state.me.admin ? loadInvites() : null, loadTokens()]);
  openDialog($('#dlg-space'));
}

async function resizeAvatarSquare(file) {
  const bmp = await createImageBitmap(file);
  const size = 256;
  const c = document.createElement('canvas');
  c.width = size; c.height = size;
  const ctx = c.getContext('2d');
  const side = Math.min(bmp.width, bmp.height);
  const sx = (bmp.width - side) / 2;
  const sy = (bmp.height - side) / 2;
  ctx.drawImage(bmp, sx, sy, side, side, 0, 0, size, size);
  bmp.close?.();
  return new Promise((resolve) => c.toBlob((b) => resolve(b), 'image/jpeg', 0.88));
}

function fmtUptime(sec) {
  if (!sec || sec < 60) return t('en ligne < 1 min');
  const m = Math.floor(sec / 60);
  if (m < 60) return t('uptime {n} min', { n: m });
  const h = Math.floor(m / 60);
  if (h < 24) return t('uptime {n} h', { n: h });
  return t('uptime {n} j', { n: Math.floor(h / 24) });
}

async function loadAdminSpaces() {
  let d;
  try { d = await api('GET', 'api/admin/spaces'); } catch (err) { toast(err.message); return; }
  const k = d.kpis || {};
  $('#st-spaces').textContent = String(d.spaces.length);
  const active = k.active7d ?? 0;
  $('#st-active').textContent = t(active > 1 ? '{n} actifs (7 j)' : '{n} actif (7 j)', { n: active });
  $('#st-usage').textContent = fmtSize(d.totalUsage || 0);
  $('#st-free').textContent = d.diskFree ? t('{size} libre', { size: fmtSize(d.diskFree) }) : t('disque —');
  $('#st-items').textContent = String(k.totalItems ?? 0);
  $('#st-devices').textContent = plural(k.totalDevices ?? 0, 'appareil');
  $('#st-shares').textContent = String(k.activeShares ?? 0);
  $('#st-downloads').textContent = plural(k.totalDownloads ?? 0, 'téléchargement');
  $('#st-drops').textContent = String(k.activeDrops ?? 0);
  $('#st-mails').textContent = `${k.mails24h ?? 0} · ${k.mailMode || '—'}`;
  $('#st-uptime').textContent = fmtUptime(k.uptimeSec);
  $('#admin-spaces').replaceChildren(...d.spaces.map((sp) => {
    const li = el('li');
    const b = el('div', 'dev-body');
    const n = el('div', 'dev-name');
    n.textContent = sp.displayName || sp.slug;
    if (sp.admin) n.append(' ', el('span', 'badge', t('Admin')));
    if (sp.self) n.append(' ', el('span', 'badge', t('Vous')));
    const m = el('div', 'dev-meta');
    const metaParts = [
      ...(sp.email ? [sp.email] : []),
      plural(sp.itemCount, 'élément'),
      plural(sp.deviceCount, 'appareil'),
      sp.lastSeen ? t('actif {ago}', { ago: fmtAgo(sp.lastSeen) }) : t('jamais connecté'),
      t('créé le {date}', { date: fmtDate(sp.createdAt) }),
    ];
    m.textContent = metaParts.join(' · ');
    const u = el('div', 'admin-usage');
    const bar = el('div', 'usage-bar', '<i></i>');
    bar.style.setProperty('--p', `${Math.min(100, (sp.usage / Math.max(1, sp.quota)) * 100)}%`);
    u.append(bar, el('span', '', `${fmtSize(sp.usage)} / ${fmtSize(sp.quota)}`));
    b.append(n, m, u);

    const acts = el('div', 'admin-actions');
    const qBtn = el('button', 'btn btn-ghost btn-sm');
    qBtn.type = 'button';
    qBtn.textContent = t('Quota');
    qBtn.addEventListener('click', async () => {
      const curMB = Math.round(sp.quota / (1024 * 1024));
      const val = prompt(t('Nouveau quota en Mo pour « {name} » :', { name: sp.slug }), String(curMB));
      if (val === null) return;
      const mb = parseInt(val.trim(), 10);
      if (!mb || mb < 10) { toast(t('Minimum 10 Mo.')); return; }
      try {
        await api('PATCH', `api/admin/spaces/${sp.id}`, { quotaMB: mb });
        toast(t('Quota mis à jour'));
        loadAdminSpaces();
        if (sp.self) onEnter();
      } catch (err) { toast(err.message); }
    });
    acts.append(qBtn);

    if (!sp.self) {
      const pBtn = el('button', 'btn btn-ghost btn-sm');
      pBtn.type = 'button';
      pBtn.textContent = t('Mdp');
      pBtn.title = t('Réinitialiser le mot de passe');
      pBtn.addEventListener('click', async () => {
        const pw = prompt(t('Nouveau mot de passe (10 caractères min.) pour « {name} » :', { name: sp.slug }));
        if (!pw) return;
        try {
          await api('PATCH', `api/admin/spaces/${sp.id}`, { password: pw });
          toast(t('Mot de passe réinitialisé'));
        } catch (err) { toast(err.message); }
      });
      acts.append(pBtn);
      acts.append(iconButton('trash', t("Supprimer l'espace {name}", { name: sp.slug }), async (e) => {
        if (!armed(e.currentTarget, t('Supprimer ?'))) return;
        try {
          await api('DELETE', `api/admin/spaces/${sp.id}`);
          toast(t('Espace « {name} » supprimé', { name: sp.slug }));
          loadAdminSpaces();
        } catch (err) { toast(err.message); }
      }, 'danger'));
    }

    li.append(el('div', 'item-ic', icon('devices')), b, acts);
    return li;
  }));
}

async function loadDevices() {
  let d;
  try { d = await api('GET', 'api/devices'); } catch (err) { toast(err.message); return state.deviceCount; }
  state.deviceCount = d.devices.length;
  $('#devices').replaceChildren(...d.devices.map((dev) => {
    const li = el('li');
    const b = el('div', 'dev-body');
    const n = el('div', 'dev-name');
    n.textContent = dev.label;
    const m = el('div', 'dev-meta');
    m.textContent = t('ajouté le {date} · actif {ago}', { date: fmtDate(dev.createdAt), ago: fmtAgo(dev.lastSeen) });
    if (dev.current) m.textContent = t('Cet appareil · ') + m.textContent;
    b.append(n, m);
    li.append(el('div', 'item-ic', icon('devices')), b);
    li.append(iconButton('trash', t('Retirer {name}', { name: dev.label }), async (e) => {
      if (!armed(e.currentTarget, t('Retirer ?'))) return;
      try {
        await api('DELETE', `api/devices/${dev.id}`);
        if (dev.current) return onLoggedOut(t('Appareil déconnecté.'));
        loadDevices();
      } catch (err) { toast(err.message); }
    }, 'danger'));
    return li;
  }));
  return state.deviceCount;
}

const pairing = { active: false, timer: null, baseline: 0 };

export async function startPair() {
  let d;
  try { d = await api('POST', 'api/pair'); } catch (err) { toast(err.message); return; }
  pairing.active = true;
  pairing.baseline = state.deviceCount;
  $('#btn-pair').hidden = true;
  $('#pair-panel').hidden = false;
  $('#btn-pair-new').hidden = true;
  const qr = $('#qr');
  qr.innerHTML = d.svg;
  qr.classList.remove('expired');
  $('#btn-pair-copy').onclick = (e) => copyText(d.url, e.currentTarget);
  const meta = $('#pair-meta');
  clearInterval(pairing.timer);
  const tick = () => {
    const s = Math.round(d.expiresAt - now());
    if (s <= 0) {
      clearInterval(pairing.timer);
      qr.classList.add('expired');
      meta.textContent = t('Code expiré.');
      $('#btn-pair-new').hidden = false;
      return;
    }
    meta.textContent = t('Valable {min} min {sec} s', { min: Math.floor(s / 60), sec: String(s % 60).padStart(2, '0') });
  };
  tick();
  pairing.timer = setInterval(tick, 1000);
}

export function stopPair() {
  clearInterval(pairing.timer);
  pairing.active = false;
  $('#pair-panel').hidden = true;
  $('#btn-pair').hidden = false;
}

export async function checkPaired() {
  if (!pairing.active) return;
  if (await loadDevices() > pairing.baseline) {
    stopPair();
    toast(t('Téléphone connecté'));
  }
}

async function loadInvites() {
  let d;
  try { d = await api('GET', 'api/invites'); } catch (err) { toast(err.message); return; }
  $('#invites').replaceChildren(...d.invites.map((inv) => {
    const li = el('li');
    const b = el('div', 'dev-body');
    const n = el('div', 'dev-name');
    n.textContent = t('Invitation …{hint}', { hint: inv.hint });
    const m = el('div', 'dev-meta');
    const expired = !inv.usedAt && inv.expiresAt <= now();
    m.textContent = inv.usedAt
      ? t('utilisée {ago} par « {name} »', { ago: fmtAgo(inv.usedAt), name: inv.usedBy })
      : expired ? t('créée le {date}', { date: fmtDate(inv.createdAt) }) : t('créée {ago} · {left}', { ago: fmtAgo(inv.createdAt), left: fmtLeft(inv.expiresAt) });
    b.append(n, m);
    li.append(el('div', 'item-ic', icon('userPlus')), b);
    if (inv.usedAt) li.append(el('span', 'badge', t('Utilisée')));
    else if (expired) li.append(el('span', 'badge', t('Expirée')));
    else {
      li.append(iconButton('trash', t('Annuler cette invitation'), async (e) => {
        if (!armed(e.currentTarget, t('Annuler ?'))) return;
        try { await api('DELETE', `api/invites/${inv.id}`); loadInvites(); } catch (err) { toast(err.message); }
      }, 'danger'));
    }
    return li;
  }));
}

async function createInvite(e) {
  const btn = e.currentTarget;
  btn.disabled = true;
  let d;
  try { d = await api('POST', 'api/invites'); } catch (err) { toast(err.message); return; } finally { btn.disabled = false; }
  const { code, url } = d.invite;
  const intro = t("Je t'invite sur hop, un espace rapide de notes et transferts entre appareils. Crée ton espace avec ce lien (valable 7 jours, une seule fois) :");
  $('#invite-code').textContent = code;
  $('#invite-url').value = url;
  $('#btn-invite-copy').onclick = (ev) => copyText(`${intro} ${url}`, ev.currentTarget, t('Invitation copiée'));
  const native = $('#btn-invite-share');
  native.hidden = !navigator.share;
  native.onclick = () => navigator.share({ title: t('Invitation hop'), text: intro, url }).catch(() => {});
  primaryOnTouch($('#btn-invite-copy'), native);
  $('#invite-result').hidden = false;
  loadInvites();
}

async function loadTokens() {
  let d;
  try { d = await api('GET', 'api/tokens'); } catch (err) { toast(err.message); return; }
  $('#tokens').replaceChildren(...d.tokens.map((tk) => {
    const li = el('li');
    const b = el('div', 'dev-body');
    const n = el('div', 'dev-name');
    n.textContent = t('Jeton …{hint}', { hint: tk.hint });
    const m = el('div', 'dev-meta');
    m.textContent = tk.lastUsed
      ? t('créé le {date} · utilisé {ago}', { date: fmtDate(tk.createdAt), ago: fmtAgo(tk.lastUsed) })
      : t('créé le {date} · jamais utilisé', { date: fmtDate(tk.createdAt) });
    b.append(n, m);
    li.append(el('div', 'item-ic', icon('key')), b);
    li.append(iconButton('trash', t('Révoquer ce jeton'), async (e) => {
      if (!armed(e.currentTarget, t('Révoquer ?'))) return;
      try { await api('DELETE', `api/tokens/${tk.id}`); loadTokens(); } catch (err) { toast(err.message); }
    }, 'danger'));
    return li;
  }));
}

async function createToken(e) {
  const btn = e.currentTarget;
  btn.disabled = true;
  let d;
  try { d = await api('POST', 'api/tokens'); } catch (err) { toast(err.message); return; } finally { btn.disabled = false; }
  const base = new URL('.', location.href).href;
  const curl = `curl -T fichier.pdf -H "Authorization: Bearer ${d.token}" ${base}api/files/fichier.pdf`;
  $('#token-value').value = d.token;
  $('#btn-token-copy').onclick = (ev) => copyText(d.token, ev.currentTarget, t('Jeton copié'));
  $('#btn-token-curl').onclick = (ev) => copyText(curl, ev.currentTarget);
  $('#token-result').hidden = false;
  loadTokens();
}

export function bindAccountDialog(hooks) {
  onLoggedOut = hooks.onLoggedOut;
  onEnter = hooks.onEnter;

  $('#btn-space').addEventListener('click', () => openSpace('account'));
  for (const b of document.querySelectorAll('.account-tab[data-tab]')) {
    b.addEventListener('click', () => switchSpaceTab(b.dataset.tab));
  }
  // Navigation clavier dans les onglets du compte (flèches, Home/End) + roving tabindex.
  const accountNav = document.querySelector('.account-nav');
  arrowTabKeys(accountNav);
  syncTabIndex(accountNav);
  $('#btn-admin-invite').addEventListener('click', () => switchSpaceTab('invites'));
  $('#btn-empty-pair').addEventListener('click', async () => { await openSpace('devices'); startPair(); });
  $('#btn-pair').addEventListener('click', startPair);
  $('#btn-pair-new').addEventListener('click', startPair);
  $('#dlg-space').addEventListener('close', stopPair);
  $('#btn-invite').addEventListener('click', createInvite);
  $('#invite-url').addEventListener('focus', (e) => e.target.select());
  $('#btn-token').addEventListener('click', createToken);
  $('#token-value').addEventListener('focus', (e) => e.target.select());

  $('#btn-logout').addEventListener('click', async () => {
    try { await api('POST', 'api/logout'); } catch { /* on déconnecte l'interface quoi qu'il arrive */ }
    onLoggedOut();
  });

  $('#btn-avatar-pick').addEventListener('click', () => $('#avatar-input').click());
  $('#avatar-input').addEventListener('change', async (e) => {
    const file = e.target.files?.[0];
    e.target.value = '';
    if (!file) return;
    try {
      const blob = await resizeAvatarSquare(file);
      const res = await fetch('api/account/avatar', {
        method: 'POST', headers: { 'X-FC': '1', 'Content-Type': 'image/jpeg' },
        credentials: 'same-origin', body: blob,
      });
      if (!res.ok) { const d = await res.json().catch(() => ({})); throw new Error(d.message || t('Erreur {status}', { status: res.status })); }
      state.me.hasAvatar = true;
      avatarBust = Date.now();
      renderIdentity();
      toast(t('Photo mise à jour'));
    } catch (err) { toast(err.message); }
  });
  $('#btn-avatar-del').addEventListener('click', async () => {
    try {
      await api('DELETE', 'api/account/avatar');
      state.me.hasAvatar = false;
      renderIdentity();
      toast(t('Photo retirée'));
    } catch (err) { toast(err.message); }
  });

  $('#profile-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    const f = e.currentTarget;
    formError(f, '');
    const btn = f.querySelector('button[type=submit]');
    btn.disabled = true;
    try {
      const d = await api('PATCH', 'api/account/profile', {
        firstName: formatFirstCase(f.elements.firstName.value),
        lastName: formatLastCase(f.elements.lastName.value),
        email: f.elements.email.value.trim().toLowerCase(),
      });
      Object.assign(state.me, {
        firstName: d.firstName, lastName: d.lastName, displayName: d.displayName,
        email: d.email,
        notifyEmail: d.email || state.me.notifyEmail,
      });
      f.elements.firstName.value = d.firstName;
      f.elements.lastName.value = d.lastName;
      renderIdentity();
      toast(t('Profil enregistré'));
    } catch (err) { formError(f, err.message); }
    finally { btn.disabled = false; }
  });

  $('#pass-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    const f = e.currentTarget;
    formError(f, '');
    const btn = f.querySelector('button[type=submit]');
    btn.disabled = true;
    try {
      await api('POST', 'api/account/password', { current: f.elements.current.value, next: f.elements.next.value });
      f.reset();
      toast(t('Mot de passe modifié'));
    } catch (err) { formError(f, err.message); }
    finally { btn.disabled = false; }
  });

  $('#btn-del-account-toggle').addEventListener('click', () => {
    const f = $('#del-account-form');
    f.hidden = !f.hidden;
    if (!f.hidden) f.elements.password.focus();
  });
  $('#del-account-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    const f = e.currentTarget;
    formError(f, '');
    const btn = f.querySelector('button[type=submit]');
    btn.disabled = true;
    try {
      await api('DELETE', 'api/account', { password: f.elements.password.value });
      f.reset();
      onLoggedOut(t('Espace supprimé.'));
    } catch (err) { formError(f, err.message); }
    finally { btn.disabled = false; }
  });
}
