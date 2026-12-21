# hop v2 — spécification

*Refondue après la passe de nettoyage : suppression de la v1 PHP, retrait du chiffrement de
bout en bout incomplet et des champs postaux, schéma SQLite version 3. Fait foi pour le
comportement attendu ; toute évolution la met à jour. La référence des routes est
[API.md](API.md), l'état de sécurité [../SECURITY.md](../SECURITY.md).*

## 1. Pourquoi une v2

La v1 (PHP) souffrait de défauts structurels : base SQLite servie en clair par le serveur
web, mot de passe par défaut actif, envois plafonnés à 2 Mo par PHP-FPM, un seul mot de
passe pour tous. Elle a été **entièrement supprimée** : le projet repose sur Go + SQLite +
interface web embarquée), réécrite de zéro avec des données hors de toute racine web, des
comptes cloisonnés et des essais limités.

## 2. Objectifs

1. **Sûr par construction** : données hors racine web, espaces cloisonnés, essais limités,
   HTTPS exigé (voir §8).
2. **Multi-comptes** : chacun crée son espace (avec invitation), profil à son nom.
3. **Gros fichiers** : plusieurs Go, envoi reprenable après coupure.
4. **Rapide** : temps réel entre appareils, débit limité seulement par le réseau.
5. **Mobile d'abord** : PWA installable, partage Android natif, connexion d'un téléphone par QR.
6. **Sobre et accessible** : noir et blanc, Manrope, aucune émoticône ; contrastes et
   cibles tactiles soignés (§4.9).

## 3. Comptes et accès

- **Espace** = un compte : identifiant interne `slug` (3 à 32 caractères `a-z 0-9 -`),
  mot de passe (10 à 72 caractères, **bcrypt** coût 12), et profil **prénom, nom, email,
  avatar**. Les champs postaux (adresse, code postal, ville) ont été supprimés de
  l'interface, de l'API et du schéma.
- **Email unique, insensible à la casse** : index unique SQLite sur `LOWER(email)`
  (migration v3). L'**inscription est sérialisée** côté serveur (verrou `signupMu`) et la
  **connexion se fait par identifiant ou par email**, sans ambiguïté grâce à cette unicité
  (`409 email_taken` en cas de doublon).
- **Création** soumise à une **invitation** (à usage unique, 7 jours, générée par un
  administrateur) ou au code fixe de secours `HOP_INVITE_CODE`. *Pourquoi* : une inscription
  ouverte ferait du serveur un hébergeur de fichiers anonyme.
  - **Premier démarrage zéro-config** : si la base est vide et que ni `HOP_ADMINS` ni
    `HOP_INVITE_CODE` ne sont configurés, le premier compte créé devient
    **administrateur** automatiquement.
  - **Mode démo** (`HOP_DEMO=1`) : inscription libre, quota 50 Mo, conservation plafonnée à
    24 h, mails coupés, nettoyage automatique des comptes inactifs.
- **Session par appareil** : cookie `fc_session` `HttpOnly`, `Secure`, `SameSite=Lax`,
  30 jours **glissants** (prolongés au plus une fois par heure). En base, seul le sha256
  du jeton.
- **Appareils** : liste (navigateur · système, ajout, dernière activité), retrait immédiat ;
  un appareil retiré est déconnecté y compris de son flux temps réel (vérification toutes
  les 25 s, événement `revoked`).
- **Appairage QR dans les deux sens** : un appareil connecté affiche un lien à **usage
  unique, 5 minutes** que le téléphone ouvre pour obtenir sa propre session ; inversement,
  un PC neuf affiche un QR qu'un téléphone déjà connecté approuve
  (`/api/pair/request` → `approve` → `claim`).

**Critères** : un espace ne voit, ne télécharge, ne supprime ni n'écrit rien d'un autre
(404) ; mauvais code d'invitation → 403 ; email ou nom pris → 409 ; lien d'appairage
réutilisé → refusé.

## 4. Fonctionnalités

### 4.1 Textes
- Saisie, collage (Ctrl/⌘+V hors zone de saisie = partage immédiat), bouton « Coller »,
  Ctrl/⌘+Entrée pour envoyer. 1 Mo maximum par texte, titre facultatif (120 caractères).
- Liens `http(s)` cliquables (construits en DOM, jamais via `innerHTML`).
- **Édition** du contenu et du titre (`PATCH /api/items/{id}`), **épinglage** en haut de
  liste (hors expiration et hors « Vider » — refusé sur un élément à lectures limitées).
- Texte à **lectures limitées** : masqué dans la liste (`locked`) ; « Lire » (POST) l'affiche,
  décompte, et l'efface à la dernière lecture.

### 4.2 Fichiers
- Sélection, glisser-déposer (sur toute la fenêtre), collage d'image, partage Android.
- **Envoi par morceaux de 8 Mo**, **3 en parallèle**, dans n'importe quel ordre, écrits
  directement à leur offset. Progression + débit affichés, annulation, nouvel essai
  automatique puis bouton « Réessayer ».
- **Reprise** : le même fichier (nom + taille + date) redéposé reprend ses morceaux
  manquants. Un envoi non validé sous 24 h est effacé (sa place était réservée dès la
  création).
- **Dossiers entiers** : zippés **côté client** au glisser-déposer (`buildStoreZip` dans
  `web/assets/transfer.js`) sans bufferisation en mémoire : CRC32 **incrémental** calculé
  par morceaux de 4 Mio et contenu référencé comme `Blob` dans l'assemblage final (méthode
  Store). Validé par un test Node + Python (CRC et contenus identiques, fichier de 10 Mio
  et fichier vide).
- Téléchargement avec **reprise (Range)**. Miniatures JPEG 128×128 générées à la demande
  pour les images. **Tout télécharger** : zip serveur produit au fil de l'envoi (Store,
  rien sur le disque), fichiers à téléchargements limités **exclus**, noms en double rendus
  uniques sans tenir compte de la casse ; sélection partielle possible (`?ids=`).
- **Aperçus inline** décidés en **sniffant les premiers octets** du fichier, jamais sur le
  type déclaré : images PNG/JPEG/GIF/WebP et PDF (ainsi que MP4/WebM, audio et texte brut
  sur la route `raw?inline=1` de l'espace). Jamais de SVG/HTML inline.

### 4.3 Options d'envoi (panneau « Options », mémorisées par appareil)
- **Conserver** : 1 heure, 1, 3, 7 (défaut), 14, 30, 90 jours, ou sans limite. L'API accepte
  `1h`, `<n>d` (1 à 365) ou `never`.
- **Téléchargements** : illimités (défaut), un seul puis effacé, 3 ou 10 au maximum
  (API : 0 à 100).
  - Fichier limité : pas d'aperçu gratuit, téléchargement **entier obligatoire** (Range
    ignoré) ; la lecture est réservée atomiquement **après l'ouverture du fichier** (un
    fichier absent du disque ne consomme rien), **rendue** si le téléchargement est
    interrompu, décomptée s'il va au bout ; à la dernière, l'élément est effacé.
- Échéance et lectures restantes affichées sur chaque élément.

### 4.4 Liens publics (`/s/`) — simples et lots
Partager un élément (fichier ou texte) **ou un lot de 2 à 200 éléments** avec quelqu'un
**qui n'a pas de compte**.
- Dialogue de partage : validité, téléchargements, mot de passe facultatif, **note**
  facultative (240 caractères, affichée sur `/s/` et dans le mail), accusé de réception par
  mail. **Le dialogue ne crée aucun lien à l'ouverture** : création et copie uniquement sur
  clic explicite (« Créer le lien » / « Copier »).
- **Plusieurs liens par élément**, chacun avec ses limites et son compteur, **révocables**,
  **modifiables sans changer l'URL** (`PATCH /api/shares/{token}` — un lien simple accepte
  aussi une note). Un lien **ne survit jamais à son élément** (validité plafonnée, disparition
  avec lui).
- **Lots** : un lien unique pour plusieurs éléments, téléchargés en ZIP (ou fichier par
  fichier si le lot est illimité et sans mot de passe). La liste `GET /api/shares` renvoie
  deux clés distinctes **`batches`** et **`links`**.
- **Mot de passe facultatif** (6 à 72 caractères, bcrypt) : vérifié **avant** tout décompte ;
  10 échecs par lien et 20 par IP sur 15 min → 429. Affiché une seule fois à la création.
- **Le lien ouvre une page, jamais directement le fichier** (les robots d'aperçu des
  messageries consommeraient un lien unique). Seul le bouton de la page décompte — en
  **POST** quand le lien est limité ou protégé (un GET y est redirigé). Lien illimité :
  GET direct avec reprise (Range).
- **Cache PRG revérifié** : après la révélation d'un texte limité, le POST redirige (303)
  vers `GET /s/{jeton}?r=…` pour qu'un rafraîchissement ne reconsomme pas une lecture. À
  **chaque GET**, le cache revérifie le lien, l'élément, son type, son expiration et la
  colonne **`shares.reveal_version`**, incrémentée à chaque PATCH du lien ou édition du
  texte : **un lien révoqué ou modifié ne sert plus l'ancien texte** ; un lien simplement
  « utilisé » reste rafraîchissable. Entrées du cache : 10 minutes, en mémoire.
- **Téléchargements limités** : réservation atomique, fichier ouvert avant réservation,
  téléchargement interrompu → téléchargement **rendu** (y compris pour le ZIP d'un lot).
- La page affiche nom, taille, échéance (heure de Paris), note et lectures restantes ;
  états « Lien introuvable » (404), « Lien expiré » / « Lien déjà utilisé » (410). `noindex`,
  aucun accès à l'espace. 30 `404` par IP sur 15 min (jetons courts de 8 caractères).

### 4.5 Boîtes de dépôt (`/d/`)
Un lien public sur lequel **un tiers sans compte dépose** textes ou fichiers directement
dans un espace.
- Création : libellé, validité (7 jours par défaut), **capacité** en Mo (200 par défaut,
  plafonnée au quota et à la taille max), mot de passe facultatif, accusé mail facultatif.
- Côté public : page de dépôt, liste des éléments **filtrée par `drop_token` en plus de
  `space_id`**, dépôt de texte (pseudo et commentaire facultatifs) et de fichiers par
  morceaux, suppression par le déposant de **son propre** envoi (même double filtre).
- **Consommation calculée par `SUM(items.size)`** : il n'existe plus de colonne
  `used_bytes` (supprimée en migration v2). Capacité vérifiée sous verrou (`413 drop_full`).
- Aperçus inline limités aux images PNG/JPEG/GIF/WebP et PDF **reconnus sur leurs octets**.
- Fermer une boîte supprime aussi les éléments reçus ; le ménage purge les éléments dont la
  boîte n'existe plus. Éléments déposés : conservation 7 jours.
- *Limite assumée* : une boîte est **collaborative by design** — toute personne ayant le
  lien (et le mot de passe éventuel) voit et télécharge les dépôts. Utiliser une boîte par
  groupe, ou un mot de passe pour les dépôts sensibles.

### 4.6 API et envoi par mail
- **Jetons d'API** `fc_…` (256 bits, affichés une fois, stockés hachés sha256, révocables).
  Ils ouvrent le **contenu** de l'espace et rien d'autre (§ API.md).
- **Envoi en une requête** : `PUT /api/files/{nom}` (corps brut, `Content-Length`
  obligatoire). Les paramètres de lien (`linkTtl`/`linkMax`) sont **validés avant toute
  écriture** : un `linkMax` invalide ne laisse ni fichier orphelin ni lien aux limites
  nulles. Destinataires vérifiés avant réception du corps.
- **Envoi par mail** (Brevo ou SMTP), **réservé aux espaces administrateurs** : un lien par
  destinataire (compteur et révocation individuels), 20 destinataires par envoi, **100 mails
  par espace sur 24 h glissantes**. Le plafond est **atomique** (`reserveMail`/`releaseMail`
  dans `mail.go`, verrou `mailMu`) et **commun aux liens simples et aux lots** ; la place
  est rendue si le mail ne part pas, et le lien créé est alors supprimé.
- **Lien autoportant** : le mail contient le lien, **jamais le mot de passe** (« Mot de
  passe communiqué séparément »).
- Référence complète : [API.md](API.md) ; documentation interactive : `/api-docs`.

### 4.7 Compte et administration
- **Profil** : prénom, nom, email (unique insensiblement à la casse), avatar
  (PNG/JPEG/WebP, 512 Ko max, redimensionné côté client). Plus aucun champ postal.
- **Changement de mot de passe par le propriétaire** : révoque les autres sessions, les
  jetons d'API et les appairages en cours, **en préservant sa session courante**.
- **Suppression de compte** : mot de passe requis ; supprime l'espace, **ses fichiers et
  son avatar**.
- **Administration** (espaces de `HOP_ADMINS` ou premier compte zéro-config) : tableau de
  bord (KPIs : espaces, éléments, appareils, liens et dépôts actifs, téléchargements,
  mails 24 h, uptime), liste des espaces avec consommation et quotas, **ajustement de quota
  en direct** (10 Mo à 100 Go), **réinitialisation de mot de passe** (révoque **toutes**
  les sessions, tous les jetons d'API et tous les appairages de l'espace), **suppression
  d'espace** (fichiers et avatar compris ; impossible sur son propre espace), invitations.

### 4.8 Temps réel
- Flux **SSE** par espace : « changed » à chaque ajout/retrait → les appareils relisent la
  liste. Reconnexion automatique, rattrapage à la reconnexion et au retour sur l'onglet.

### 4.9 PWA, langue et accessibilité
- **PWA** : manifest (icônes 192/512 + maskable, standalone), service worker : interface en
  cache, **jamais `api/`, `p/`, `s/`, `d/` ni `api-docs`**. Version = empreinte des fichiers,
  injectée par le serveur (anti-cache automatique). **Web Share Target** (Android).
- **Interface bilingue FR/EN** : le français est la langue source ; l'anglais est appliqué
  à la volée (dictionnaire de `web/assets/i18n.js`). **Sélecteur FR/EN persisté**
  (`localStorage` `hop.lang`, repli sur la langue du navigateur), présent sur la page de
  connexion, dans la barre du haut et sur `/api-docs`. Les **erreurs API sont traduites par
  code** (clés `error.<code>`, repli sur le message serveur) ; les **pages publiques `/s/`
  et `/d/` sont traduites aussi** (motifs sur les libellés rendus par le serveur).
  La couverture est vérifiée par `node tools/check-i18n.mjs`.
- **Accessibilité** : `aria-labelledby` sur les dialogues, onglets ARIA navigables au
  clavier (flèches, Home/End, roving tabindex), contrastes `--faint` ≥ 4,5:1 dans les deux
  thèmes, **cibles tactiles ≥ 44 px**, régions `aria-live` pour les annonces (actions
  armées, envois, listes).
- Thème clair par défaut, sombre graphite au choix, mémorisé par appareil.

## 5. Schéma SQLite (version 3) et migrations

Base unique `flashycopy.sqlite` dans `HOP_DATA_DIR` (WAL, `foreign_keys`, **une seule
connexion** `SetMaxOpenConns(1)`). Tables : `spaces`, `sessions`, `items`, `chunks`,
`shares`, `share_batches`, `share_batch_items`, `share_downloads`, `drop_links`,
`api_tokens`, `mail_log`, `invites`, `pair_tokens`, `login_pairs`.

- **`spaces`** : `slug` unique, `pass_hash` (bcrypt), `quota_bytes` (surcharge), `is_admin`,
  `first_name`, `last_name`, `email`, `has_avatar`. **Plus de champs postaux.**
- **`items`** : contenu (`body`/`name`/`mime`/`size`), `expires_at`, `max_reads`/`reads`,
  `pinned`, et les colonnes de dépôt `drop_token`/`drop_label`/`drop_author`/`drop_note`.
  **Plus de colonne `encrypted`.**
- **`shares`** : jeton en clair (l'auteur peut recopier son lien), limites, `pass_hash`,
  `email` (destinataire), `note`, `notify_email`, **`reveal_version`** (incrémentée à
  chaque modification du lien ou édition du texte ; invalide les URL PRG émises).
- **`drop_links`** : **plus de colonne `used_bytes`** (consommation = `SUM(items.size)`).
- **Migrations transactionnelles et idempotentes**, pilotées par `PRAGMA user_version`
  (`migrate()` dans `db.go`) ; une base plus récente que le binaire est refusée au
  démarrage. Chaque migration s'exécute dans une transaction et pose `user_version` :
  - **v1** « colonnes historiques » : ajoute si absentes les colonnes apparues après la
    première version (profil, épinglage, dépôt, note, `reveal_version`…).
  - **v2** « retrait E2EE, adresse postale et compteur de dépôt mort » : supprime les
    colonnes obsolètes `items.encrypted`, `drop_links.used_bytes`, `spaces.address`,
    `spaces.postal_code`, `spaces.city`.
  - **v3** « unicité des emails » : crée l'index unique
    `spaces_email_unique ON spaces(LOWER(email)) WHERE email IS NOT NULL AND email <> ''`
    et **échoue explicitement si des doublons existent** (message nommant l'email fautif :
    il faut corriger les comptes concernés avant de relancer).
- Règle pour les contributeurs : toute évolution du schéma = une **nouvelle** migration
  versionnée (jamais l'édition d'une migration déjà appliquée) + mise à jour du schéma de
  référence dans `db.go`. Voir [../CONTRIBUTING.md](../CONTRIBUTING.md).

## 6. Limites

| Limite | Valeur | Réglage |
|---|---|---|
| Taille d'un fichier | 4 Go | `HOP_MAX_FILE_MB` |
| Quota par espace | 4 Go | `HOP_SPACE_QUOTA_MB` (surcharge par espace en base ou `HOP_QUOTAS`) |
| Place laissée libre sur le disque | 3 Go | `HOP_DISK_RESERVE_MB` |
| Texte | 1 Mo | constante `maxText` |
| Morceau | 8 Mo (Nginx : 10 Mo) | constante `chunkSize` + `client_max_body_size` |
| Corps JSON | 2 Mo | `readJSON` |
| Essais de connexion | 10 échecs / 15 min / IP, 30 / espace | `maxLoginFail`, `maxSpaceFail` |
| Mot de passe d'un lien | 10 échecs / lien, 20 / IP (15 min) | `maxShareFail`, `maxShareIPFail` |
| 404 sur liens publics | 30 / IP / 15 min | `maxShare404` |
| Mails | 20 destinataires / envoi, 100 / espace / 24 h | `maxMailTo`, `maxMailDay` |
| Avatar | 512 Ko | `maxAvatarBytes` |
| Lot partagé | 2 à 200 éléments | `handleBatchShareCreate` |
| Note de lien | 240 caractères | `cleanNote` |
| Session / appairage / invitation | 30 j glissants / 5 min / 7 j | `sessionTTL`, `pairTTL`, `inviteTTL` |
| Envoi inachevé | effacé après 24 h | `staleUpload` |

## 7. API (vue d'ensemble)

Toute écriture hors `/s/` et `/d/` exige l'en-tête `X-FC: 1` et une `Origin` valide (ou
`null`) ; les requêtes à jeton `Bearer` en sont dispensées. Erreurs :
`{"error": code, "message": texte}`. **Référence détaillée : [API.md](API.md).**

| Groupe | Routes |
|---|---|
| Public | `GET /api/public`, `POST /api/login`, `POST /api/spaces`, `POST /api/logout`, `GET /p/{token}`, `GET /s/{token}` (+ `/reveal`, `/dl`, `/preview`), `GET /d/{token}` (+ items, text, uploads, preview, raw, delete) |
| Contenu (session **ou** jeton) | `GET /api/me`, `GET /api/items`, `POST /api/texts`, `PATCH`/`DELETE /api/items/{id}`, `POST /api/items/delete`, `GET /api/items/{id}/raw`, `POST /api/items/{id}/reveal`, `GET /api/zip`, `POST`/`GET`/`PUT /api/uploads…`, `PUT /api/files/{nom}`, `POST`/`GET /api/items/{id}/shares`, `POST`/`GET`/`DELETE /api/shares`, `PATCH`/`DELETE /api/shares/{token}`, `GET /api/shares/{token}/qr` et `/downloads`, `POST`/`GET`/`DELETE /api/drops…` |
| Session seule | `DELETE /api/items` (vider), compte (`profile`, `avatar`, `password`, `DELETE /api/account`), `GET /api/events`, appairage (`/api/pair*`), `GET`/`DELETE /api/devices…`, `GET`/`POST`/`DELETE /api/tokens…` |
| Administrateur | `GET /api/admin/spaces`, `PATCH`/`DELETE /api/admin/spaces/{id}`, `POST`/`GET`/`DELETE /api/invites…` |

Particularités : champ `encrypted` → `400 encryption_removed` ; `PUT /api/files/{nom}`
valide `linkMax`/`linkTtl` **avant** toute écriture ; `GET /api/shares` renvoie
`{batches, links}` ; les routes `/d/…` filtrent par `drop_token` **et** `space_id`.

## 8. Sécurité

- **Pas de chiffrement de bout en bout** : l'E2EE incomplet a été **supprimé**. Toute
  requête JSON contenant le champ `encrypted` est refusée (`400 encryption_removed`) pour
  ne pas faire croire à un chiffrement qui n'existe pas. **HTTPS exigé** : l'application
  écoute en HTTP local derrière un **reverse proxy** qui termine TLS (configurations de
  référence dans `deploy/nginx.conf.example`) ; les cookies sont `Secure` par défaut. Fichiers et
  textes sont stockés **en clair** sur le disque du serveur : protéger l'hôte et les
  sauvegardes.
- **Mots de passe bcrypt** (coût 12) — pas d'Argon2id. Comparaison factice quand le compte
  n'existe pas (la durée ne trahit pas son existence) ; message d'erreur unique.
- **Email unique** insensible à la casse (index `LOWER(email)`) : connexion par email non
  ambiguë, pas de comptes dupliqués.
- **Jetons hachés** : sessions, jetons d'API, invitations et appairages ne sont stockés que
  sous forme de sha256. Jeton d'API limité au contenu.
- **Révocation** : changement de mot de passe (propriétaire : préserve sa session ; admin :
  révoque tout) → sessions, jetons d'API et appairages supprimés.
- **CSRF** : en-tête `X-FC: 1` + contrôle d'`Origin` ; aucun CORS. Pages publiques `/s/`
  et `/d/` dispensées (pas de session à usurper).
- **En-têtes** : CSP stricte (`default-src 'self'`, `frame-ancestors 'none'`), `nosniff`,
  `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, `X-Robots-Tag: noindex`,
  `Permissions-Policy`.
- **Fichiers** : servis en `attachment` avec CSP `default-src 'none'; sandbox` ; inline
  réservé aux types **sniffés sur les octets** (images PNG/JPEG/GIF/WebP, PDF…) ; noms
  nettoyés, stockés sous un id aléatoire, hors racine web.
- **Limitation de débit** par IP et par cible (connexion, inscription, liens protégés,
  dépôts, 404, mauvais jetons).
- **Cache PRG revérifié** à chaque GET (lien, élément, type, expiration,
  `reveal_version`).
- **Conteneur** non root (uid 10001), image Alpine multi-stage ; secrets en fichiers
  (secret Docker), jamais en variables d'environnement ni dans git.
- Détail et modèle de menace : [../SECURITY.md](../SECURITY.md).

## 9. Décisions

| Décision | Pourquoi | Écarté |
|---|---|---|
| Go + SQLite, un seul binaire | Transfert en flux natif, quelques Mo de RAM ; la base ne porte que des métadonnées | Rust, Node, Python, Postgres |
| Protocole de morceaux maison | ~150 lignes, aucune dépendance client ; reprise + parallélisme suffisent | tus/tusd |
| SSE | Trafic serveur → client seulement, reconnexion native | WebSocket |
| Code d'invitation | Évite l'hébergement anonyme | Inscription ouverte |
| Interface sans framework, ES modules natifs | Pas de build à maintenir | React, bundler |
| **E2EE retiré** (champ `encrypted` refusé) | L'E2EE incomplet compliquait envoi par morceaux et aperçus sans protéger réellement ; un refus explicite vaut mieux qu'un faux sentiment de sécurité | E2EE partiel, champ ignoré |
| **HTTPS terminé par le reverse proxy** | C'est lui qui porte la confidentialité en transit ; l'app écoute en local | TLS dans l'app |
| Email unique sur `LOWER(email)` + inscription sérialisée | Connexion par email non ambiguë, pas de doublons de casse | Unicité sensible à la casse |
| Lien public = page + bouton (POST si limité) | Les robots d'aperçu des messageries consommeraient un lien unique servi directement | Lien direct vers le fichier |
| Cache PRG revérifié (`reveal_version`) | Un rafraîchissement ne reconsomme pas, mais un lien révoqué ou modifié ne sert plus l'ancien texte | Cache aveugle, ou reconsommation à chaque refresh |
| Jeton de lien gardé en clair en base | L'auteur peut recopier son lien ; la base est dans la même zone de confiance que les fichiers | Jeton haché |
| Jeton d'API limité au contenu | Un jeton fuité ne doit ni créer de jeton ni appairer un appareil | Jeton plein accès |
| Consommation de dépôt = `SUM(items.size)` | Plus de compteur à synchroniser (la colonne `used_bytes` est supprimée) | Compteur stocké |
| Plafond mail atomique (`reserveMail`/`releaseMail`, `mailMu`) | Deux envois simultanés ne dépassent pas le plafond ; commun liens simples et lots | Comptage non verrouillé |
| Un lien par destinataire de mail | Compteur et révocation par personne | Un lien commun |
| Lien autoportant (mot de passe jamais dans le mail) | Lien et mot de passe au même endroit ne protègent plus rien | Mot de passe dans le mail |
| Clef de messagerie en secret Docker (fichier) | `docker inspect` affiche les variables d'environnement | Variable dans `.env` |
| Dialogue de partage sans création à l'ouverture | Pas de lien créé ni copié sans geste explicite de l'utilisateur | Création automatique à l'ouverture |

## 10. Backlog (non fait)

1. **Pair-à-pair WebRTC** quand les deux appareils sont en ligne (débit du réseau local).
2. Notification quand un lien unique a servi ; aperçu d'image sur la page publique d'un lien.
3. **Raccourci iOS** s'appuyant sur l'API et les jetons (le `curl -T` existe déjà).
4. Filtres avancés sur la liste (épinglage, recherche, sélection multiple et lots : faits).
5. Mot de passe sur un élément ; notification quand un fichier à usage unique a été récupéré.
6. ~~Chiffrement de bout en bout~~ — **retiré du produit** (voir §8 et §9) : ne plus le
   proposer comme évolution sans repenser entièrement le modèle de confiance.
