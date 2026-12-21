# Contribuer à hop

Merci de votre intérêt ! Ce document décrit comment builder, tester et faire évoluer
**hop** (Go + SQLite + interface web embarquée).

## Prérequis

- **Go 1.26+** (voir `go.mod`).
- **Node.js** (pour les outils de vérification JS, sans aucune dépendance `npm`).
- Facultatif : **Docker** pour builder l'image, **sqlite3** pour inspecter une base.

Aucune étape de build côté frontend : l'interface est en modules ES natifs, embarquée dans
le binaire Go via `go:embed web`.

## Builder et lancer en local

```bash
go build ./cmd/hop                  # compile le binaire (statique : CGO_ENABLED=0)

# Lancer une instance locale de développement (http://127.0.0.1:3008/) :
HOP_DATA_DIR=./data \
HOP_INVITE_CODE=invitation-locale \
HOP_COOKIE_SECURE=false \
HOP_TRUST_PROXY=false \
  go run ./cmd/hop
```

Au premier démarrage avec une base vide et sans `HOP_ADMINS`/`HOP_INVITE_CODE`, le premier
compte créé devient administrateur (zéro-config). Toutes les variables sont documentées
dans [`.env.example`](.env.example) ; chaque `HOP_*` accepte aussi le préfixe historique
`FC_*`.

Image Docker : `docker build -t hop .` à la racine (multi-stage, Alpine, utilisateur non
root `uid 10001`).

## Lancer les tests et vérifications

```bash
go test ./...              # tests d'intégration (app_test.go) + tests de régression (regression_test.go)
go test -race ./...        # même chose avec le détecteur de courses, comme la CI
go test -run TestRegression ./...   # uniquement les tests de régression
go vet ./...               # analyse statique Go
node tools/check-js.mjs    # syntaxe et imports/exports ES de web/assets/*.js
node tools/check-i18n.mjs  # couverture des traductions FR/EN (voir ci-dessous)
```

La CI GitHub (`.github/workflows/ci.yml`) exécute `node tools/check-js.mjs`,
`node tools/check-i18n.mjs`, `go vet ./...` et `go test -race ./...`, puis build et publie
l'image Docker. **Une contribution doit laisser toutes ces vérifications vertes.**

`tools/check-i18n.mjs` vérifie la couverture FR/EN : les 4 pages HTML (`index`, `share`,
`drop`, `api`), les clés passées à `t()`/`armed()`/`plural()`/`tError()` dans les modules
JS, et les libellés rendus par le serveur (motifs). Le français est la langue source :
toute nouvelle chaîne visible doit être une clé exacte du dictionnaire de
`web/assets/i18n.js` (et les erreurs API ont une clé `error.<code>`).

## Conventions de code

- **Français** pour les commentaires, messages d'erreur, libellés de l'interface source et
  la documentation (l'anglais est généré par le dictionnaire i18n).
- **Changements minimaux** : pas de refactoring opportuniste, pas de réforme de style dans
  un correctif. Une évolution = un sujet.
- **Commentaires « pourquoi », pas « quoi »** : expliquer la raison d'une décision (pourquoi
  ce verrou, pourquoi ce refus, pourquoi ce contournement), pas reformuler le code.
- Côté Go : bibliothèque standard autant que possible ; les dépendances se comptent sur les
  doigts (`go.mod`). Côté JS : modules ES natifs, **aucun framework, aucun bundler, aucun
  `node_modules`**.
- Typographie soignée : espace insécable avant `: ? !` en français (jamais de `sed` pour
  insérer `\u00a0`).
- Accessibilité : `aria-labelledby` sur les dialogues, onglets ARIA navigables
  (flèches/Home/End), cibles tactiles ≥ 44 px, contrastes ≥ 4,5:1 dans les deux thèmes.
- Lisez [AGENTS.md](AGENTS.md) (invariants à ne pas casser) et
  [docs/SPEC.md](docs/SPEC.md) (décisions et leur pourquoi) avant de modifier le serveur.

## Ne jamais committer de secrets

- `.env`, `secrets/`, `data/` (base SQLite + fichiers) sont dans `.gitignore` : **ne les
  ajoutez jamais**, même « temporairement ».
- Les clefs de messagerie (Brevo/SMTP) vivent dans des **fichiers secrets** montés dans le
  conteneur, pas dans des variables d'environnement ni dans le code.
- Un jeton d'API, un mot de passe ou une clef qui apparaissent dans un exemple doivent être
  des valeurs factices. En cas de fuite : révoquer/remplacer **avant** de nettoyer
  l'historique.

## Ajouter une migration SQLite

Le schéma suit `PRAGMA user_version` (version courante : **3**, voir `db.go`). Les
migrations sont **transactionnelles et idempotentes** : elles s'exécutent dans une
transaction ouverte par `migrate()`, qui pose ensuite `user_version`.

1. **Incrémenter** `schemaVersion` dans `db.go`.
2. **Ajouter une entrée** dans le slice `migrations` de `migrate()` :
   `{version, nom, run}` avec une nouvelle fonction `migrateVX(tx *sql.Tx) error`.
3. **Écrire la migration idempotente** : vérifier l'existence avant d'agir
   (`columnExists` pour une colonne, `IF NOT EXISTS`/`IF EXISTS` pour index et tables).
   Toute erreur fait échouer la transaction et **empêche le démarrage** avec un message
   nommant la migration — c'est voulu.
4. **Mettre à jour le schéma de référence** (constante `schema` dans `db.go`) pour qu'une
   base neuve aboutisse au même état.
5. **Tester** : base neuve, base en version N-1 migrée, et cas d'échec explicite s'il y a
   lieu (ex. la v3 refuse de démarrer sur des emails dupliqués). Ajouter ou mettre à jour
   un test dans `app_test.go` / `regression_test.go`.

Règles d'or : **ne jamais éditer une migration déjà appliquée** en production (en ajouter
une nouvelle) ; ne jamais supprimer de données sans migration explicite ; une base plus
récente que le binaire est refusée au démarrage, pas rétrogradée.

## Documentation

Toute évolution visible met à jour la documentation correspondante :

- [docs/SPEC.md](docs/SPEC.md) — fonctionnalités, schéma, décisions ;
- [docs/API.md](docs/API.md) — routes, paramètres, codes d'erreur ;
- [SECURITY.md](SECURITY.md) — si la surface ou le modèle de menace changent ;
- [README.md](README.md) / [README.fr.md](README.fr.md) — présentation, installation, exploitation.

## Processus

1. Fourchez, créez une branche, faites des commits atomiques et explicites.
2. Vérifiez localement : `go test ./...`, `go vet ./...`, `node tools/check-js.mjs`,
   `node tools/check-i18n.mjs`.
3. Ouvrez une pull request en décrivant le **pourquoi** du changement ; la CI doit être
   verte.
4. Pas de commit de données d'exécution, de binaires ou de secrets (voir plus haut).
