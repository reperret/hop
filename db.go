package main

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"

	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS spaces (
	id          TEXT PRIMARY KEY,
	slug        TEXT NOT NULL UNIQUE,
	pass_hash   TEXT NOT NULL,
	quota_bytes INTEGER,                    -- NULL = valeur de HOP_QUOTAS / HOP_SPACE_QUOTA_MB
	is_admin    INTEGER NOT NULL DEFAULT 0, -- 1 = administrateur (premier espace zéro-config)
	first_name  TEXT,
	last_name   TEXT,
	email       TEXT,
	has_avatar  INTEGER NOT NULL DEFAULT 0,
	created_at  INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS sessions (
	token_hash TEXT PRIMARY KEY,          -- sha256 du jeton du cookie : la base seule ne permet pas de se connecter
	id         TEXT NOT NULL UNIQUE,      -- identifiant public, pour lister et révoquer un appareil
	space_id   TEXT NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
	label      TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	last_seen  INTEGER NOT NULL,
	expires_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS items (
	id         TEXT PRIMARY KEY,
	space_id   TEXT NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
	kind       TEXT NOT NULL CHECK (kind IN ('text', 'file')),
	body       TEXT,
	name       TEXT,
	mime       TEXT,
	size       INTEGER NOT NULL DEFAULT 0,
	ready      INTEGER NOT NULL DEFAULT 1,  -- 0 tant qu'un fichier n'a pas reçu tous ses morceaux
	chunk_size INTEGER NOT NULL DEFAULT 0,
	chunks     INTEGER NOT NULL DEFAULT 0,
	expires_at INTEGER,                     -- NULL = sans limite
	max_reads  INTEGER,                     -- NULL = téléchargements illimités ; 1 = usage unique
	reads      INTEGER NOT NULL DEFAULT 0,
	pinned     INTEGER NOT NULL DEFAULT 0,  -- 1 = épinglé (en haut, hors expiration et hors « Vider »)
	drop_token  TEXT,                        -- boîte de dépôt d'origine (permet au déposant de supprimer son envoi)
	drop_label  TEXT,                        -- nom de la boîte au moment du dépôt
	drop_author TEXT,                        -- pseudo saisi par le déposant
	drop_note   TEXT,                        -- commentaire facultatif du déposant
	created_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS items_space ON items(space_id, created_at DESC);
CREATE TABLE IF NOT EXISTS chunks (
	item_id TEXT NOT NULL REFERENCES items(id) ON DELETE CASCADE,
	idx     INTEGER NOT NULL,
	PRIMARY KEY (item_id, idx)
);
-- Liens publics. Le jeton est gardé en clair (et non haché comme les sessions) pour que
-- l'auteur puisse recopier son lien plus tard ; la base est de toute façon dans la même zone
-- de confiance que les fichiers qu'il ouvre.
CREATE TABLE IF NOT EXISTS shares (
	token         TEXT PRIMARY KEY,
	item_id       TEXT NOT NULL REFERENCES items(id) ON DELETE CASCADE,
	space_id      TEXT NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
	created_at    INTEGER NOT NULL,
	expires_at    INTEGER,              -- NULL = tant que l'élément existe
	max_downloads INTEGER,              -- NULL = illimité ; 1 = usage unique
	downloads     INTEGER NOT NULL DEFAULT 0,
	pass_hash     TEXT,                 -- bcrypt ; NULL = pas de mot de passe
	email         TEXT,                 -- destinataire quand le lien a été envoyé par mail
	note          TEXT,                 -- note facultative affichée sur /s/ et dans le mail
	notify_email  TEXT,                 -- adresse prévenue au téléchargement (si mail activé)
	reveal_version INTEGER NOT NULL DEFAULT 0 -- incrémenté à chaque modification : invalide les URL PRG déjà émises
);
CREATE INDEX IF NOT EXISTS shares_item ON shares(item_id);
-- Lots multi-éléments partagés sur un seul lien /s/ (table distincte pour compatibilité SQLite).
CREATE TABLE IF NOT EXISTS share_batches (
	token         TEXT PRIMARY KEY,
	space_id      TEXT NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
	created_at    INTEGER NOT NULL,
	expires_at    INTEGER,
	max_downloads INTEGER,
	downloads     INTEGER NOT NULL DEFAULT 0,
	pass_hash     TEXT,
	email         TEXT,
	note          TEXT,
	notify_email  TEXT
);
CREATE TABLE IF NOT EXISTS share_batch_items (
	batch_token TEXT NOT NULL REFERENCES share_batches(token) ON DELETE CASCADE,
	item_id     TEXT NOT NULL REFERENCES items(id) ON DELETE CASCADE,
	PRIMARY KEY (batch_token, item_id)
);
CREATE INDEX IF NOT EXISTS share_batch_items_item ON share_batch_items(item_id);
CREATE TABLE IF NOT EXISTS share_downloads (
	id        INTEGER PRIMARY KEY AUTOINCREMENT,
	token     TEXT NOT NULL,
	space_id  TEXT NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
	at        INTEGER NOT NULL,
	device    TEXT NOT NULL DEFAULT '',
	ip        TEXT NOT NULL DEFAULT '',
	item_name TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS share_downloads_token ON share_downloads(token, at DESC);
-- Boîtes de dépôt publiques (/d/<jeton>) : un tiers dépose texte ou fichiers dans l'espace.
CREATE TABLE IF NOT EXISTS drop_links (
	token        TEXT PRIMARY KEY,
	space_id     TEXT NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
	label        TEXT NOT NULL,
	created_at   INTEGER NOT NULL,
	expires_at   INTEGER,
	max_bytes    INTEGER NOT NULL,
	pass_hash    TEXT,
	notify_email TEXT
);
CREATE INDEX IF NOT EXISTS drop_links_space ON drop_links(space_id, created_at DESC);
-- Jetons d'API (24/10/2026) : « Authorization: Bearer fc_… », pour curl et les scripts.
CREATE TABLE IF NOT EXISTS api_tokens (
	id         TEXT PRIMARY KEY,
	token_hash TEXT NOT NULL UNIQUE,    -- sha256 : le jeton n'est affiché qu'une fois, à sa création
	hint       TEXT NOT NULL,           -- 4 derniers caractères, pour s'y retrouver dans la liste
	space_id   TEXT NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
	created_at INTEGER NOT NULL,
	last_used  INTEGER
);
-- Mails envoyés, pour le plafond quotidien. À part des liens : un lien révoqué ou expiré
-- disparaît, et rendrait sa place dans le plafond.
CREATE TABLE IF NOT EXISTS mail_log (
	space_id TEXT NOT NULL,
	sent_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS mail_log_space ON mail_log(space_id, sent_at);
-- Invitations à usage unique, créées par un espace administrateur (FC_ADMINS).
CREATE TABLE IF NOT EXISTS invites (
	id         TEXT PRIMARY KEY,
	code_hash  TEXT NOT NULL UNIQUE,    -- sha256 du code normalisé : un code est un sésame
	hint       TEXT NOT NULL,           -- 4 derniers caractères, pour s'y retrouver dans la liste
	created_by TEXT NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
	created_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL,
	used_at    INTEGER,
	used_by    TEXT                     -- nom de l'espace créé (texte : survit à sa suppression)
);
CREATE TABLE IF NOT EXISTS pair_tokens (
	token_hash TEXT PRIMARY KEY,
	space_id   TEXT NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
	expires_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS login_pairs (
	id          TEXT PRIMARY KEY,
	secret_hash TEXT NOT NULL,
	space_id    TEXT REFERENCES spaces(id) ON DELETE CASCADE,
	expires_at  INTEGER NOT NULL
);
`

// openDB ouvre la base avec UNE seule connexion : les écritures sont ainsi sérialisées sans
// « database is locked ». Contrepartie : ne jamais lancer une requête pendant qu'un *sql.Rows
// est encore ouvert, sinon l'appel attend une connexion qui ne se libérera jamais.
func openDB(path string) (*sql.DB, error) {
	dsn := "file:" + filepath.ToSlash(path) +
		"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

const schemaVersion = 3

// migrate applique des migrations transactionnelles et idempotentes. Le schéma ci-dessus
// décrit une base neuve ; les migrations ci-dessous mettent à niveau les bases existantes.
func migrate(db *sql.DB) error {
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if version > schemaVersion {
		return fmt.Errorf("base SQLite version %d plus récente que le binaire (%d)", version, schemaVersion)
	}
	migrations := []struct {
		version int
		name    string
		run     func(*sql.Tx) error
	}{
		{1, "colonnes historiques", migrateV1},
		{2, "retrait E2EE, adresse postale et compteur de dépôt mort", migrateV2},
		{3, "unicité des emails", migrateV3},
	}
	for _, m := range migrations {
		if version >= m.version {
			continue
		}
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if err := m.run(tx); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("migration %d (%s) : %w", m.version, m.name, err)
		}
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, m.version)); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		version = m.version
	}
	return nil
}

func columnExists(tx *sql.Tx, table, column string) (bool, error) {
	var n int
	err := tx.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, table, column).Scan(&n)
	return n > 0, err
}

func migrateV1(tx *sql.Tx) error {
	for _, m := range []struct{ table, column, def string }{
		{"shares", "pass_hash", "TEXT"},
		{"shares", "email", "TEXT"},
		{"shares", "note", "TEXT"},
		{"shares", "notify_email", "TEXT"},
		{"shares", "reveal_version", "INTEGER NOT NULL DEFAULT 0"},
		{"items", "pinned", "INTEGER NOT NULL DEFAULT 0"},
		{"items", "drop_token", "TEXT"},
		{"items", "drop_label", "TEXT"},
		{"items", "drop_author", "TEXT"},
		{"items", "drop_note", "TEXT"},
		{"spaces", "quota_bytes", "INTEGER"},
		{"spaces", "is_admin", "INTEGER NOT NULL DEFAULT 0"},
		{"spaces", "first_name", "TEXT"},
		{"spaces", "last_name", "TEXT"},
		{"spaces", "email", "TEXT"},
		{"spaces", "has_avatar", "INTEGER NOT NULL DEFAULT 0"},
	} {
		exists, err := columnExists(tx, m.table, m.column)
		if err != nil {
			return err
		}
		if !exists {
			if _, err := tx.Exec("ALTER TABLE " + m.table + " ADD COLUMN " + m.column + " " + m.def); err != nil {
				return err
			}
		}
	}
	for _, idx := range []string{
		`CREATE INDEX IF NOT EXISTS items_drop ON items(drop_token) WHERE drop_token IS NOT NULL`,
		`CREATE INDEX IF NOT EXISTS items_expires ON items(expires_at) WHERE expires_at IS NOT NULL`,
	} {
		if _, err := tx.Exec(idx); err != nil {
			return err
		}
	}
	return nil
}

func migrateV2(tx *sql.Tx) error {
	for _, m := range []struct{ table, column string }{
		{"items", "encrypted"},
		{"drop_links", "used_bytes"},
		{"spaces", "address"},
		{"spaces", "postal_code"},
		{"spaces", "city"},
	} {
		exists, err := columnExists(tx, m.table, m.column)
		if err != nil {
			return err
		}
		if exists {
			if _, err := tx.Exec("ALTER TABLE " + m.table + " DROP COLUMN " + m.column); err != nil {
				return err
			}
		}
	}
	return nil
}

func migrateV3(tx *sql.Tx) error {
	var duplicate string
	err := tx.QueryRow(`SELECT LOWER(email) FROM spaces
		WHERE email IS NOT NULL AND email <> ''
		GROUP BY LOWER(email) HAVING COUNT(*) > 1 LIMIT 1`).Scan(&duplicate)
	if err == nil {
		return fmt.Errorf("email dupliqué %q : corriger les comptes concernés avant de relancer", duplicate)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if _, err := tx.Exec(`DROP INDEX IF EXISTS spaces_email`); err != nil {
		return err
	}
	_, err = tx.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS spaces_email_unique
		ON spaces(LOWER(email)) WHERE email IS NOT NULL AND email <> ''`)
	return err
}
