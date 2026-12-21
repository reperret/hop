package main

// Boîtes de dépôt publiques (/d/<jeton>) : permet à un tiers sans compte de déposer
// du texte ou des fichiers directement dans un espace, sous plafond de taille, validité
// et mot de passe facultatif.

import (
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

type dropLink struct {
	Token       string `json:"token"`
	URL         string `json:"url"`
	Label       string `json:"label"`
	CreatedAt   int64  `json:"createdAt"`
	ExpiresAt   *int64 `json:"expiresAt"`
	MaxBytes    int64  `json:"maxBytes"`
	UsedBytes   int64  `json:"usedBytes"`
	Protected   bool   `json:"protected"`
	NotifyEmail string `json:"notifyEmail,omitempty"`
}

func (a *App) dropURL(tok string) string { return a.cfg.PublicURL + "/d/" + tok }

func (a *App) uniqueDropToken() string {
	for i := 0; i < 10; i++ {
		tok := newShortToken(8)
		var c int
		a.db.QueryRow(`SELECT COUNT(*) FROM drop_links WHERE token = ?`, tok).Scan(&c)
		if c == 0 {
			return tok
		}
	}
	return newToken(12)
}

func (a *App) handleDropCreate(w http.ResponseWriter, r *http.Request, s *session) {
	var in struct {
		Label, TTL, Password, NotifyEmail string
		MaxMB                             int64
	}
	if !readJSON(w, r, &in) {
		return
	}
	label := cleanTitle(in.Label)
	if label == "" {
		label = "Dépôt"
	}
	if in.TTL == "" {
		in.TTL = "7d"
	}
	exp, ok := expiresAt(in.TTL)
	if !ok {
		jsonErr(w, http.StatusBadRequest, "bad_ttl", "Durée de conservation inconnue.")
		return
	}
	exp = a.capExpiry(exp)
	if in.MaxMB <= 0 {
		in.MaxMB = 200
	}
	maxBytes := in.MaxMB << 20
	limit := min(a.cfg.MaxFile, a.cfg.quotaFor(s.Slug))
	if maxBytes > limit {
		maxBytes = limit
	}
	var passHash *string
	if in.Password != "" {
		if len(in.Password) < 6 || len(in.Password) > 72 {
			jsonErr(w, http.StatusBadRequest, "weak_password", "Mot de passe : 6 à 72 caractères.")
			return
		}
		h, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcryptCost)
		if err != nil {
			jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
			return
		}
		hs := string(h)
		passHash = &hs
	}
	notify := ""
	if strings.TrimSpace(in.NotifyEmail) != "" {
		if !a.mailOnFor(s.SpaceID, s.Slug) {
			jsonErr(w, http.StatusForbidden, "mail_off", "L'envoi par mail n'est pas ouvert à cet espace.")
			return
		}
		emails, bad := parseEmails([]string{in.NotifyEmail})
		if bad != "" || len(emails) != 1 {
			jsonErr(w, http.StatusBadRequest, "bad_email", "Adresse d'accusé invalide.")
			return
		}
		notify = emails[0]
	}
	dl := dropLink{
		Token: a.uniqueDropToken(), Label: label, CreatedAt: time.Now().Unix(),
		ExpiresAt: exp, MaxBytes: maxBytes, Protected: passHash != nil, NotifyEmail: notify,
	}
	dl.URL = a.dropURL(dl.Token)
	if _, err := a.db.Exec(`INSERT INTO drop_links (token, space_id, label, created_at, expires_at, max_bytes, pass_hash, notify_email)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		dl.Token, s.SpaceID, dl.Label, dl.CreatedAt, dl.ExpiresAt, dl.MaxBytes, passHash, nullableStr(notify)); err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	svg, _ := qrSVG(dl.URL)
	writeJSON(w, http.StatusCreated, map[string]any{"drop": dl, "svg": svg})
}

func (a *App) handleDropList(w http.ResponseWriter, r *http.Request, s *session) {
	rows, err := a.db.Query(`SELECT dl.token, dl.label, dl.created_at, dl.expires_at, dl.max_bytes,
			(SELECT COALESCE(SUM(i.size), 0) FROM items i WHERE i.drop_token = dl.token),
			dl.pass_hash IS NOT NULL, COALESCE(dl.notify_email, '')
		FROM drop_links dl WHERE dl.space_id = ? AND (dl.expires_at IS NULL OR dl.expires_at > ?) ORDER BY dl.created_at DESC`,
		s.SpaceID, time.Now().Unix())
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	defer rows.Close()
	list := []dropLink{}
	for rows.Next() {
		var dl dropLink
		var exp sql.NullInt64
		if rows.Scan(&dl.Token, &dl.Label, &dl.CreatedAt, &exp, &dl.MaxBytes, &dl.UsedBytes, &dl.Protected, &dl.NotifyEmail) == nil {
			if exp.Valid {
				dl.ExpiresAt = &exp.Int64
			}
			dl.URL = a.dropURL(dl.Token)
			list = append(list, dl)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"drops": list})
}

func (a *App) handleDropRevoke(w http.ResponseWriter, r *http.Request, s *session) {
	tok := r.PathValue("token")
	res, err := a.db.Exec(`DELETE FROM drop_links WHERE token = ? AND space_id = ?`, tok, s.SpaceID)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		jsonErr(w, http.StatusNotFound, "not_found", "Boîte de dépôt introuvable.")
		return
	}
	// Supprimer aussi les éléments reçus dans cette boîte pour éviter les orphelins et libérer le quota.
	type dropChild struct{ id, kind string }
	var children []dropChild
	if rows, err := a.db.Query(`SELECT id, kind FROM items WHERE space_id = ? AND drop_token = ?`, s.SpaceID, tok); err == nil {
		for rows.Next() {
			var c dropChild
			if rows.Scan(&c.id, &c.kind) == nil {
				children = append(children, c)
			}
		}
		rows.Close()
	}
	for _, c := range children {
		_ = a.removeItem(s.SpaceID, c.id, c.kind)
	}
	a.events.publish(s.SpaceID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

/* ---------- Côté public (/d/{token}) ---------- */

type dropRecord struct {
	token, spaceID, slug, label, notifyEmail string
	maxBytes, usedBytes                      int64
	exp                                      sql.NullInt64
	passHash                                 sql.NullString
}

func (a *App) findDrop(tok string) (*dropRecord, string) {
	var d dropRecord
	err := a.db.QueryRow(`SELECT dl.token, dl.space_id, sp.slug, dl.label, dl.max_bytes,
			(SELECT COALESCE(SUM(i.size), 0) FROM items i WHERE i.drop_token = dl.token),
			dl.expires_at, dl.pass_hash, COALESCE(dl.notify_email, '')
		FROM drop_links dl JOIN spaces sp ON sp.id = dl.space_id WHERE dl.token = ?`, tok).
		Scan(&d.token, &d.spaceID, &d.slug, &d.label, &d.maxBytes, &d.usedBytes, &d.exp, &d.passHash, &d.notifyEmail)
	if err != nil {
		return nil, "missing"
	}
	if d.exp.Valid && d.exp.Int64 <= time.Now().Unix() {
		return nil, "expired"
	}
	return &d, "ok"
}

func (a *App) checkDropPass(w http.ResponseWriter, r *http.Request, d *dropRecord, supplied string) bool {
	if !d.passHash.Valid {
		return true
	}
	if supplied == "" {
		supplied = r.Header.Get("X-Drop-Pass")
	}
	linkKey, ipKey := "drop:"+d.token, "dropip:"+a.clientIP(r)
	if !a.limiter.allow(linkKey, maxShareFail) || !a.limiter.allow(ipKey, maxShareIPFail) {
		jsonErr(w, http.StatusTooManyRequests, "too_many", "Trop d'essais. Réessayez dans quelques minutes.")
		return false
	}
	if bcrypt.CompareHashAndPassword([]byte(d.passHash.String), []byte(supplied)) != nil {
		a.limiter.fail(linkKey)
		a.limiter.fail(ipKey)
		jsonErr(w, http.StatusForbidden, "bad_password", "Mot de passe incorrect.")
		return false
	}
	return true
}

// reserveDropBytes calcule la place restante en une requête, sous quotaMu comme l'insertion qui suit.
func (a *App) reserveDropBytes(tok string, size int64) bool {
	var left int64
	err := a.db.QueryRow(`SELECT max_bytes - COALESCE((SELECT SUM(size) FROM items WHERE drop_token = ?), 0)
		FROM drop_links WHERE token = ?`, tok, tok).Scan(&left)
	return err == nil && size <= left
}

type dropView struct {
	Base, V, State, Headline, Message string
	Token, Label, Remaining, MaxSize  string
	MaxBytes, LeftBytes               int64
	Protected                         bool
	Notes                             []string
}

func humanMB(n int64) string {
	if n <= 0 {
		return "0 Mo"
	}
	mb := float64(n) / (1024 * 1024)
	if mb >= 100 && mb == float64(int64(mb)) {
		return fmt.Sprintf("%d Mo", int64(mb))
	}
	s := fmt.Sprintf("%.1f", mb)
	s = strings.TrimSuffix(s, ".0")
	return strings.ReplaceAll(s, ".", ",") + " Mo"
}

func (a *App) handleDropPage(w http.ResponseWriter, r *http.Request) {
	tok := r.PathValue("token")
	ipKey := "share404:" + a.clientIP(r)
	if !a.limiter.allow(ipKey, maxShare404) {
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	d, state := a.findDrop(tok)
	v := dropView{Base: a.cfg.BasePath, V: a.web.version, State: state}
	code := http.StatusOK
	switch state {
	case "missing":
		a.limiter.fail(ipKey)
		code, v.Headline, v.Message = http.StatusNotFound, "Lien introuvable", "Cette boîte de dépôt n'existe pas ou a été fermée."
	case "expired":
		code, v.Headline, v.Message = http.StatusGone, "Lien expiré", "Cette boîte de dépôt n'est plus ouverte."
	case "ok":
		left := max(int64(0), d.maxBytes-d.usedBytes)
		v.Token, v.Label = d.token, d.label
		v.Protected = d.passHash.Valid
		v.MaxBytes, v.LeftBytes = d.maxBytes, left
		v.MaxSize, v.Remaining = humanMB(d.maxBytes), humanMB(left)
		if d.exp.Valid {
			v.Notes = append(v.Notes, "Ouvert jusqu'au "+frDate(d.exp.Int64))
		}
		v.Notes = append(v.Notes, fmt.Sprintf("%s disponibles sur %s", v.Remaining, v.MaxSize))
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	a.web.dropTpl.Execute(w, v)
}

func (a *App) handleDropText(w http.ResponseWriter, r *http.Request) {
	d, state := a.findDrop(r.PathValue("token"))
	if state != "ok" {
		jsonErr(w, http.StatusGone, state, "Boîte de dépôt indisponible.")
		return
	}
	var in struct {
		Text, Name, Author, Note, Password string
	}
	if !readJSON(w, r, &in) {
		return
	}
	if !a.checkDropPass(w, r, d, in.Password) {
		return
	}
	if strings.TrimSpace(in.Text) == "" {
		jsonErr(w, http.StatusBadRequest, "empty", "Texte vide.")
		return
	}
	if len(in.Text) > maxText {
		jsonErr(w, http.StatusRequestEntityTooLarge, "too_large", "Texte trop long (1 Mo maximum).")
		return
	}
	size := int64(len(in.Text))
	s := &session{SpaceID: d.spaceID, Slug: d.slug}
	a.quotaMu.Lock()
	if !a.roomFor(w, s, size) {
		a.quotaMu.Unlock()
		return
	}
	if !a.reserveDropBytes(d.token, size) {
		a.quotaMu.Unlock()
		jsonErr(w, http.StatusRequestEntityTooLarge, "drop_full", "Capacité de cette boîte de dépôt dépassée.")
		return
	}
	title := cleanTitle(in.Name)
	author := cleanTitle(in.Author)
	note := cleanNote(in.Note)
	exp, _ := expiresAt("7d")
	exp = a.capExpiry(exp)
	id := newID()
	_, err := a.db.Exec(`INSERT INTO items (id, space_id, kind, name, body, size, ready, expires_at, drop_token, drop_label, drop_author, drop_note, created_at)
		VALUES (?, ?, 'text', ?, ?, ?, 1, ?, ?, ?, ?, ?, ?)`,
		id, d.spaceID, nullableStr(title), in.Text, size, exp, d.token, d.label, nullableStr(author), nullableStr(note), time.Now().Unix())
	a.quotaMu.Unlock()
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	a.events.publish(d.spaceID)
	if d.notifyEmail != "" {
		go a.sendNotifyMail(d.notifyEmail, title, "déposé", 0, nil)
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "remaining": max(int64(0), d.maxBytes-d.usedBytes-size)})
}

func (a *App) handleDropUploadCreate(w http.ResponseWriter, r *http.Request) {
	d, state := a.findDrop(r.PathValue("token"))
	if state != "ok" {
		jsonErr(w, http.StatusGone, state, "Boîte de dépôt indisponible.")
		return
	}
	var in struct {
		Name, Mime, Author, Note, Password string
		Size                               int64
	}
	if !readJSON(w, r, &in) {
		return
	}
	if !a.checkDropPass(w, r, d, in.Password) {
		return
	}
	s := &session{SpaceID: d.spaceID, Slug: d.slug}
	a.quotaMu.Lock()
	defer a.quotaMu.Unlock()
	if !a.roomFor(w, s, in.Size) {
		return
	}
	if !a.reserveDropBytes(d.token, in.Size) {
		jsonErr(w, http.StatusRequestEntityTooLarge, "drop_full", "Capacité de cette boîte de dépôt dépassée.")
		return
	}
	ctype := normMime(in.Mime)
	id := newID()
	path, err := a.createSparseFile(d.spaceID, id, in.Size)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	exp, _ := expiresAt("7d")
	exp = a.capExpiry(exp)
	author := cleanTitle(in.Author)
	note := cleanNote(in.Note)
	chunks := (in.Size + chunkSize - 1) / chunkSize
	_, err = a.db.Exec(`INSERT INTO items (id, space_id, kind, name, mime, size, ready, chunk_size, chunks, expires_at, drop_token, drop_label, drop_author, drop_note, created_at)
		VALUES (?, ?, 'file', ?, ?, ?, 0, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, d.spaceID, cleanName(in.Name), ctype, in.Size, chunkSize, chunks, exp, d.token, d.label, nullableStr(author), nullableStr(note), time.Now().Unix())
	if err != nil {
		os.Remove(path)
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "chunkSize": chunkSize, "chunks": chunks})
}

// pendingDropUpload : variante de pendingUpload pour le côté public (/d/{token}), qui
// exige en plus que l'élément appartienne à la boîte de dépôt (drop_token).
func (a *App) pendingDropUpload(id, spaceID, dropToken string) (size, cs, chunks int64, ok bool) {
	err := a.db.QueryRow(`SELECT size, chunk_size, chunks FROM items
		WHERE id = ? AND space_id = ? AND drop_token = ? AND kind = 'file' AND ready = 0`, id, spaceID, dropToken).Scan(&size, &cs, &chunks)
	return size, cs, chunks, err == nil && idRe.MatchString(id)
}

func (a *App) handleDropUploadChunk(w http.ResponseWriter, r *http.Request) {
	d, state := a.findDrop(r.PathValue("token"))
	if state != "ok" {
		jsonErr(w, http.StatusGone, state, "Boîte de dépôt indisponible.")
		return
	}
	if !a.checkDropPass(w, r, d, "") {
		return
	}
	id := r.PathValue("id")
	size, cs, chunks, ok := a.pendingDropUpload(id, d.spaceID, d.token)
	if !ok {
		jsonErr(w, http.StatusNotFound, "not_found", "Envoi introuvable ou déjà terminé.")
		return
	}
	a.writeChunk(w, r, d.spaceID, id, size, cs, chunks)
}

func (a *App) handleDropUploadComplete(w http.ResponseWriter, r *http.Request) {
	d, state := a.findDrop(r.PathValue("token"))
	if state != "ok" {
		jsonErr(w, http.StatusGone, state, "Boîte de dépôt indisponible.")
		return
	}
	if !a.checkDropPass(w, r, d, "") {
		return
	}
	id := r.PathValue("id")
	_, _, chunks, ok := a.pendingDropUpload(id, d.spaceID, d.token)
	if !ok {
		jsonErr(w, http.StatusNotFound, "not_found", "Envoi introuvable ou déjà terminé.")
		return
	}
	var got int64
	a.db.QueryRow(`SELECT COUNT(*) FROM chunks WHERE item_id = ?`, id).Scan(&got)
	if got != chunks {
		jsonErr(w, http.StatusConflict, "incomplete", fmt.Sprintf("Il manque %d morceau(x).", chunks-got))
		return
	}
	var name string
	a.db.QueryRow(`SELECT COALESCE(name, '') FROM items WHERE id = ? AND space_id = ? AND drop_token = ?`, id, d.spaceID, d.token).Scan(&name)
	if _, err := a.db.Exec(`UPDATE items SET ready = 1, created_at = ? WHERE id = ? AND drop_token = ?`, time.Now().Unix(), id, d.token); err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	a.db.Exec(`DELETE FROM chunks WHERE item_id = ?`, id)
	a.events.publish(d.spaceID)
	if d.notifyEmail != "" {
		go a.sendNotifyMail(d.notifyEmail, name, "déposé", 0, nil)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id, "remaining": max(int64(0), d.maxBytes-d.usedBytes)})
}

// handleDropItems liste les éléments déjà déposés dans cette boîte (filtrés par drop_token).
func (a *App) handleDropItems(w http.ResponseWriter, r *http.Request) {
	d, state := a.findDrop(r.PathValue("token"))
	if state != "ok" {
		jsonErr(w, http.StatusGone, state, "Boîte de dépôt indisponible.")
		return
	}
	if !a.checkDropPass(w, r, d, "") {
		return
	}
	now := time.Now().Unix()
	rows, err := a.db.Query(`SELECT id, kind, COALESCE(name, ''), COALESCE(body, ''), COALESCE(mime, ''), size, created_at,
			COALESCE(drop_author, ''), COALESCE(drop_note, '')
		FROM items
		WHERE space_id = ? AND drop_token = ? AND ready = 1 AND (expires_at IS NULL OR expires_at > ?)
		ORDER BY created_at DESC, id DESC`, d.spaceID, d.token, now)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	type pubDropItem struct {
		ID        string `json:"id"`
		Kind      string `json:"kind"`
		Name      string `json:"name,omitempty"`
		Text      string `json:"text,omitempty"`
		Mime      string `json:"mime,omitempty"`
		Size      int64  `json:"size"`
		CreatedAt int64  `json:"createdAt"`
		Author      string `json:"author,omitempty"`
		Note        string `json:"note,omitempty"`
		Image       bool   `json:"image,omitempty"`
		Previewable bool   `json:"previewable,omitempty"`
	}
	list := []pubDropItem{}
	for rows.Next() {
		var it pubDropItem
		var text string
		if rows.Scan(&it.ID, &it.Kind, &it.Name, &text, &it.Mime, &it.Size, &it.CreatedAt, &it.Author, &it.Note) == nil {
			if it.Kind == "text" {
				it.Text = text
			} else {
				it.Image = isInlineImage(it.Mime, it.Name)
				it.Previewable = it.Image || isInlinePDF(it.Mime, it.Name)
			}
			list = append(list, it)
		}
	}
	rows.Close()
	left := max(int64(0), d.maxBytes-d.usedBytes)
	writeJSON(w, http.StatusOK, map[string]any{
		"items":     list,
		"usedBytes": d.usedBytes,
		"maxBytes":  d.maxBytes,
		"leftBytes": left,
	})
}

func isInlineImage(mimeType, name string) bool {
	switch strings.ToLower(mimeType) {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return true
	}
	low := strings.ToLower(name)
	return strings.HasSuffix(low, ".png") || strings.HasSuffix(low, ".jpg") ||
		strings.HasSuffix(low, ".jpeg") || strings.HasSuffix(low, ".gif") || strings.HasSuffix(low, ".webp")
}

func isInlinePDF(mimeType, name string) bool {
	return strings.EqualFold(mimeType, "application/pdf") || strings.HasSuffix(strings.ToLower(name), ".pdf")
}

// loadDropFile charge le nom, le mime et la date de création d'un fichier déposé, filtré par
// space_id, drop_token, ready et expiration. La validation de l'id reste chez l'appelant.
func (a *App) loadDropFile(d *dropRecord, id string) (name, mimeType string, createdAt int64, err error) {
	err = a.db.QueryRow(`SELECT COALESCE(name, ''), COALESCE(mime, ''), created_at FROM items
		WHERE id = ? AND space_id = ? AND drop_token = ? AND kind = 'file' AND ready = 1
		  AND (expires_at IS NULL OR expires_at > ?)`,
		id, d.spaceID, d.token, time.Now().Unix()).Scan(&name, &mimeType, &createdAt)
	return
}

// handleDropItemPreview sert la miniature/aperçu d'une image ou d'un PDF déposé dans cette boîte.
func (a *App) handleDropItemPreview(w http.ResponseWriter, r *http.Request) {
	d, state := a.findDrop(r.PathValue("token"))
	if state != "ok" {
		w.WriteHeader(http.StatusGone)
		return
	}
	if !a.checkDropPass(w, r, d, "") {
		return
	}
	id := r.PathValue("id")
	if !idRe.MatchString(id) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	name, mimeType, createdAt, err := a.loadDropFile(d, id)
	if err != nil || (!isInlineImage(mimeType, name) && !isInlinePDF(mimeType, name)) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if r.URL.Query().Get("thumb") == "1" && isInlineImage(mimeType, name) && a.serveThumb(w, r, d.spaceID, id, createdAt) {
		return
	}
	f, err := os.Open(a.filePath(d.spaceID, id))
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	defer f.Close()
	// Le mime déclaré peut mentir : on sniffe les 512 premiers octets et on ne sert en
	// inline que ce qui est réellement une image (png, jpeg, gif, webp) ou un PDF.
	buf := make([]byte, 512)
	n, err := f.Read(buf)
	if err != nil && err != io.EOF {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	detected := http.DetectContentType(buf[:n])
	switch detected {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "application/pdf":
	default:
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	setFileHeaders(w, name, detected, "inline")
	w.Header().Set("Cache-Control", "private, max-age=300")
	http.ServeContent(w, r, name, time.Unix(createdAt, 0), f)
}

// handleDropItemRaw permet à tout participant d'une boîte collaborative de télécharger un fichier déposé.
func (a *App) handleDropItemRaw(w http.ResponseWriter, r *http.Request) {
	d, state := a.findDrop(r.PathValue("token"))
	if state != "ok" {
		w.WriteHeader(http.StatusGone)
		return
	}
	if !a.checkDropPass(w, r, d, "") {
		return
	}
	id := r.PathValue("id")
	if !idRe.MatchString(id) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	name, mimeType, createdAt, err := a.loadDropFile(d, id)
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	f, err := os.Open(a.filePath(d.spaceID, id))
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	defer f.Close()
	setFileHeaders(w, name, mimeType, "attachment")
	http.ServeContent(w, r, name, time.Unix(createdAt, 0), f)
}

// handleDropDelete permet au déposant de supprimer un élément qu'il a déposé via cette boîte.
// Filtre strictement par space_id ET drop_token : aucun autre élément de l'espace n'est atteignable.
func (a *App) handleDropDelete(w http.ResponseWriter, r *http.Request) {
	d, state := a.findDrop(r.PathValue("token"))
	if state != "ok" {
		jsonErr(w, http.StatusGone, state, "Boîte de dépôt indisponible.")
		return
	}
	if !a.checkDropPass(w, r, d, "") {
		return
	}
	id := r.PathValue("id")
	if !idRe.MatchString(id) {
		jsonErr(w, http.StatusNotFound, "not_found", "Élément introuvable.")
		return
	}
	var kind string
	err := a.db.QueryRow(`SELECT kind FROM items WHERE id = ? AND space_id = ? AND drop_token = ?`,
		id, d.spaceID, d.token).Scan(&kind)
	if err != nil {
		jsonErr(w, http.StatusNotFound, "not_found", "Élément introuvable.")
		return
	}
	if err := a.removeItem(d.spaceID, id, kind); err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	a.events.publish(d.spaceID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
