package main

// Appairage : un appareil déjà connecté affiche un QR code qui contient un lien à usage
// unique, valable 5 minutes. Le téléphone qui l'ouvre reçoit sa propre session sur l'espace,
// sans saisir le mot de passe. Chaque session reste visible et révocable dans « Appareils ».

import (
	"crypto/subtle"
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"time"

	"rsc.io/qr"
)

func (a *App) handlePairCreate(w http.ResponseWriter, r *http.Request, s *session) {
	tok := newToken(24)
	exp := time.Now().Add(pairTTL).Unix()
	if _, err := a.db.Exec(`INSERT INTO pair_tokens (token_hash, space_id, expires_at) VALUES (?, ?, ?)`,
		hashToken(tok), s.SpaceID, exp); err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	link := a.cfg.PublicURL + "/p/" + tok
	svg, err := qrSVG(link)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"url": link, "svg": svg, "expiresAt": exp})
}

func (a *App) handlePairUse(w http.ResponseWriter, r *http.Request) {
	h := hashToken(r.PathValue("token"))
	var spaceID string
	var exp int64
	err := a.db.QueryRow(`SELECT space_id, expires_at FROM pair_tokens WHERE token_hash = ?`, h).Scan(&spaceID, &exp)
	a.db.Exec(`DELETE FROM pair_tokens WHERE token_hash = ?`, h) // usage unique, même raté
	if err != nil || exp <= time.Now().Unix() {
		http.Redirect(w, r, a.cfg.BasePath+"/?pair=expired", http.StatusSeeOther)
		return
	}
	if err := a.createSession(w, r, spaceID); err != nil {
		http.Error(w, "Erreur serveur.", http.StatusInternalServerError)
		return
	}
	// L'appareil qui affiche le QR l'apprend aussitôt (il ferme son QR) ; le téléphone, lui,
	// arrive avec ?paired=1 pour confirmer la connexion.
	a.events.publish(spaceID)
	http.Redirect(w, r, a.cfg.BasePath+"/?paired=1", http.StatusSeeOther)
}

// qrSVG dessine le QR code en SVG (un carré par module), noir sur blanc quel que soit le
// thème : un QR clair sur fond sombre se scanne mal.
func qrSVG(text string) (string, error) {
	c, err := qr.Encode(text, qr.M)
	if err != nil {
		return "", err
	}
	const quiet = 4
	n := c.Size + 2*quiet
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" shape-rendering="crispEdges" role="img" aria-label="QR code du lien">`, n, n)
	fmt.Fprintf(&b, `<rect width="%d" height="%d" fill="#fff"/><path fill="#000" d="`, n, n)
	for y := 0; y < c.Size; y++ {
		for x := 0; x < c.Size; x++ {
			if c.Black(x, y) {
				fmt.Fprintf(&b, "M%d %dh1v1h-1z", x+quiet, y+quiet)
			}
		}
	}
	b.WriteString(`"/></svg>`)
	return b.String(), nil
}

type device struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	CreatedAt int64  `json:"createdAt"`
	LastSeen  int64  `json:"lastSeen"`
	Current   bool   `json:"current"`
}

func (a *App) handleDevices(w http.ResponseWriter, r *http.Request, s *session) {
	rows, err := a.db.Query(`SELECT id, label, created_at, last_seen FROM sessions
		WHERE space_id = ? AND expires_at > ? ORDER BY last_seen DESC`, s.SpaceID, time.Now().Unix())
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	defer rows.Close()
	list := []device{}
	for rows.Next() {
		var d device
		if rows.Scan(&d.ID, &d.Label, &d.CreatedAt, &d.LastSeen) == nil {
			d.Current = d.ID == s.ID
			list = append(list, d)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": list})
}

func (a *App) handleRevoke(w http.ResponseWriter, r *http.Request, s *session) {
	id := r.PathValue("id")
	res, err := a.db.Exec(`DELETE FROM sessions WHERE id = ? AND space_id = ?`, id, s.SpaceID)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		jsonErr(w, http.StatusNotFound, "not_found", "Appareil introuvable.")
		return
	}
	if id == s.ID {
		http.SetCookie(w, a.cookie("", -1))
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

/* ---------- Appairage inversé : connecter un PC neuf depuis un téléphone connecté ---------- */

// handlePairRequest : appelé par un navigateur non connecté (page login) pour afficher un QR.
func (a *App) handlePairRequest(w http.ResponseWriter, r *http.Request) {
	ipKey := "pairreq:" + a.clientIP(r)
	if !a.limiter.allow(ipKey, maxLoginFail*2) {
		jsonErr(w, http.StatusTooManyRequests, "too_many", "Trop d'essais. Réessayez dans quelques minutes.")
		return
	}
	id := newToken(16)
	secret := newToken(24)
	exp := time.Now().Add(pairTTL).Unix()
	if _, err := a.db.Exec(`INSERT INTO login_pairs (id, secret_hash, expires_at) VALUES (?, ?, ?)`,
		id, hashToken(secret), exp); err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	link := a.cfg.PublicURL + "/?approve=" + id
	svg, err := qrSVG(link)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "secret": secret, "url": link, "svg": svg, "expiresAt": exp})
}

// handlePairApprove : appelé par le téléphone déjà connecté après scan du QR et confirmation.
func (a *App) handlePairApprove(w http.ResponseWriter, r *http.Request, s *session) {
	var in struct{ ID string }
	if !readJSON(w, r, &in) {
		return
	}
	res, err := a.db.Exec(`UPDATE login_pairs SET space_id = ? WHERE id = ? AND space_id IS NULL AND expires_at > ?`,
		s.SpaceID, strings.TrimSpace(in.ID), time.Now().Unix())
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		jsonErr(w, http.StatusNotFound, "expired", "Demande d'appairage introuvable ou expirée.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handlePairClaim : appelé en boucle courte par le PC en attente de validation.
func (a *App) handlePairClaim(w http.ResponseWriter, r *http.Request) {
	var in struct{ ID, Secret string }
	if !readJSON(w, r, &in) {
		return
	}
	var secretHash string
	var spaceID sql.NullString
	var exp int64
	err := a.db.QueryRow(`SELECT secret_hash, space_id, expires_at FROM login_pairs WHERE id = ?`, in.ID).
		Scan(&secretHash, &spaceID, &exp)
	if err != nil || exp <= time.Now().Unix() {
		a.db.Exec(`DELETE FROM login_pairs WHERE id = ?`, in.ID)
		jsonErr(w, http.StatusGone, "expired", "Code expiré.")
		return
	}
	if subtle.ConstantTimeCompare([]byte(hashToken(in.Secret)), []byte(secretHash)) != 1 {
		jsonErr(w, http.StatusForbidden, "forbidden", "Requête refusée.")
		return
	}
	if !spaceID.Valid {
		writeJSON(w, http.StatusOK, map[string]bool{"pending": true})
		return
	}
	res, _ := a.db.Exec(`DELETE FROM login_pairs WHERE id = ?`, in.ID)
	if n, _ := res.RowsAffected(); n == 0 {
		jsonErr(w, http.StatusGone, "expired", "Code déjà utilisé.")
		return
	}
	if err := a.createSession(w, r, spaceID.String); err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	a.events.publish(spaceID.String)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
