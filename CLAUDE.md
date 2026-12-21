# hop

Presse-papier partagé entre appareils : textes et fichiers, rangés par **espace** (compte
avec profil), synchronisés en temps réel. Go + SQLite + interface web embarquée.

À lire avant toute modification : [docs/SPEC.md](docs/SPEC.md) (le quoi et le pourquoi,
décisions comprises) et [CONTRIBUTING.md](CONTRIBUTING.md) (build, tests, conventions).

## Stack

- **Go 1.26**, bibliothèque standard pour le HTTP (routeur `net/http` à motifs).
- **SQLite** via `modernc.org/sqlite` (Go pur, sans CGO → binaire statique). Schéma en
  **version 3**, migrations transactionnelles idempotentes (cf. `db.go`).
- `golang.org/x/crypto/bcrypt` (mots de passe — **bcrypt, pas Argon2id**), `rsc.io/qr`
  (QR d'appairage). Rien d'autre.
- Interface : HTML + CSS + JS module natif, **sans framework ni étape de build**, embarquée
  dans le binaire (`go:embed web`). Police Manrope auto-hébergée (`web/assets/fonts`, OFL).
  **Bilingue FR/EN** (`web/assets/i18n.js`, choix persisté dans `localStorage` `hop.lang`).
- Déployé en conteneur Docker derrière un reverse proxy qui termine le **HTTPS** (exemple :
  `deploy/nginx.conf.example`).

## Arborescence

| Fichier | Rôle |
|---|---|
| `main.go` | Assemblage, routes, arrêt propre |
| `config.go` | Variables `HOP_*` (puis `FC_*` par compatibilité) + constantes (taille de morceau, durées) |
| `db.go` | Schéma SQLite de référence + `migrate()` : migrations **transactionnelles idempotentes** pilotées par `PRAGMA user_version` (version courante : **3** ; v2 a supprimé `items.encrypted`, `drop_links.used_bytes` et les champs postaux, v3 crée l'index unique `LOWER(email)`) |
| `http.go` | JSON (corps borné, **refus du champ `encrypted` → `400 encryption_removed`**), IP client, en-têtes de sécurité + garde CSRF |
| `auth.go` | Comptes, connexion (identifiant **ou** email), sessions glissantes, limiteur d'essais, changement de mot de passe avec révocation |
| `account.go` | Profil (prénom, nom, email — plus aucun champ postal) et avatar |
| `admin.go` | Vue administrateur : espaces, KPIs, quotas en direct, réinitialisation de mot de passe (révoque tout), suppression d'espace (fichiers + avatar) |
| `items.go` | Liste, textes, édition/épinglage, suppression, téléchargement, zip « tout télécharger », limites de lecture |
| `upload.go` | Envoi par morceaux (création, morceau, état, validation) |
| `events.go` | Temps réel SSE |
| `pair.go` | Appairage QR (dans les deux sens) + appareils |
| `share.go` | Liens publics et lots (création, modification sans changer l'URL, révocation, cache PRG) |
| `share_public.go` | Côté public `/s/` : page, révélation de texte, téléchargement décompté, ZIP de lot |
| `drop.go` | Boîtes de dépôt `/d/` : création, dépôt public **filtré par `drop_token` en plus de `space_id`**, consommation = `SUM(items.size)` |
| `invites.go` | Invitations à usage unique, réservées aux administrateurs |
| `api.go` | Jetons d'API, `apiOrSession`, envoi d'un fichier en une requête (`PUT /api/files/{nom}`, paramètres de lien validés **avant** toute écriture) |
| `mail.go` | Envoi de liens par mail (Brevo ou SMTP) : un lien par destinataire, plafond quotidien **atomique** (`reserveMail`/`releaseMail`, verrou `mailMu`) |
| `janitor.go` | Ménage chaque minute (expirations, envois abandonnés, orphelins) |
| `web.go` | Service de l'interface embarquée + version anti-cache |
| `app_test.go` | Tests d'intégration (52), dont un faux serveur Brevo |
| `regression_test.go` | Tests de régression (9) : comportements corrigés à ne jamais casser (`go test -run TestRegression ./...`) |
| `web/` | `index.html`, `share.html`/`drop.html` (gabarits des pages publiques), `api.html` (`/api-docs`), `sw.js`, `manifest.webmanifest`, `assets/` (dont `i18n.js`) |
| `tools/check-js.mjs` | Syntaxe et imports/exports ES des modules `web/assets/*.js` |
| `tools/check-i18n.mjs` | Couverture des traductions FR/EN : 4 pages HTML, clés `t()`/`armed()`/`plural()`/`tError()`, libellés rendus par le serveur |
| `tools/icons.mjs` | Regénère les PNG d'icône depuis le tracé du logo (Chrome headless) |
| `Dockerfile`, `docker-compose.yml`, `deploy/nginx.conf.example` | Déploiement |

## Commandes

```bash
go test ./...                       # tests d'intégration et de régression
go test -race ./...                 # comme la CI GitHub (.github/workflows/ci.yml)
go vet ./...
node tools/check-js.mjs             # modules JS : syntaxe + imports/exports
node tools/check-i18n.mjs           # couverture FR/EN de l'interface
# Lancer en local (http://127.0.0.1:3008/) :
HOP_DATA_DIR=./data HOP_INVITE_CODE=invitation-locale HOP_COOKIE_SECURE=false HOP_TRUST_PROXY=false go run .
node tools/icons.mjs                # après une retouche du logo
```

## Invariants — ne pas casser

1. **Toute requête sur `items`, `sessions`, `chunks` filtre par `space_id`** de la session,
   et les routes publiques `/d/…` filtrent en plus par **`drop_token`** (dépôt, lecture,
   suppression). C'est la seule chose qui sépare deux espaces (`TestSpaceIsolation` le
   vérifie).
2. **Une seule connexion SQLite** (`SetMaxOpenConns(1)`) : fermer un `*sql.Rows` AVANT
   toute autre requête, sinon blocage définitif (pas d'erreur, juste une requête qui ne
   répond plus). `defer rows.Close()` n'est sûr que si rien d'autre ne touche la base
   ensuite dans la fonction.
3. **Écritures : en-tête `X-FC: 1` + Origin vérifiée** (`http.go`), hors chemins publics
   `/s/` et `/d/` et hors requêtes `Bearer`. Le front l'ajoute partout (`api()` et les XHR
   d'envoi). Ne pas ouvrir de CORS.
4. **Le service worker ne met jamais `api/`, `p/`, `s/`, `d/` ni `api-docs` en cache.**
5. **Fichiers servis en `attachment` + CSP `sandbox`**, inline réservé aux types **reconnus
   sur leurs octets** (PNG/JPEG/GIF/WebP, PDF ; la route `raw?inline=1` accepte aussi
   MP4/WebM, audio et texte brut). Jamais de SVG/HTML inline. (La visionneuse PDF de Chrome
   fonctionne sous `sandbox` : ne pas retirer la CSP pour les PDF.)
6. **Données hors de la racine web** (`HOP_DATA_DIR`, `/data` dans le conteneur).
7. Aucun secret versionné : le `.env` et `secrets/` ne doivent jamais être commités.
8. **Jeton d'API = contenu seulement** : une route s'ouvre aux jetons par `apiOrSession`
   (`main.go`) ; `authed` refuse tout en-tête `Authorization`. Jamais de jeton sur compte,
   appareils, appairage, invitations, jetons, SSE, administration. C'est aussi ce qui rend
   sûre la dispense CSRF des requêtes `Bearer` (`http.go`).
9. **Un mail ne contient jamais le mot de passe d'un lien** (lien autoportant, `mail.go`).
10. **Un lien public limité ne sert jamais le fichier sur un GET** (redirection vers la
    page) : les robots d'aperçu des messageries font des GET et consommeraient le lien
    (cf. `share_public.go`). Les en-têtes de fichier passent par `setFileHeaders`, commun
    aux deux chemins.
11. **Le champ `encrypted` est refusé** (`400 encryption_removed`, même à `false`) : ne
    réintroduire aucune trace d'E2EE partiel. La confidentialité en transit repose sur le
    HTTPS du reverse proxy.
12. **Toute évolution du schéma = une nouvelle migration versionnée** dans `db.go`
    (`schemaVersion` +1, fonction `migrateVX(tx)` idempotente, transaction gérée par
    `migrate()`) + mise à jour du schéma de référence. Jamais l'édition d'une migration
    déjà appliquée. L'unicité de l'email repose sur l'index `LOWER(email)` (v3) : ne pas
    la contourner.
13. **Un téléchargement limité ne consomme que s'il va au bout** : ouvrir le fichier
    **avant** de réserver la lecture, retirer les en-têtes Range, mesurer les octets envoyés
    (`countingWriter`) et **rendre** le téléchargement réservé si le flux est interrompu —
    y compris pour le ZIP d'un lot.
14. **Plafond de mails atomique** : passer par `reserveMail`/`releaseMail` (`mail.go`,
    verrou `mailMu`), commun aux liens simples et aux lots ; rendre la place et supprimer
    le lien si le mail ne part pas.
15. **`PUT /api/files/{nom}` valide `linkMax`/`linkTtl` AVANT toute écriture** : un
    paramètre de lien invalide ne doit laisser ni fichier orphelin ni lien aux limites
    nulles.
16. **Mots de passe en bcrypt** (coût 12), comparaison factice sur compte inconnu.

## Pièges rencontrés

- **Page publique rendue après un POST** (`/s/<jeton>/dl`, `/reveal`) : un niveau plus bas
  que `/s/<jeton>`. Chemins TOUJOURS absolus via `{{.Base}}` dans `share.html` (bug vu en
  revue UX).
- **Cache PRG** (`?r=…`) : ne jamais servir une entrée sans revérifier lien, élément, type,
  expiration et `reveal_version` (cf. invariant 13 et `share_public.go`).
- **Dialogues** : ouvrir par `openDialog()` (focus sur le dialogue, pas sur la croix) ;
  toasts en `popover` sinon ils passent sous le fond d'un dialogue modal. Accessibilité :
  `aria-labelledby`, onglets ARIA flèches/Home/End, cibles ≥ 44 px, contraste `--faint`
  ≥ 4,5:1 dans les deux thèmes.
- **Dialogue de partage** : ne crée aucun lien à l'ouverture — création et copie uniquement
  sur clic explicite.
- **Premier lancement sous Windows** : l'antivirus scanne le binaire ~20 s avant qu'il écoute.
- **Chrome piloté (tests UI)** : lancer Chrome avec `--remote-debugging-port=9222` et un
  profil jetable, sinon le MCP chrome-devtools ne se connecte pas.
- **Typographie** : espace insécable avant `: ? !` (`&nbsp;` en HTML, ` ` en JS et Go).
  Jamais par `sed` : dans un remplacement GNU, `\u` met la lettre suivante en majuscule et
  laisse « 00a0 » dans le texte.
- **Presse-papier** : le web n'y met que du texte et du PNG (une image est convertie au
  vol), jamais un fichier (PDF, zip…), et Chrome refuse plus d'un élément par copie. Le
  contenu passe en promesse dans le `ClipboardItem` : Safari exige que `write()` parte dans
  le geste, avant tout `await`.
- **`Origin: null`** : sous `Referrer-Policy: no-referrer`, des navigateurs l'envoient sur
  nos propres POST. Elle est admise (X-FC reste exigé) ; la refuser casserait toutes les
  écritures.
- **ZIP de dossier côté client** (`buildStoreZip`, `transfer.js`) : CRC32 incrémental par
  morceaux de 4 Mio, contenu référencé comme `Blob` — ne pas rebufferiser le zip en mémoire.
