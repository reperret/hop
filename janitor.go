package main

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// janitor passe chaque minute : éléments expirés, envois abandonnés, sessions et jetons
// d'appairage périmés. C'est lui qui fait respecter la durée de conservation choisie.
func (a *App) janitor(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for ticks := 0; ; ticks++ {
		a.sweep()
		if ticks%360 == 0 {
			a.sweepOrphanFiles()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (a *App) sweep() {
	now := time.Now().Unix()
	rows, err := a.db.Query(`SELECT id, space_id, kind FROM items
		WHERE (pinned = 0 AND expires_at IS NOT NULL AND expires_at <= ?)
		   OR (ready = 0 AND created_at <= ?)
		   OR (drop_token IS NOT NULL AND drop_token NOT IN (SELECT token FROM drop_links))`,
		now, now-int64(staleUpload/time.Second))
	if err != nil {
		log.Printf("ménage : %v", err)
		return
	}
	type dead struct{ id, space, kind string }
	var list []dead
	for rows.Next() {
		var d dead
		if rows.Scan(&d.id, &d.space, &d.kind) == nil {
			list = append(list, d)
		}
	}
	rows.Close() // avant toute autre requête : la base n'a qu'une connexion (cf. openDB)

	touched := map[string]bool{}
	for _, d := range list {
		if err := a.removeItem(d.space, d.id, d.kind); err != nil {
			log.Printf("ménage %s : %v", d.id, err)
			continue
		}
		touched[d.space] = true
	}
	for sp := range touched {
		a.events.publish(sp)
	}
	a.db.Exec(`DELETE FROM sessions WHERE expires_at <= ?`, now)
	a.db.Exec(`DELETE FROM pair_tokens WHERE expires_at <= ?`, now)
	a.db.Exec(`DELETE FROM login_pairs WHERE expires_at <= ?`, now)
	a.db.Exec(`DELETE FROM shares WHERE expires_at <= ?`, now)
	a.db.Exec(`DELETE FROM share_batches WHERE expires_at <= ?`, now)
	a.db.Exec(`DELETE FROM drop_links WHERE expires_at IS NOT NULL AND expires_at <= ?`, now)
	a.db.Exec(`DELETE FROM mail_log WHERE sent_at <= ?`, now-2*86400) // le plafond porte sur 24 h
	if a.cfg.DemoMode {
		cutoff := now - 48*3600
		if rows, err := a.db.Query(`SELECT id FROM spaces sp WHERE is_admin = 0 AND created_at <= ?
			AND COALESCE((SELECT MAX(last_seen) FROM sessions s WHERE s.space_id = sp.id), sp.created_at) <= ?`,
			cutoff, cutoff); err == nil {
			var stale []string
			for rows.Next() {
				var id string
				if rows.Scan(&id) == nil {
					stale = append(stale, id)
				}
			}
			rows.Close()
			for _, id := range stale {
				if _, err := a.db.Exec(`DELETE FROM spaces WHERE id = ?`, id); err == nil {
					_ = a.removeSpaceFiles(id)
				}
			}
		}
	}
	a.limiter.sweep()
	a.reveals.sweep()
	_, _ = a.db.Exec(`PRAGMA wal_checkpoint(PASSIVE)`)
}

// sweepOrphanFiles supprime sur disque les fichiers/miniatures sans entrée en base
// (ex. crash pendant un envoi) et les fichiers .tmp vieux de plus de 15 minutes.
func (a *App) sweepOrphanFiles() {
	filesRoot := filepath.Join(a.cfg.DataDir, "files")
	spaces, err := os.ReadDir(filesRoot)
	if err != nil {
		return
	}
	for _, sp := range spaces {
		if !sp.IsDir() {
			continue
		}
		spaceID := sp.Name()
		spaceDir := filepath.Join(filesRoot, spaceID)
		entries, err := os.ReadDir(spaceDir)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if ent.IsDir() {
				continue
			}
			info, err := ent.Info()
			if err != nil || time.Since(info.ModTime()) < 15*time.Minute {
				continue
			}
			name := ent.Name()
			p := filepath.Join(spaceDir, name)
			if strings.HasSuffix(name, ".tmp") {
				_ = os.Remove(p)
				continue
			}
			itemID := strings.TrimSuffix(name, ".thumb")
			var one int
			if err := a.db.QueryRow(`SELECT 1 FROM items WHERE id = ? AND space_id = ?`, itemID, spaceID).Scan(&one); errors.Is(err, sql.ErrNoRows) {
				_ = os.Remove(p)
			}
		}
		if rem, err := os.ReadDir(spaceDir); err == nil && len(rem) == 0 {
			var one int
			if err := a.db.QueryRow(`SELECT 1 FROM spaces WHERE id = ?`, spaceID).Scan(&one); errors.Is(err, sql.ErrNoRows) {
				_ = os.Remove(spaceDir)
			}
		}
	}
}
