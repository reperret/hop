package main

// Invitations à usage unique. Seuls les espaces administrateurs (FC_ADMINS) en créent ;
// chacune ouvre la création d'UN espace pendant 7 jours, puis ne sert plus. Elles remplacent
// le partage d'un code fixe unique, impossible à retirer à une seule personne. Le code fixe
// FC_INVITE_CODE reste accepté en secours (premier espace, administrateur qui a perdu l'accès).

import (
	"database/sql"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const inviteTTL = 7 * 24 * time.Hour

// Sans 0/O ni 1/I/L : un code se lit et se dicte sans ambiguïté.
const inviteAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

// newInviteCode : 12 caractères tirés uniformément (≈ 59 bits), présentés XXXX-XXXX-XXXX.
func newInviteCode() string {
	s := randomAlphabet(inviteAlphabet, 12)
	return s[:4] + "-" + s[4:8] + "-" + s[8:]
}

// normInvite tolère minuscules, espaces et tirets saisis à la main.
func normInvite(code string) string {
	return strings.Map(func(r rune) rune {
		if r == '-' || r == ' ' {
			return -1
		}
		return r
	}, strings.ToUpper(strings.TrimSpace(code)))
}

func (a *App) inviteURL(code string) string {
	return a.cfg.PublicURL + "/?invite=" + url.QueryEscape(code)
}

// claimInvite réserve une invitation valide, atomiquement (deux inscriptions simultanées
// avec le même code : une seule gagne). Renvoie son id, ou "" si le code ne vaut rien.
func (a *App) claimInvite(code string) string {
	var id string
	err := a.db.QueryRow(`UPDATE invites SET used_at = ?1
		WHERE code_hash = ?2 AND used_at IS NULL AND expires_at > ?1 RETURNING id`,
		time.Now().Unix(), hashToken(normInvite(code))).Scan(&id)
	if err != nil {
		return ""
	}
	return id
}

func (a *App) spaceCount() int {
	var n int
	_ = a.db.QueryRow(`SELECT COUNT(*) FROM spaces`).Scan(&n)
	return n
}

func (a *App) hasDBAdmin() bool {
	var n int
	_ = a.db.QueryRow(`SELECT COUNT(*) FROM spaces WHERE is_admin = 1`).Scan(&n)
	return n > 0
}

// needsSetup est vrai au tout premier démarrage sans configuration d'admins ni code d'invitation :
// le premier espace créé devient automatiquement administrateur.
func (a *App) needsSetup() bool {
	return !a.cfg.DemoMode && a.cfg.InviteCode == "" && len(a.cfg.Admins) == 0 && a.spaceCount() == 0
}

func (a *App) isAdmin(spaceID, slug string) bool {
	if a.cfg.Admins[slug] {
		return true
	}
	var flag int
	return a.db.QueryRow(`SELECT is_admin FROM spaces WHERE id = ?`, spaceID).Scan(&flag) == nil && flag == 1
}

func (a *App) mailOnFor(spaceID, slug string) bool {
	if a.cfg.DemoMode || a.cfg.MailFrom == "" {
		return false
	}
	hasTransport := a.cfg.BrevoKey != "" || a.cfg.SMTPHost != ""
	return hasTransport && a.isAdmin(spaceID, slug)
}

func (a *App) signupOpen() bool {
	return a.cfg.DemoMode || a.cfg.InviteCode != "" || len(a.cfg.Admins) > 0 || a.hasDBAdmin() || a.needsSetup()
}

func (a *App) adminOnly(h authedHandler) http.HandlerFunc {
	return a.authed(func(w http.ResponseWriter, r *http.Request, s *session) {
		if !a.isAdmin(s.SpaceID, s.Slug) {
			jsonErr(w, http.StatusForbidden, "forbidden", "Réservé à l'administrateur.")
			return
		}
		h(w, r, s)
	})
}

type invite struct {
	ID        string `json:"id"`
	Code      string `json:"code,omitempty"` // seulement à la création : la base n'en garde que l'empreinte
	URL       string `json:"url,omitempty"`
	Hint      string `json:"hint"`
	CreatedAt int64  `json:"createdAt"`
	ExpiresAt int64  `json:"expiresAt"`
	UsedAt    *int64 `json:"usedAt"`
	UsedBy    string `json:"usedBy,omitempty"`
}

func (a *App) handleInviteCreate(w http.ResponseWriter, r *http.Request, s *session) {
	code := newInviteCode()
	now := time.Now().Unix()
	inv := invite{ID: newID(), Code: code, URL: a.inviteURL(code), Hint: code[len(code)-4:],
		CreatedAt: now, ExpiresAt: now + int64(inviteTTL/time.Second)}
	if _, err := a.db.Exec(`INSERT INTO invites (id, code_hash, hint, created_by, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?)`, inv.ID, hashToken(normInvite(code)), inv.Hint, s.SpaceID, inv.CreatedAt, inv.ExpiresAt); err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"invite": inv})
}

func (a *App) handleInviteList(w http.ResponseWriter, r *http.Request, s *session) {
	rows, err := a.db.Query(`SELECT id, hint, created_at, expires_at, used_at, COALESCE(used_by, '')
		FROM invites WHERE created_by = ? ORDER BY created_at DESC LIMIT 50`, s.SpaceID)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	defer rows.Close()
	list := []invite{}
	for rows.Next() {
		var inv invite
		var used sql.NullInt64
		if rows.Scan(&inv.ID, &inv.Hint, &inv.CreatedAt, &inv.ExpiresAt, &used, &inv.UsedBy) == nil {
			if used.Valid {
				inv.UsedAt = &used.Int64
			}
			list = append(list, inv)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"invites": list})
}

// handleInviteRevoke annule une invitation pas encore utilisée.
func (a *App) handleInviteRevoke(w http.ResponseWriter, r *http.Request, s *session) {
	res, err := a.db.Exec(`DELETE FROM invites WHERE id = ? AND created_by = ? AND used_at IS NULL`, r.PathValue("id"), s.SpaceID)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		jsonErr(w, http.StatusNotFound, "not_found", "Invitation introuvable ou déjà utilisée.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
