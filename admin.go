package main

// Vue administrateur (réservée aux espaces de FC_ADMINS) :
// liste des espaces, consommation disque, ajustement de quota en direct,
// réinitialisation de mot de passe et suppression d'espace.

import (
	"database/sql"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// spaceQuota renvoie le quota effectif d'un espace : surcharge en base si définie, sinon config.
func (a *App) spaceQuota(spaceID, slug string) int64 {
	var q sql.NullInt64
	if err := a.db.QueryRow(`SELECT quota_bytes FROM spaces WHERE id = ?`, spaceID).Scan(&q); err == nil && q.Valid && q.Int64 > 0 {
		return q.Int64
	}
	return a.cfg.quotaFor(slug)
}

type adminSpace struct {
	ID          string `json:"id"`
	Slug        string `json:"slug"`
	DisplayName string `json:"displayName"`
	Email       string `json:"email,omitempty"`
	CreatedAt   int64  `json:"createdAt"`
	Usage       int64  `json:"usage"`
	Quota       int64  `json:"quota"`
	ItemCount   int64  `json:"itemCount"`
	DeviceCount int64  `json:"deviceCount"`
	LastSeen    *int64 `json:"lastSeen"`
	Admin       bool   `json:"admin"`
	Self        bool   `json:"self"`
}

func (a *App) removeSpaceFiles(spaceID string) error {
	_ = os.Remove(a.avatarPath(spaceID))
	return os.RemoveAll(filepath.Join(a.cfg.DataDir, "files", spaceID))
}

func (a *App) handleAdminSpaces(w http.ResponseWriter, r *http.Request, s *session) {
	rows, err := a.db.Query(`SELECT sp.id, sp.slug, COALESCE(sp.first_name, ''), COALESCE(sp.last_name, ''), COALESCE(sp.email, ''), sp.created_at, sp.quota_bytes, sp.is_admin,
			(SELECT COALESCE(SUM(i.size), 0) FROM items i WHERE i.space_id = sp.id),
			(SELECT COUNT(*) FROM items i WHERE i.space_id = sp.id AND i.ready = 1),
			(SELECT COUNT(*) FROM sessions se WHERE se.space_id = sp.id),
			(SELECT MAX(se.last_seen) FROM sessions se WHERE se.space_id = sp.id)
		FROM spaces sp ORDER BY sp.created_at ASC`)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	list := []adminSpace{}
	var totalUsage int64
	for rows.Next() {
		var sp adminSpace
		var first, last string
		var q, lastSeen sql.NullInt64
		var isAdm int
		if rows.Scan(&sp.ID, &sp.Slug, &first, &last, &sp.Email, &sp.CreatedAt, &q, &isAdm, &sp.Usage, &sp.ItemCount, &sp.DeviceCount, &lastSeen) != nil {
			continue
		}
		sp.DisplayName = displayName(first, last, sp.Slug)
		if q.Valid && q.Int64 > 0 {
			sp.Quota = q.Int64
		} else {
			sp.Quota = a.cfg.quotaFor(sp.Slug)
		}
		if lastSeen.Valid {
			sp.LastSeen = &lastSeen.Int64
		}
		sp.Admin = a.cfg.Admins[sp.Slug] || isAdm == 1
		sp.Self = sp.ID == s.SpaceID
		totalUsage += sp.Usage
		list = append(list, sp)
	}
	rows.Close()
	var freeBytes int64
	if free, ok := diskFree(a.cfg.DataDir); ok {
		freeBytes = free
	}
	now := time.Now().Unix()
	var totalItems, totalDevices, activeShares, totalDownloads, activeDrops, mails24h, active7d int64
	a.db.QueryRow(`SELECT COUNT(*) FROM items WHERE ready = 1`).Scan(&totalItems)
	a.db.QueryRow(`SELECT COUNT(*) FROM sessions WHERE expires_at > ?`, now).Scan(&totalDevices)
	a.db.QueryRow(`SELECT (SELECT COUNT(*) FROM shares WHERE expires_at IS NULL OR expires_at > ?) +
		(SELECT COUNT(*) FROM share_batches WHERE expires_at IS NULL OR expires_at > ?)`, now, now).Scan(&activeShares)
	a.db.QueryRow(`SELECT COALESCE((SELECT SUM(downloads) FROM shares), 0) + COALESCE((SELECT SUM(downloads) FROM share_batches), 0)`).Scan(&totalDownloads)
	a.db.QueryRow(`SELECT COUNT(*) FROM drop_links WHERE expires_at IS NULL OR expires_at > ?`, now).Scan(&activeDrops)
	a.db.QueryRow(`SELECT COUNT(*) FROM mail_log WHERE sent_at > ?`, now-86400).Scan(&mails24h)
	a.db.QueryRow(`SELECT COUNT(DISTINCT space_id) FROM sessions WHERE last_seen > ?`, now-7*86400).Scan(&active7d)

	mailMode := "Désactivé"
	if !a.cfg.DemoMode && a.cfg.MailFrom != "" {
		if a.cfg.BrevoKey != "" {
			mailMode = "Brevo API"
		} else if a.cfg.SMTPHost != "" {
			mailMode = "SMTP"
		}
	}
	uptime := int64(time.Since(a.startedAt).Seconds())
	if uptime < 0 {
		uptime = 0
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"spaces":      list,
		"totalUsage":  totalUsage,
		"diskFree":    freeBytes,
		"diskReserve": a.cfg.DiskReserve,
		"kpis": map[string]any{
			"spaces":         len(list),
			"active7d":       active7d,
			"totalItems":     totalItems,
			"totalDevices":   totalDevices,
			"activeShares":   activeShares,
			"totalDownloads": totalDownloads,
			"activeDrops":    activeDrops,
			"mails24h":       mails24h,
			"mailMode":       mailMode,
			"uptimeSec":      uptime,
		},
	})
}

func (a *App) handleAdminPatchSpace(w http.ResponseWriter, r *http.Request, s *session) {
	id := r.PathValue("id")
	var slug string
	if err := a.db.QueryRow(`SELECT slug FROM spaces WHERE id = ?`, id).Scan(&slug); err != nil {
		jsonErr(w, http.StatusNotFound, "not_found", "Espace introuvable.")
		return
	}
	var in struct {
		QuotaMB  *int64  `json:"quotaMB"`
		Password *string `json:"password"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.QuotaMB != nil {
		if *in.QuotaMB < 10 || *in.QuotaMB > 100*1024 {
			jsonErr(w, http.StatusBadRequest, "bad_quota", "Quota : entre 10 Mo et 100 Go.")
			return
		}
		if _, err := a.db.Exec(`UPDATE spaces SET quota_bytes = ? WHERE id = ?`, (*in.QuotaMB)<<20, id); err != nil {
			jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
			return
		}
	}
	if in.Password != nil && *in.Password != "" {
		if len(*in.Password) < 10 || len(*in.Password) > 72 {
			jsonErr(w, http.StatusBadRequest, "weak_password", "Mot de passe : 10 à 72 caractères.")
			return
		}
		h, err := bcrypt.GenerateFromPassword([]byte(*in.Password), bcryptCost)
		if err != nil {
			jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
			return
		}
		if _, err := a.db.Exec(`UPDATE spaces SET pass_hash = ? WHERE id = ?`, string(h), id); err != nil {
			jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
			return
		}
		if err := a.revokeSpaceAccess(id, ""); err != nil {
			jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
			return
		}
	}
	a.events.publish(id)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) handleAdminDeleteSpace(w http.ResponseWriter, r *http.Request, s *session) {
	id := r.PathValue("id")
	if id == s.SpaceID {
		jsonErr(w, http.StatusBadRequest, "self_delete", "Impossible de supprimer votre propre espace administrateur.")
		return
	}
	res, err := a.db.Exec(`DELETE FROM spaces WHERE id = ?`, id)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		jsonErr(w, http.StatusNotFound, "not_found", "Espace introuvable.")
		return
	}
	if err := a.removeSpaceFiles(id); err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
