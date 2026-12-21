# Security Policy

État réel de la sécurité de hop (v2, Go + SQLite). Le modèle de menace complet est dans
[docs/SPEC.md](docs/SPEC.md) §8 ; la référence des routes dans [docs/API.md](docs/API.md).

## Architecture de sécurité

- **Authentification** : mots de passe hachés en **bcrypt** (coût 12) — pas d'Argon2id.
  Comparaison factice (faux hash) quand le compte n'existe pas, pour que la durée de
  réponse ne trahisse pas l'existence d'un compte ; message d'erreur unique
  « Identifiant ou mot de passe incorrect ».
- **Email unique, insensible à la casse** : index unique SQLite sur `LOWER(email)`
  (migration v3, qui échoue au démarrage si des doublons existent). La connexion par email
  est donc non ambiguë et deux comptes ne peuvent pas partager une adresse, quelle que soit
  la casse.
- **Sessions & CSRF** : cookies `HttpOnly`, `Secure`, `SameSite=Lax` ; les jetons de
  session ne sont stockés que sous forme de **sha256**. Toute requête d'écriture exige
  l'en-tête `X-FC: 1` **et** une `Origin` valide (l'origine publique, ou `null` que certains
  navigateurs envoient sous `Referrer-Policy: no-referrer`). Aucun CORS n'est ouvert. Les
  pages publiques `/s/` et `/d/` en sont dispensées (aucune session à usurper), de même que
  les requêtes authentifiées par jeton `Bearer` (qu'un site tiers ne peut pas poser sans
  pré-vol CORS).
- **Jetons d'API** : format `fc_…`, affichés une seule fois, stockés **hachés (sha256)**,
  révocables. Portée strictement limitée au **contenu** de l'espace (éléments, textes,
  envois, fichiers, zip, liens, lots, boîtes de dépôt) : ni appareils, ni appairage, ni
  invitations, ni autres jetons, ni compte, ni administration, ni flux temps réel. Les
  routes de session refusent tout en-tête `Authorization`.
- **Révocation** : un changement de mot de passe révoque sessions, jetons d'API et
  appairages en cours — en préservant la session courante quand c'est le propriétaire qui
  agit, en révoquant **tout** quand c'est un administrateur qui réinitialise. La suppression
  d'un espace emporte ses fichiers et son avatar.
- **Limitation de débit** (en mémoire, fenêtre glissante de 15 min) : 10 échecs de
  connexion par IP et 30 par espace ; 10 échecs de mot de passe par lien public et 20 par
  IP ; 30 `404` par IP sur les liens publics et dépôts (jetons courts de 8 caractères) ;
  mauvais jetons d'API comptés par IP ; plafond de 100 mails par espace sur 24 h, réservé
  **atomiquement** (verrou `mailMu`).
- **En-têtes de sécurité** sur toutes les réponses : CSP stricte (`default-src 'self'`,
  `frame-ancestors 'none'`, `base-uri 'self'`, `form-action 'self'`),
  `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`,
  `Referrer-Policy: no-referrer` (le lien d'appairage porte un jeton dans l'URL),
  `X-Robots-Tag: noindex, nofollow`, `Permissions-Policy: camera=(), microphone=(),
  geolocation=()`.
- **Service de fichiers** : tout fichier est servi avec
  `Content-Security-Policy: default-src 'none'; sandbox` et en `attachment` par défaut.
  L'affichage **inline** n'est décidé qu'en **sniffant les premiers octets** du fichier
  (jamais sur le type déclaré) : images PNG/JPEG/GIF/WebP et PDF sur les pages publiques ;
  la route `raw?inline=1` de l'espace accepte en plus MP4/WebM, audio et texte brut.
  **Jamais de SVG ni de HTML inline.** Les téléchargements limités sont servis en entier
  (en-têtes Range retirés), mesurés, et le téléchargement réservé est **rendu** si le flux
  est interrompu ; un fichier absent du disque ne consomme aucune lecture (ouverture avant
  réservation).
- **Conteneur** : image Alpine multi-stage exécutée comme utilisateur non privilégié
  (`uid 10001`), port publié sur `127.0.0.1` uniquement, secrets montés en **fichiers**
  (secret Docker) et non en variables d'environnement (`docker inspect` les afficherait).

## Chiffrement : état réel

- **Pas de chiffrement de bout en bout.** L'E2EE incomplet a été **supprimé** du produit :
  il n'existe plus de champ `encrypted` nulle part (API, schéma, interface).
- **Toute requête JSON contenant ce champ est refusée** avec `400` et le code
  **`encryption_removed`** (même à `false` ou `null`) : ignorer le champ ferait croire à
  l'appelant que ses données sont chiffrées alors qu'elles sont en clair.
- **HTTPS exigé** : la confidentialité en transit repose sur **TLS terminé par le reverse
  proxy** devant l'application (qui écoute en HTTP sur `127.0.0.1:3008`). Des
  configurations de référence sont fournies dans [`deploy/nginx.conf.example`](deploy/nginx.conf.example) ; les cookies de
  session sont `Secure` par défaut (`HOP_COOKIE_SECURE=false` uniquement pour des tests
  locaux en HTTP).
- **Au repos** : fichiers, textes et base SQLite sont stockés **en clair** sur le disque du
  serveur (sinon aperçus, ZIP et accès multi-appareils ne fonctionneraient pas). Protéger
  l'hôte, le disque et les **sauvegardes** en conséquence (voir README, section
  Sauvegarde/Restauration).

## Cache PRG des textes révélés

Après la révélation publique d'un texte limité, le POST redirige vers `GET /s/{jeton}?r=…`
pour qu'un rafraîchissement de page ne reconsomme pas une lecture. Ce cache en mémoire
(10 min) est **revérifié à chaque GET** : existence et état du lien, élément présent et
prêt, type (texte), expiration du lien **et** de l'élément, et égalité de
**`shares.reveal_version`** — colonne incrémentée à chaque modification du lien (PATCH) ou
édition du texte. Conséquences : un lien **révoqué** ou **modifié** ne sert plus l'ancien
texte (404 / page d'état) ; un lien simplement « utilisé » (compteur épuisé) reste
rafraîchissable.

## Modèle de menace et limites

- **L'exploitant du serveur peut lire les données** (pas d'E2EE) : le modèle de confiance
  repose sur l'hébergeur, le reverse proxy HTTPS et la protection du disque.
- **Liens publics (`/s/<jeton>)`** : toute personne ayant le lien (et le mot de passe
  éventuel) accède à l'élément partagé, dans la limite des compteurs. Les jetons font 8
  caractères base62 (~47 bits), protégés par le limiteur de 404.
- **Boîtes de dépôt (`/d/<jeton>)`** : collaboratives by design — toute personne ayant le
  lien (et le mot de passe éventuel) peut **voir, télécharger, ajouter et supprimer** des
  éléments dans la boîte (suppression limitée à ses propres dépôts côté interface, mais le
  filtre serveur porte sur `space_id` **et** `drop_token`). Utiliser une boîte par groupe,
  ou un mot de passe pour les dépôts sensibles.
- **Jeton de lien stocké en clair** en base (choix assumé : l'auteur peut recopier son
  lien) ; la base est dans la même zone de confiance que les fichiers qu'il ouvre.
  Sessions, jetons d'API, invitations et appairages, eux, sont hachés.
- **Limitation de débit en mémoire** : un redémarrage remet les compteurs à zéro (acceptable
  pour une instance unique).

## Signaler une vulnérabilité

Merci de ne pas ouvrir de ticket public pour une faille de sécurité. Utiliser GitHub
Security Advisories (report privé) ou contacter directement le mainteneur.
