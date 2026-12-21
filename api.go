package main

// API pour les scripts et curl (24/10/2026) : jeton envoyé en « Authorization: Bearer fc_… ».
//
// Un jeton ouvre le CONTENU de son espace (éléments, envois, liens, mails) et rien d'autre :
// ni appareils, ni invitations, ni autres jetons, ni flux temps réel. Sinon un jeton fuité
// permettrait de s'installer durablement dans l'espace. Ces routes-là restent sous authed(),
// qui refuse tout en-tête Authorization.

import (
	"cmp"
	"database/sql"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const tokenPrefix = "fc_"

type apiToken struct {
	ID        string `json:"id"`
	Hint      string `json:"hint"`
	CreatedAt int64  `json:"createdAt"`
	LastUsed  *int64 `json:"lastUsed"`
}

// apiOrSession : jeton d'API si l'en-tête Authorization est présent (le cookie est alors
// ignoré), session d'appareil sinon. Les mauvais jetons comptent dans le limiteur par IP.
func (a *App) apiOrSession(h authedHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if auth == "" {
			a.authed(h)(w, r)
			return
		}
		ipKey := "ip:" + a.clientIP(r)
		if !a.limiter.allow(ipKey, maxLoginFail) {
			jsonErr(w, http.StatusTooManyRequests, "too_many", "Trop d'essais. Réessayez dans quelques minutes.")
			return
		}
		tok, ok := strings.CutPrefix(auth, "Bearer ")
		var s session
		err := a.db.QueryRow(`SELECT t.id, t.space_id, sp.slug FROM api_tokens t JOIN spaces sp ON sp.id = t.space_id
			WHERE t.token_hash = ?`, hashToken(strings.TrimSpace(tok))).Scan(&s.ID, &s.SpaceID, &s.Slug)
		if !ok || err != nil {
			a.limiter.fail(ipKey)
			jsonErr(w, http.StatusUnauthorized, "bad_token", "Jeton d'API invalide ou révoqué.")
			return
		}
		a.db.Exec(`UPDATE api_tokens SET last_used = ? WHERE id = ?`, time.Now().Unix(), s.ID)
		h(w, r, &s)
	}
}

// handleTokenCreate : le jeton n'est rendu qu'ici, la base n'en garde que l'empreinte.
func (a *App) handleTokenCreate(w http.ResponseWriter, r *http.Request, s *session) {
	tok := tokenPrefix + newToken(32)
	t := apiToken{ID: newID(), Hint: tok[len(tok)-4:], CreatedAt: time.Now().Unix()}
	if _, err := a.db.Exec(`INSERT INTO api_tokens (id, token_hash, hint, space_id, created_at) VALUES (?, ?, ?, ?, ?)`,
		t.ID, hashToken(tok), t.Hint, s.SpaceID, t.CreatedAt); err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"token": tok, "info": t})
}

func (a *App) handleTokenList(w http.ResponseWriter, r *http.Request, s *session) {
	rows, err := a.db.Query(`SELECT id, hint, created_at, last_used FROM api_tokens WHERE space_id = ? ORDER BY created_at DESC`, s.SpaceID)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	defer rows.Close()
	list := []apiToken{}
	for rows.Next() {
		var t apiToken
		var used sql.NullInt64
		if rows.Scan(&t.ID, &t.Hint, &t.CreatedAt, &used) == nil {
			if used.Valid {
				t.LastUsed = &used.Int64
			}
			list = append(list, t)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": list})
}

func (a *App) handleTokenRevoke(w http.ResponseWriter, r *http.Request, s *session) {
	res, err := a.db.Exec(`DELETE FROM api_tokens WHERE id = ? AND space_id = ?`, r.PathValue("id"), s.SpaceID)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		jsonErr(w, http.StatusNotFound, "not_found", "Jeton introuvable.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleFilePut reçoit un fichier entier en une requête (`curl -T`), et l'envoie si demandé
// par mail (?to=). L'interface garde l'envoi par morceaux, reprenable ; ici un échec se rejoue.
//
//	PUT /api/files/{nom}?ttl=7d&maxReads=0&to=a@x.fr,b@y.fr&linkTtl=7d&linkMax=0
func (a *App) handleFilePut(w http.ResponseWriter, r *http.Request, s *session) {
	q := r.URL.Query()
	maxReads, err := strconv.ParseInt(cmp.Or(q.Get("maxReads"), "0"), 10, 64)
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "bad_reads", "Limite de téléchargements : 0 (illimité) à 100.")
		return
	}
	exp, reads, ok := a.validLimits(w, cmp.Or(q.Get("ttl"), "7d"), maxReads)
	if !ok {
		return
	}
	// Paramètres du lien validés AVANT toute écriture : un « linkMax » invalide ne doit pas
	// laisser un fichier importé sans lien, ou avec un lien aux limites nulles (bug reproduit).
	var linkExp, linkMax *int64
	wantsLink := q.Get("share") == "1" || len(q["to"]) > 0
	if wantsLink {
		n, err := strconv.ParseInt(cmp.Or(q.Get("linkMax"), "0"), 10, 64)
		if err != nil {
			jsonErr(w, http.StatusBadRequest, "bad_reads", "Limite de téléchargements du lien : 0 (illimité) à 100.")
			return
		}
		if linkExp, linkMax, ok = a.validLimits(w, cmp.Or(q.Get("linkTtl"), cmp.Or(q.Get("ttl"), "7d")), n); !ok {
			return
		}
		if exp != nil && (linkExp == nil || *linkExp > *exp) {
			linkExp = exp // un lien ne survit pas à son élément
		}
	}
	// Destinataires vérifiés AVANT de recevoir le fichier : inutile de le faire monter pour rien.
	var emails []string
	if to := q["to"]; len(to) > 0 {
		var code int
		var kind, msg string
		if emails, code, kind, msg = a.mailCheck(s, to); code != 0 {
			jsonErr(w, code, kind, msg)
			return
		}
	}
	size := r.ContentLength
	if size < 0 {
		jsonErr(w, http.StatusLengthRequired, "length_required", "En-tête Content-Length obligatoire.")
		return
	}
	name := cleanName(r.PathValue("name"))
	ctype := mime.TypeByExtension(strings.ToLower(filepath.Ext(name)))
	if ctype == "" {
		ctype = r.Header.Get("Content-Type")
	}
	if ctype, _, err = mime.ParseMediaType(ctype); err != nil || !mimeRe.MatchString(ctype) {
		ctype = "application/octet-stream"
	}

	a.quotaMu.Lock()
	locked := true
	defer func() {
		if locked {
			a.quotaMu.Unlock()
		}
	}()
	if !a.roomFor(w, s, size) {
		return
	}

	id := newID()
	if err := os.MkdirAll(filepath.Join(a.cfg.DataDir, "files", s.SpaceID), 0o700); err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	f, err := os.OpenFile(a.filePath(s.SpaceID, id), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	// Ligne créée « pas prête » avant la copie : la place est réservée dans le quota pendant
	// l'envoi, et un envoi coupé est effacé par le ménage s'il n'est pas nettoyé ici.
	if _, err := a.db.Exec(`INSERT INTO items (id, space_id, kind, name, mime, size, ready, expires_at, max_reads, created_at)
		VALUES (?, ?, 'file', ?, ?, ?, 0, ?, ?, ?)`, id, s.SpaceID, name, ctype, size, exp, reads, time.Now().Unix()); err != nil {
		f.Close()
		os.Remove(a.filePath(s.SpaceID, id))
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	a.quotaMu.Unlock()
	locked = false
	n, err := io.Copy(f, io.LimitReader(r.Body, size))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil || n != size {
		a.removeItem(s.SpaceID, id, "file")
		jsonErr(w, http.StatusBadRequest, "incomplete", "Fichier reçu incomplet : renvoyez-le.")
		return
	}
	if _, err := a.db.Exec(`UPDATE items SET ready = 1, created_at = ? WHERE id = ? AND space_id = ?`, time.Now().Unix(), id, s.SpaceID); err != nil {
		a.removeItem(s.SpaceID, id, "file")
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	a.events.publish(s.SpaceID)
	out := map[string]any{"id": id, "name": name, "size": size, "expiresAt": exp}
	if len(emails) > 0 {
		rep := a.sendShares(s, id, shareOpts{exp: linkExp, max: linkMax}, emails)
		out["sent"], out["failed"] = rep.Sent, rep.Failed
	} else if q.Get("share") == "1" {
		if sh, err := a.newShare(s.SpaceID, id, shareOpts{exp: linkExp, max: linkMax}, ""); err == nil {
			out["share"] = sh
		}
	}
	writeJSON(w, http.StatusCreated, out)
}
