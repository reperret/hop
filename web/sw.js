// Service worker flashycopy : garde l'interface en cache pour un démarrage instantané et
// reçoit les partages Android (Web Share Target). Ne met JAMAIS l'API en cache : les
// données d'un espace n'ont rien à faire dans un cache local qui survit à la déconnexion.
// __V__ est remplacé par le serveur par l'empreinte de l'interface (cf. web.go).
const VERSION = '__V__';
const SHELL = `fc-shell-${VERSION}`;
const ASSETS = [
  './',
  `assets/app.css?v=${VERSION}`,
  `assets/app.js?v=${VERSION}`,
  'assets/icons.js',
  'assets/fmt.js',
  'assets/i18n.js',
  'assets/ui.js',
  'assets/share-dialog.js',
  'assets/shares-panel.js',
  'assets/account-dialog.js',
  'assets/drops-panel.js',
  'assets/transfer.js',
  'assets/viewer.js',
  `assets/theme.js?v=${VERSION}`,
  'assets/fonts/manrope.woff2',
  'assets/icons/favicon.svg',
  'manifest.webmanifest',
];
const scope = new URL(self.registration.scope).pathname;

self.addEventListener('install', (e) => {
  e.waitUntil(caches.open(SHELL).then((c) => c.addAll(ASSETS)).then(() => self.skipWaiting()));
});

self.addEventListener('activate', (e) => {
  e.waitUntil(caches.keys()
    .then((keys) => Promise.all(keys.filter((k) => k.startsWith('fc-shell-') && k !== SHELL).map((k) => caches.delete(k))))
    .then(() => self.clients.claim()));
});

self.addEventListener('fetch', (e) => {
  const req = e.request;
  const url = new URL(req.url);
  if (url.origin !== location.origin || !url.pathname.startsWith(scope)) return;
  const rel = url.pathname.slice(scope.length);
  if (req.method === 'POST' && rel === 'share-target') { e.respondWith(receiveShare(req)); return; }
  // api/ (données), p/ (appairage), s/ (liens publics), d/ (dépôts) et api-docs passent toujours par le réseau.
  if (req.method !== 'GET' || rel.startsWith('api/') || rel.startsWith('p/') || rel.startsWith('s/') || rel.startsWith('d/') || rel === 'api-docs') return;
  if (req.mode === 'navigate') {
    e.respondWith(fetch(req).catch(() => caches.match('./')));
    return;
  }
  e.respondWith(caches.match(req).then((hit) => hit || fetch(req)));
});

// Le partage arrive ici en POST multipart. Le service worker ne peut pas l'envoyer lui-même
// (pas d'interface pour la progression), alors il le range dans le cache « fc-share » et
// ouvre l'app avec ?share=1 : c'est elle qui l'envoie (receiveShare dans app.js).
async function receiveShare(req) {
  const form = await req.formData();
  const cache = await caches.open('fc-share');
  for (const k of await cache.keys()) await cache.delete(k);
  const text = { title: form.get('title') || '', text: form.get('text') || '', url: form.get('url') || '' };
  if (text.title || text.text || text.url) {
    await cache.put('share/text', new Response(JSON.stringify(text), { headers: { 'Content-Type': 'application/json' } }));
  }
  let i = 0;
  for (const f of form.getAll('files')) {
    if (!(f instanceof File) || !f.size) continue;
    await cache.put(`share/file-${i++}`, new Response(f, {
      headers: { 'Content-Type': f.type || 'application/octet-stream', 'X-Name': encodeURIComponent(f.name) },
    }));
  }
  return Response.redirect('./?share=1', 303);
}
