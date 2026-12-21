<p align="center">
  <img src="web/assets/icons/logo.svg" width="84" height="84" alt="hop">
</p>

<h1 align="center">hop</h1>

<p align="center">
  <strong>Transferts rapides et auto-hébergés de fichiers et textes, liens courts et boîtes de dépôt collaboratives entre vos appareils.</strong>
</p>

<p align="center">
  <a href="README.md">English</a> | Français
</p>

<p align="center">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue.svg" alt="Licence MIT"></a>
  <a href="https://github.com/reperret/hop/actions/workflows/ci.yml"><img src="https://github.com/reperret/hop/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <img src="https://img.shields.io/badge/go-1.26+-00ADD8?logo=go&logoColor=white" alt="Go 1.26+">
  <img src="https://img.shields.io/badge/docker-~25%20Mo%20Alpine-2496ED?logo=docker&logoColor=white" alt="Docker ~25 Mo">
  <img src="https://img.shields.io/badge/frontend-modules%20ES%20sans%20build-10D8C4" alt="JS sans build">
  <a href="https://buymeacoffee.com/reperret"><img src="https://img.shields.io/badge/Buy%20Me%20a%20Coffee-reperret-FFDD00?logo=buymeacoffee&logoColor=black" alt="Buy Me a Coffee"></a>
</p>

---

**hop** est un espace auto-hébergé léger, en un seul binaire, qui réunit&nbsp;:
- **Presse-papier et synchronisation de fichiers personnels** (comme PairDrop / LocalSend, via Internet et persistés)
- **Liens de partage publics en un clic** (`/s/...`) avec expiration, limite de téléchargements, mot de passe, note, QR code et notifications par e-mail — pour un élément seul ou un **lot** de plusieurs fichiers
- **Boîtes de dépôt collaboratives (`/d/...`)** permettant à n’importe qui sans compte de vous envoyer des fichiers et des notes

Un seul binaire Go statique + SQLite embarqué + interface web en JavaScript natif.

## Fonctionnalités

- **Notes et fichiers instantanés** — coller (`Ctrl+V`) ou glisser-déposer des fichiers et des dossiers entiers (zippés côté client, CRC32 incrémental, sans mise en mémoire tampon), synchronisés en temps réel via SSE. Édition, renommage, épinglage, recherche, sélection multiple.
- **Envois par morceaux reprenables** — morceaux de 8&nbsp;Mo, 3 envois en parallèle, débit et temps restant en direct, téléchargement ZIP de lot côté serveur (au fil de l’eau).
- **Liens courts en un clic (`/s/...`)** — réglages modifiables sans changer l’URL (expiration, limite de téléchargements, mot de passe, note, QR code, e-mail et accusé de téléchargement facultatifs). Un téléchargement limité interrompu est remboursé&nbsp;; un fichier absent ne consomme aucune lecture. Les textes révélés reposent sur un **cache PRG revérifié**&nbsp;: un lien révoqué ou modifié ne sert jamais d’ancien contenu.
- **Boîtes de dépôt collaboratives (`/d/...`)** — partagez un lien pour que n’importe qui sans compte dépose fichiers ou textes avec pseudo et commentaire&nbsp;; espace consommé calculé en direct, capacité par boîte, mot de passe facultatif.
- **Comptes avec vrai profil** — prénom, nom, e-mail (unique, insensible à la casse) et avatar&nbsp;; connexion par identifiant **ou** par e-mail. Aucun champ postal.
- **Appairage QR dans les deux sens** — connectez votre téléphone depuis votre PC, ou connectez un PC neuf en approuvant son QR code depuis un téléphone déjà connecté.
- **Premier démarrage zéro-config** — sur une instance vierge sans admin ni invitation configurés, le premier compte créé devient automatiquement administrateur, avec tableau de bord **Admin** intégré (KPIs, comptes, disque, quotas en direct, réinitialisation de mot de passe, invitations).
- **API REST complète + `/api-docs` intégré** — automatisable avec jetons `Bearer` révocables (`PUT /api/files/{nom}?share=1`, textes, liens, lots, boîtes de dépôt).
- **Base de code sobre et modulaire** — binaire Go statique unique + SQLite embarqué + modules ES natifs (aucun `node_modules`, aucun bundler), **interface EN / FR avec sélecteur de langue persistant**, thèmes clair et sombre, accessible (onglets et dialogues ARIA, cibles tactiles 44&nbsp;px, contraste 4,5:1), prête en PWA.

## Démarrage rapide (Docker Compose)

```yaml
services:
  hop:
    image: ghcr.io/reperret/hop:latest
    restart: unless-stopped
    ports:
      - "127.0.0.1:3008:3008"
    environment:
      HOP_PUBLIC_URL: https://hop.example.com
    volumes:
      - hop_data:/data

volumes:
  hop_data:
```

```bash
docker compose up -d
```

Ouvrez `https://hop.example.com` (derrière votre reverse proxy, voir ci-dessous) et créez
votre compte administrateur — tout est prêt.

> Pour des tests locaux en HTTP sans HTTPS, ajoutez `HOP_COOKIE_SECURE: "false"` et
> `HOP_PUBLIC_URL: http://localhost:3008`.

Voir [`.env.example`](.env.example) pour toutes les options (e-mail SMTP ou Brevo, domaine
court `HOP_SHORT_URL`, mode démo public `HOP_DEMO=1`, quotas, réserve disque). Chaque
variable `HOP_*` accepte aussi l’ancien préfixe `FC_*`.

## Reverse proxy / HTTPS

**HTTPS est obligatoire.** hop n’a **pas de chiffrement de bout en bout** (l’E2EE incomplet
a été retiré&nbsp;; toute requête JSON contenant un champ `encrypted` est refusée avec
`400 encryption_removed`). La confidentialité en transit repose sur **TLS terminé par votre
reverse proxy**, devant l’application qui écoute sur `127.0.0.1:3008`.

- Définissez `HOP_PUBLIC_URL` sur votre origine publique **HTTPS** (utilisée pour les liens,
  les e-mails et le contrôle `Origin`) et gardez `HOP_TRUST_PROXY=true` pour lire l’IP
  cliente via `X-Real-IP` (limitation de débit).
- Configuration Nginx de référence&nbsp;: [`deploy/nginx.conf.example`](deploy/nginx.conf.example)
  — HSTS, `client_max_body_size 10m` (morceaux de 8&nbsp;Mo), bloc dédié `^~ /api/files/`
  autorisant l’envoi direct jusqu’à 4&nbsp;Go, buffering désactivé (morceaux, téléchargements
  et SSE en flux), timeouts longs.
- Adaptez les noms de domaine, certificats et upstream à votre serveur.

## Sauvegarde & restauration

Tout l’état vit dans le dossier de données (`HOP_DATA_DIR`, `/data` dans le conteneur)&nbsp;:
`flashycopy.sqlite` (la base SQLite en mode WAL), `files/` (fichiers envoyés, un
sous-dossier par espace) et `avatars/` (photos de profil).

**Sauvegarde à froid (la plus simple et strictement cohérente)** — arrêter le service puis copier&nbsp;:

```bash
docker compose stop
cp -a /chemin/vers/data/flashycopy.sqlite* /chemin/vers/sauvegarde/   # + -wal/-shm si présents
cp -a /chemin/vers/data/files /chemin/vers/data/avatars /chemin/vers/sauvegarde/
docker compose start
```

**Sauvegarde à chaud** — la base peut être instantanée à chaud grâce à `.backup` de SQLite
(cohérent même en mode WAL)&nbsp;; copiez aussi `files/` et `avatars/`. `sqlite3` n’est pas
inclus dans l’image&nbsp;: lancez-le sur l’hôte ou via un conteneur jetable&nbsp;:

```bash
docker run --rm -v /chemin/vers/data:/data alpine:3.22 \
  sh -c "apk add -q sqlite && sqlite3 /data/flashycopy.sqlite \".backup '/data/hop-backup.sqlite'\""
```

**Restauration** — arrêtez le service, remplacez le fichier de base ainsi que les dossiers
`files/` et `avatars/`, vérifiez le propriétaire (`uid 10001`, droits `700` sur le dossier
de données), puis redémarrez. Les migrations de schéma (version actuelle&nbsp;: **v3**)
s’exécutent automatiquement au démarrage&nbsp;: une ancienne sauvegarde est migrée vers la
version courante, tandis qu’une base **plus récente que le binaire** est refusée plutôt que
dégradée silencieusement.

## API

Créez un jeton dans **Menu du compte → API**, puis ouvrez `/api-docs` sur votre instance
pour des exemples prêts à copier-coller. Référence écrite&nbsp;: [`docs/API.md`](docs/API.md).

```bash
curl -T rapport.pdf \
  -H "Authorization: Bearer $HOP_TOKEN" \
  "https://hop.example.com/api/files/rapport.pdf?ttl=7d&share=1"
```

## Sécurité

- Mots de passe hachés en **bcrypt** (coût 12), cookies de session `HttpOnly` / `SameSite=Lax` / `Secure`
- **Pas d’E2EE**&nbsp;: HTTPS via reverse proxy obligatoire&nbsp;; l’ancien champ `encrypted` est refusé (`encryption_removed`)
- **CSP** stricte (`default-src 'self'`), protection CSRF (`X-FC` + `Origin`), limitation de débit par IP et par cible
- Fichiers servis en `attachment` avec CSP `sandbox`&nbsp;; aperçu inline réservé aux types **sniffés sur les octets** (PNG/JPEG/GIF/WebP, PDF)
- Jetons de session, d’API, d’invitation et d’appairage stockés **hachés** (SHA-256)&nbsp;; e-mail unique insensible à la casse&nbsp;; cache PRG revérifié à chaque lecture
- Conteneur Alpine non root (`uid 10001`), secrets en fichiers Docker, données hors de toute racine web

Voir [SECURITY.md](SECURITY.md) pour le modèle de menace complet et le signalement de vulnérabilités.

## Documentation

- [README.md](README.md) — version anglaise
- [docs/SPEC.md](docs/SPEC.md) — spécification&nbsp;: fonctionnalités, schéma SQLite v3 et migrations, partages et cache PRG, boîtes de dépôt, e-mail, décisions de sécurité
- [docs/API.md](docs/API.md) — référence de l’API REST
- [SECURITY.md](SECURITY.md) — politique de sécurité et modèle de menace
- [CONTRIBUTING.md](CONTRIBUTING.md) — build, tests, conventions, migrations
- [AGENTS.md](AGENTS.md) — architecture, commandes et invariants (pour contributeurs et agents IA)

## Soutien

Si **hop** vous fait gagner du temps, pensez à laisser une ⭐ sur GitHub ou à m’offrir un café&nbsp;!

<p>
  <a href="https://buymeacoffee.com/reperret">
    <img src="https://img.shields.io/badge/Buy%20Me%20a%20Coffee-reperret-FFDD00?style=for-the-badge&logo=buymeacoffee&logoColor=black" alt="Buy Me a Coffee">
  </a>
</p>

## Licence

[MIT](LICENSE)
