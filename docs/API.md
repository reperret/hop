# API hop — référence

API REST de hop (Go + SQLite). Documentation interactive avec exemples copiables sur
**`/api-docs`** de votre instance. La présente page est la référence écrite ; en cas de
doute, le code (`internal/hop/*.go`) fait foi.

- **Base URL** : `https://hop.example.com` (votre `HOP_PUBLIC_URL`).
- **Erreurs** : toujours JSON, `{"error": "<code_machine>", "message": "<texte affichable>"}`.
  L'interface traduit les codes via les clés `error.<code>` de `web/assets/i18n.js`, avec
  repli sur le message serveur.
- **Corps JSON** : limités à 2 Mo.

## Authentification

Deux mécanismes, jamais cumulés :

- **Jeton d'API** — en-tête `Authorization: Bearer fc_…`. Créé dans l'interface
  (menu du compte › **API** › « Créer un jeton ») ; format `fc_` + 256 bits, affiché
  **une seule fois**, stocké haché (sha256), révocable, avec date de dernière utilisation.
  Un jeton ouvre le **contenu** de son espace (éléments, textes, envois, fichiers, zip,
  liens, lots, boîtes de dépôt, `GET /api/me`) et **rien d'autre** : ni appareils, ni
  appairage, ni invitations, ni autres jetons, ni compte, ni administration, ni flux SSE,
  ni « Vider l'espace ». Les routes réservées à la session refusent tout en-tête
  `Authorization` (`401 token_refused`). *Pourquoi* : un jeton fuité ne doit pas permettre
  de s'installer durablement. Les mauvais jetons comptent dans le limiteur par IP.
- **Cookie de session** — `fc_session`, posé à la connexion dans le navigateur
  (`HttpOnly`, `Secure`, `SameSite=Lax`).

**Protection CSRF** : toute requête d'écriture (méthode autre que GET/HEAD) hors chemins
publics `/s/` et `/d/` et hors requête à jeton `Bearer` exige l'en-tête `X-FC: 1` **et** une
en-tête `Origin` valide (l'origine publique de l'instance, ou `null` que certains
navigateurs envoient sous `Referrer-Policy: no-referrer`). Aucun CORS n'est ouvert.

## Champ « encrypted » refusé (`encryption_removed`)

Le chiffrement de bout en bout incomplet a été **retiré** du produit. Toute requête dont le
corps JSON contient le champ `encrypted` — même à `false` ou `null` — est refusée :

```
400 Bad Request
{"error": "encryption_removed", "message": "Le chiffrement de bout en bout a été retiré : renvoyez le contenu en clair."}
```

*Pourquoi un refus plutôt qu'un champ ignoré* : ignorer le champ ferait croire à l'appelant
que ses données sont chiffrées alors qu'elles sont stockées en clair. Les échanges doivent
donc être protégés par **HTTPS** (reverse proxy devant l'application, cf. `deploy/nginx.conf.example`
et [../SECURITY.md](../SECURITY.md)). Il n'existe plus de champ `encrypted` nulle part,
ni dans l'API, ni dans le schéma, ni dans l'interface.

## Envoyer un fichier en une requête

`PUT /api/files/{nom}` — corps brut (`curl -T fichier.pdf`), jusqu'à `HOP_MAX_FILE_MB`
(4 Go par défaut), dans la limite du quota de l'espace. `{nom}` est encodé pour une URL.
`Content-Length` est **obligatoire** (`411 length_required` sinon) : le quota se vérifie
avant de recevoir les octets. Le type MIME est déduit de l'extension.

| Paramètre | Défaut | Rôle |
|---|---|---|
| `ttl` | `7d` | Conservation du fichier : `1h`, `1d` à `365d`, `never` |
| `maxReads` | `0` | Téléchargements autorisés depuis l'espace (`0` = illimité, 1 à 100) |
| `share` | `0` | `1` pour créer et retourner directement un lien public `/s/…` |
| `to` | aucun | Adresses séparées par des virgules (20 max par appel) : un lien par destinataire, envoyé par mail |
| `linkTtl` | `ttl` | Validité du lien créé (`share=1` ou `to`) |
| `linkMax` | `0` | Téléchargements par lien (`0` = illimité, `1` = usage unique) |

**Validation précoce** : `ttl`/`maxReads` puis `linkTtl`/`linkMax` sont validés **avant
toute écriture**. Un `linkMax` invalide répond `400 bad_reads` sans qu'aucun fichier ne
soit importé (pas de fichier orphelin sans lien, ni de lien aux limites nulles). La
validité du lien est en outre **plafonnée par celle du fichier** : un lien ne survit jamais
à son élément. Les destinataires de `to` sont vérifiés **avant** la réception du corps.

**Réponse `201 Created`** :

```json
{
  "id": "a3a0a527d4c98e206fc39e274e1b7618",
  "name": "app-release.apk",
  "size": 48213504,
  "expiresAt": 1793432907,
  "share": { "token": "…", "url": "https://hop.example.com/s/…" },
  "sent":   [{ "email": "alice@example.com", "url": "https://hop.example.com/s/…" }],
  "failed": []
}
```

(`share` n'apparaît qu'avec `share=1` ; `sent`/`failed` qu'avec `to`.)

**Envoi par mail** : réservé aux espaces **administrateurs** avec un transport configuré
(Brevo ou SMTP), sinon `403 mail_off`. Un lien par destinataire (compteur et révocation
individuels) ; le mail est **autoportant** : il contient le lien, jamais le mot de passe.
Plafond de **100 mails par espace sur 24 h glissantes**, réservé atomiquement
(`429 mail_quota` au-delà) et commun aux liens simples et aux lots.

```bash
curl --fail-with-body -T app-release.apk \
  -H "Authorization: Bearer $HOP_TOKEN" \
  "https://hop.example.com/api/files/app-release.apk?ttl=7d&share=1&to=alice@example.com"
```

## Éléments, textes et envois par morceaux

| Méthode et chemin | Rôle |
|---|---|
| `GET /api/me` | Espace, profil, occupation, quota, tailles max, droits |
| `GET /api/items` | Liste des éléments (`{items, usage}`) ; un texte à lectures limitées y est `locked` (contenu masqué) |
| `POST /api/texts` | `{text, name?, ttl?, maxReads?}` → `{id}` (1 Mo max par texte) |
| `PATCH /api/items/{id}` | `{pinned?, name?, text?}` : épingler, renommer, éditer un texte. Épinglage refusé sur un élément limité (`400 bad_pin`) ; éditer un texte incrémente `reveal_version` de ses liens |
| `DELETE /api/items/{id}` | Supprimer un élément |
| `POST /api/items/delete` | `{ids: […]}` (1 à 500) → `{deleted}` |
| `DELETE /api/items` | Vider l'espace (session seulement ; préserve épinglés et dépôts reçus) |
| `GET /api/items/{id}/raw` | Télécharger (Range accepté) ; `?inline=1` pour un aperçu, `?thumb=1` pour la miniature |
| `POST /api/items/{id}/reveal` | Lire un texte à lectures limitées (décompte ; POST, pas GET) |
| `GET /api/zip[?ids=a,b]` | Zip de tous les fichiers non limités (ou d'une sélection), produit au fil de l'envoi |
| `POST /api/uploads` | `{name, size, mime, ttl?, maxReads?}` → `{id, chunkSize, chunks}` (morceaux de 8 Mo) |
| `GET /api/uploads/{id}` | Morceaux déjà reçus (reprise) |
| `PUT /api/uploads/{id}/{idx}` | Un morceau (corps brut, taille exacte) |
| `POST /api/uploads/{id}/complete` | Valider (`409 incomplete` s'il manque des morceaux) |

Téléchargements limités : la lecture est réservée atomiquement **après** l'ouverture du
fichier (un fichier absent du disque ne consomme rien, `404 gone`) ; le téléchargement est
entier (en-têtes Range retirés) et **rendu** si le flux est interrompu ; à la dernière
lecture, l'élément est effacé. Les aperçus `inline` sont décidés en **sniffant les premiers
octets** du fichier, jamais sur le type déclaré.

## Liens publics (`/s/`)

| Méthode et chemin | Rôle |
|---|---|
| `POST /api/items/{id}/shares` | `{ttl?, maxDownloads?, password?, note?, notifyEmail?, emails?}` → `{share, svg}` ; avec `emails`, envoie un lien par destinataire → `{sent, failed}` |
| `GET /api/items/{id}/shares` | Liens actifs de l'élément → `{shares: […]}` |
| `POST /api/shares` | Lien de **lot** : `{itemIds: […] (2 à 200), ttl?, maxDownloads?, password?, note?, notifyEmail?, emails?}` → `{share, svg}` |
| `GET /api/shares` | Tous les partages de l'espace → **`{batches: […], links: […]}`** (deux clés distinctes ; il n'y a plus de clé `shares` dupliquée pour les lots) |
| `PATCH /api/shares/{token}` | Modifier validité, limite, mot de passe (`clearPassword`), accusé ou **note** sans changer l'URL. Un lien simple accepte une note ; **toute modification incrémente `reveal_version`**, ce qui invalide les URL `?r=…` déjà émises |
| `DELETE /api/shares/{token}` | Révoquer un lien ou un lot |
| `DELETE /api/shares?kind=all\|batches\|links` | Tout révoquer (ou par catégorie) → `{ok, deleted}` |
| `GET /api/shares/{token}/qr` | QR code SVG d'un lien existant → `{url, svg}` |
| `GET /api/shares/{token}/downloads` | 50 derniers téléchargements → `{downloads: […]}` |

Côté public (sans authentification) :

| Méthode et chemin | Rôle |
|---|---|
| `GET /s/{token}` | Page du lien — **ne consomme rien**. Avec `?r=…` (redirection PRG après révélation d'un texte), le cache est **revérifié à chaque GET** : lien, élément, type, expiration et `reveal_version` ; un lien révoqué ou modifié ne sert plus l'ancien texte, un lien simplement « utilisé » reste rafraîchissable |
| `POST /s/{token}/reveal` | Afficher un texte limité (décompte, puis redirection 303 vers `?r=…`) |
| `GET` · `POST /s/{token}/dl` | Télécharger. GET direct seulement si le lien est illimité **et** sans mot de passe (Range possible) ; sinon POST obligatoire, un GET est redirigé vers la page |
| `GET /s/{token}/preview` | Aperçu inline d'une image (lien illimité, sans mot de passe, type sniffé sur les octets) — ne décompte rien |

Règles : mot de passe facultatif (6 à 72 caractères, bcrypt) vérifié **avant** tout
décompte ; 10 échecs par lien et 20 par IP sur 15 min → `429` ; 30 `404` par IP sur 15 min.
États de page : « Lien introuvable » (404), « Lien expiré » / « Lien déjà utilisé » (410).
Un lien ne survit jamais à son élément. Les limites du lien sont indépendantes de celles de
l'élément. Un ZIP de lot interrompu **rend** son téléchargement réservé.

## Boîtes de dépôt (`/d/`)

| Méthode et chemin | Rôle |
|---|---|
| `POST /api/drops` | `{label?, ttl? (défaut 7d), maxMB? (défaut 200), password?, notifyEmail?}` → `{drop, svg}` |
| `GET /api/drops` | Boîtes actives → `{drops: […]}` ; `usedBytes` est calculé par `SUM(items.size)`, il n'existe plus de compteur stocké |
| `DELETE /api/drops/{token}` | Fermer une boîte **et supprimer les éléments reçus** dans celle-ci |

Côté public (sans authentification, filtré par `drop_token` **en plus de** `space_id`) :
`GET /d/{token}` (page), `GET /d/{token}/items`, `POST /d/{token}/text`,
`POST /d/{token}/uploads`, `PUT /d/{token}/uploads/{id}/{idx}`,
`POST /d/{token}/uploads/{id}/complete`, `GET /d/{token}/items/{id}/preview`,
`GET /d/{token}/items/{id}/raw`, `DELETE /d/{token}/items/{id}` (le déposant retire son
propre envoi). Mot de passe de la boîte transmis dans le champ `password` ou l'en-tête
`X-Drop-Pass`. Les aperçus inline n'affichent que des images PNG/JPEG/GIF/WebP et des PDF
**reconnus sur leurs octets**. Capacité : `max_bytes` par boîte, vérifiée sous verrou ;
`413 drop_full` au-delà.

## Compte, appareils, appairage (session uniquement)

| Méthode et chemin | Rôle |
|---|---|
| `PATCH /api/account/profile` | `{firstName, lastName, email}` — le profil ne contient **plus aucun champ postal** (adresse, code postal, ville supprimés). Email unique **insensible à la casse** (`409 email_taken`) |
| `GET` · `POST` · `DELETE /api/account/avatar` | Avatar (PNG/JPEG/WebP sniffés, 512 Ko max) |
| `POST /api/account/password` | `{current, next}` : change le mot de passe et **révoque les autres sessions, les jetons d'API et les appairages en cours**, en préservant la session courante |
| `DELETE /api/account` | `{password}` : supprime l'espace, **ses fichiers et son avatar** |
| `GET /api/devices` · `DELETE /api/devices/{id}` | Appareils connectés (sessions) |
| `GET` · `POST /api/tokens` · `DELETE /api/tokens/{id}` | Jetons d'API |
| `POST /api/pair` | Lien d'appairage QR à usage unique (5 min) → `{url, svg, expiresAt}` |
| `POST /api/pair/request` · `POST /api/pair/approve` · `POST /api/pair/claim` | Appairage inversé : connecter un PC neuf depuis un téléphone déjà connecté |
| `GET /p/{token}` | Consommer un lien d'appairage (public) |
| `GET /api/events` | Flux SSE « changed » (session seulement) |
| `POST /api/login` · `POST /api/logout` · `POST /api/spaces` | Connexion (identifiant **ou email**, non ambiguë grâce à l'unicité), déconnexion, inscription |
| `GET /api/public` | `{signup, setup, demo}` : état d'ouverture de l'instance |

L'inscription est **sérialisée** côté serveur ; l'email y est unique insensiblement à la
casse (index SQLite sur `LOWER(email)`), ce qui rend la connexion par email non ambiguë.

## Administration (espaces administrateurs)

| Méthode et chemin | Rôle |
|---|---|
| `GET /api/admin/spaces` | Liste des espaces, consommation, KPIs de l'instance |
| `PATCH /api/admin/spaces/{id}` | `{quotaMB?}` (10 Mo à 100 Go) et/ou `{password?}` : la **réinitialisation de mot de passe par un admin révoque toutes les sessions, tous les jetons d'API et tous les appairages** de l'espace |
| `DELETE /api/admin/spaces/{id}` | Supprime l'espace **avec ses fichiers et son avatar** (`400 self_delete` sur son propre espace) |
| `POST` · `GET /api/invites` · `DELETE /api/invites/{id}` | Invitations à usage unique (7 jours) |

## Codes d'erreur

| Statut | Codes |
|---|---|
| 400 | `bad_json`, `encryption_removed`, `bad_name`, `bad_email`, `bad_space`, `weak_password`, `bad_ttl`, `bad_reads`, `bad_items`, `bad_ids`, `bad_chunk`, `bad_pin`, `bad_quota`, `bad_kind`, `bad_image`, `not_editable`, `empty`, `self_delete`, `incomplete` (fichier reçu incomplet sur `PUT /api/files`) |
| 401 | `unauthorized`, `bad_credentials`, `bad_token`, `token_refused` |
| 403 | `forbidden`, `closed`, `bad_invite`, `mail_off`, `bad_password` |
| 404 | `not_found`, `gone` (fichier absent du disque) |
| 409 | `taken`, `email_taken`, `incomplete` (morceaux manquants à la validation d'envoi) |
| 410 | `used`, `expired` |
| 411 | `length_required` |
| 413 | `too_large`, `quota`, `drop_full` |
| 429 | `too_many`, `mail_quota` |
| 500 | `server` |
| 502 | `mail_failed` (aucun mail parti) |
| 507 | `disk_full` |

## Exemples

**Bash (CI/CD)** :

```bash
set -euo pipefail
curl --fail-with-body --retry 3 --retry-delay 10 -T dist/app-release.apk \
  -H "Authorization: Bearer $HOP_TOKEN" \
  "https://hop.example.com/api/files/app-$(date +%Y%m%d-%H%M).apk?ttl=7d&to=alice@example.com"
```

**PowerShell** (`curl.exe`, pas l'alias `curl`) :

```powershell
curl.exe --fail-with-body -T dist\app-release.apk -H "Authorization: Bearer $env:HOP_TOKEN" `
  "https://hop.example.com/api/files/app-release.apk?to=alice@example.com"
```
