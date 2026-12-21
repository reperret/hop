package main

import (
	"archive/zip"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

/* ---------- Côté public ---------- */

type sharedItem struct {
	token, itemID, spaceID, kind, name, mime, text, note, notifyEmail string
	size, downloads, revealVersion                                    int64
	exp, max                                                          sql.NullInt64
	passHash                                                          sql.NullString
}

type batchItem struct {
	ID, Kind, Name, Mime, Text string
	Size                       int64
	HumanSize                  string
	CreatedAt                  int64
}

type sharedBatch struct {
	token, spaceID, note, notifyEmail string
	downloads                         int64
	exp, max                          sql.NullInt64
	passHash                          sql.NullString
	items                             []batchItem
	totalSize                         int64
}

// findShare renvoie le lien et son état : "ok", "used", "expired" ou "missing".
func (a *App) findShare(tok string) (*sharedItem, string) {
	var it sharedItem
	var itemExp sql.NullInt64
	err := a.db.QueryRow(`SELECT sh.token, sh.item_id, sh.space_id, sh.downloads, sh.expires_at, sh.max_downloads,
			sh.pass_hash, COALESCE(sh.note, ''), COALESCE(sh.notify_email, ''), sh.reveal_version,
			i.kind, COALESCE(i.name, ''), COALESCE(i.mime, ''), COALESCE(i.body, ''), i.size, i.expires_at
		FROM shares sh JOIN items i ON i.id = sh.item_id
		WHERE sh.token = ? AND i.ready = 1`, tok).
		Scan(&it.token, &it.itemID, &it.spaceID, &it.downloads, &it.exp, &it.max,
			&it.passHash, &it.note, &it.notifyEmail, &it.revealVersion,
			&it.kind, &it.name, &it.mime, &it.text, &it.size, &itemExp)
	if err != nil {
		return nil, "missing"
	}
	now := time.Now().Unix()
	if (it.exp.Valid && it.exp.Int64 <= now) || (itemExp.Valid && itemExp.Int64 <= now) {
		return nil, "expired"
	}
	if it.max.Valid && it.downloads >= it.max.Int64 {
		// L'élément est renvoyé avec l'état « used » : le cache PRG doit pouvoir vérifier
		// sa version pour servir un rafraîchissement de révélation.
		return &it, "used"
	}
	return &it, "ok"
}

// findBatch renvoie le lot et son état. withText ne charge le corps des textes que pour le
// téléchargement du ZIP : la page du lot n'affiche que noms et tailles.
func (a *App) findBatch(tok string, withText bool) (*sharedBatch, string) {
	var b sharedBatch
	err := a.db.QueryRow(`SELECT token, space_id, downloads, expires_at, max_downloads, pass_hash,
			COALESCE(note, ''), COALESCE(notify_email, '')
		FROM share_batches WHERE token = ?`, tok).
		Scan(&b.token, &b.spaceID, &b.downloads, &b.exp, &b.max, &b.passHash, &b.note, &b.notifyEmail)
	if err != nil {
		return nil, "missing"
	}
	now := time.Now().Unix()
	if b.exp.Valid && b.exp.Int64 <= now {
		return nil, "expired"
	}
	if b.max.Valid && b.downloads >= b.max.Int64 {
		return nil, "used"
	}
	bodyCol := "''" // pas de corps de texte chargé pour la simple page du lot
	if withText {
		bodyCol = "COALESCE(i.body, '')"
	}
	rows, err := a.db.Query(`SELECT i.id, i.kind, COALESCE(i.name, ''), COALESCE(i.mime, ''), `+bodyCol+`, i.size, i.created_at
		FROM share_batch_items sbi JOIN items i ON i.id = sbi.item_id
		WHERE sbi.batch_token = ? AND i.ready = 1 AND (i.pinned = 1 OR i.expires_at IS NULL OR i.expires_at > ?)
		ORDER BY i.created_at DESC`, tok, now)
	if err != nil {
		return nil, "missing"
	}
	for rows.Next() {
		var bi batchItem
		if rows.Scan(&bi.ID, &bi.Kind, &bi.Name, &bi.Mime, &bi.Text, &bi.Size, &bi.CreatedAt) == nil {
			if bi.Kind == "text" && bi.Name == "" {
				bi.Name = "Texte"
			}
			bi.HumanSize = humanSize(bi.Size)
			b.totalSize += bi.Size
			b.items = append(b.items, bi)
		}
	}
	rows.Close()
	if len(b.items) == 0 {
		return nil, "expired"
	}
	return &b, "ok"
}

// consumeShare réserve un téléchargement d'un lien limité, atomiquement.
func (a *App) consumeShare(tok string) bool {
	res, err := a.db.Exec(`UPDATE shares SET downloads = downloads + 1
		WHERE token = ? AND max_downloads IS NOT NULL AND downloads < max_downloads`, tok)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n == 1
}

func (a *App) consumeBatch(tok string) bool {
	res, err := a.db.Exec(`UPDATE share_batches SET downloads = downloads + 1
		WHERE token = ? AND max_downloads IS NOT NULL AND downloads < max_downloads`, tok)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n == 1
}

type shareView struct {
	// Base : chemins ABSOLUS dans la page. Elle est aussi rendue en réponse à un POST sur
	// /s/<jeton>/dl ou /reveal, un niveau plus bas : des chemins relatifs y casseraient la
	// feuille de style et l'action du formulaire (bug vu en revue UX, 21/10/2026).
	Base                        string
	V, State, Headline, Message string
	Token, Name, Text, Size     string
	Note                        string
	IsText, Limited, ShowText   bool
	Once, Protected             bool
	CanPreview                  bool
	IsBatch                     bool
	BatchItems                  []batchItem
	Error                       string // mauvais mot de passe, trop d'essais
	Notes                       []string
}

func isImageMime(m string) bool {
	return m == "image/png" || m == "image/jpeg" || m == "image/gif" || m == "image/webp"
}

// checkSharePassword vérifie le mot de passe d'un lien protégé AVANT tout décompte : un
// mauvais mot de passe ne consomme jamais un lien limité. Répond lui-même en cas de refus.
func (a *App) checkSharePassword(w http.ResponseWriter, r *http.Request, it *sharedItem) bool {
	if !it.passHash.Valid {
		return true
	}
	linkKey, ipKey := "share:"+it.token, "shareip:"+a.clientIP(r)
	if !a.limiter.allow(linkKey, maxShareFail) || !a.limiter.allow(ipKey, maxShareIPFail) {
		a.renderShareWith(w, it, http.StatusTooManyRequests, "Trop d'essais. Réessayez dans quelques minutes.")
		return false
	}
	if bcrypt.CompareHashAndPassword([]byte(it.passHash.String), []byte(r.FormValue("password"))) != nil {
		a.limiter.fail(linkKey)
		a.limiter.fail(ipKey)
		a.renderShareWith(w, it, http.StatusForbidden, "Mot de passe incorrect.")
		return false
	}
	return true
}

func (a *App) checkBatchPassword(w http.ResponseWriter, r *http.Request, b *sharedBatch) bool {
	if !b.passHash.Valid {
		return true
	}
	linkKey, ipKey := "share:"+b.token, "shareip:"+a.clientIP(r)
	if !a.limiter.allow(linkKey, maxShareFail) || !a.limiter.allow(ipKey, maxShareIPFail) {
		a.renderBatchView(w, b, "ok", http.StatusTooManyRequests, "Trop d'essais. Réessayez dans quelques minutes.")
		return false
	}
	if bcrypt.CompareHashAndPassword([]byte(b.passHash.String), []byte(r.FormValue("password"))) != nil {
		a.limiter.fail(linkKey)
		a.limiter.fail(ipKey)
		a.renderBatchView(w, b, "ok", http.StatusForbidden, "Mot de passe incorrect.")
		return false
	}
	return true
}

var shareStates = map[string]struct {
	code              int
	headline, message string
}{
	"missing": {http.StatusNotFound, "Lien introuvable", "Ce lien n'existe pas ou a été retiré par la personne qui l'a partagé."},
	"expired": {http.StatusGone, "Lien expiré", "Ce lien n'est plus valable."},
	"used":    {http.StatusGone, "Lien déjà utilisé", "Ce lien permettait un nombre limité de téléchargements : ils ont tous été faits."},
}

func (a *App) renderShare(w http.ResponseWriter, it *sharedItem, state string, revealed bool) {
	a.renderShareView(w, it, state, revealed, 0, "")
}

// renderShareWith réaffiche la page d'un lien valide avec un message d'erreur.
func (a *App) renderShareWith(w http.ResponseWriter, it *sharedItem, code int, msg string) {
	a.renderShareView(w, it, "ok", false, code, msg)
}

func (a *App) shareNotes(it *sharedItem, revealed bool) []string {
	var notes []string
	if it.exp.Valid {
		notes = append(notes, "Disponible jusqu'au "+frDate(it.exp.Int64))
	}
	limited := it.max.Valid
	once := limited && it.max.Int64 == 1
	if limited && !(once && it.kind != "text" && !revealed) {
		notes = append(notes, leftLabel(it.kind, it.max.Int64-it.downloads, it.max.Int64))
	}
	return notes
}

func (a *App) renderShareView(w http.ResponseWriter, it *sharedItem, state string, revealed bool, code int, msg string) {
	v := shareView{Base: a.cfg.BasePath, V: a.web.version, State: state, Error: msg}
	if code == 0 {
		code = http.StatusOK
	}
	if st, ok := shareStates[state]; ok {
		code, v.Headline, v.Message = st.code, st.headline, st.message
	}
	if it != nil && state == "ok" {
		v.Token, v.Name, v.Size, v.Note = it.token, it.name, humanSize(it.size), it.note
		v.IsText, v.Limited, v.Protected = it.kind == "text", it.max.Valid, it.passHash.Valid
		v.Once = it.max.Valid && it.max.Int64 == 1
		v.CanPreview = !v.IsText && !v.Limited && !v.Protected && isImageMime(it.mime)
		if v.IsText && (revealed || (!v.Limited && !v.Protected)) {
			v.ShowText, v.Text = true, it.text
		}
		v.Notes = a.shareNotes(it, revealed)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	a.web.shareTpl.Execute(w, v)
}

func (a *App) renderBatchView(w http.ResponseWriter, b *sharedBatch, state string, code int, msg string) {
	v := shareView{Base: a.cfg.BasePath, V: a.web.version, State: state, Error: msg, IsBatch: true}
	if code == 0 {
		code = http.StatusOK
	}
	if st, ok := shareStates[state]; ok {
		code, v.Headline, v.Message = st.code, st.headline, st.message
	}
	if b != nil && state == "ok" {
		v.Token = b.token
		v.Name = fmt.Sprintf("%d éléments partagés", len(b.items))
		v.Size = humanSize(b.totalSize)
		v.Note = b.note
		v.Limited = b.max.Valid
		v.Protected = b.passHash.Valid
		v.Once = b.max.Valid && b.max.Int64 == 1
		v.BatchItems = b.items
		if b.exp.Valid {
			v.Notes = append(v.Notes, "Disponible jusqu'au "+frDate(b.exp.Int64))
		}
		if v.Limited && !v.Once {
			v.Notes = append(v.Notes, leftLabel("file", b.max.Int64-b.downloads, b.max.Int64))
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	a.web.shareTpl.Execute(w, v)
}

func (a *App) handleSharePage(w http.ResponseWriter, r *http.Request) {
	tok := r.PathValue("token")
	if rid := r.URL.Query().Get("r"); rid != "" {
		if e, ok := a.reveals.get(rid, tok); ok {
			// Le cache PRG ne dispense jamais de revérifier le lien : révocation, expiration,
			// suppression de l'élément ou édition du texte invalident le texte mémorisé.
			// Un lien « used » reste lisible : c'est le rafraîchissement de la révélation.
			if it, state := a.findShare(tok); (state == "ok" || state == "used") && it.kind == "text" && it.revealVersion == e.version {
				v := shareView{
					Base: a.cfg.BasePath, V: a.web.version, State: "ok", Token: tok,
					Name: e.name, Note: e.note, IsText: true, ShowText: true, Text: e.text,
					Notes: e.notes,
				}
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.Header().Set("Cache-Control", "no-store")
				w.WriteHeader(http.StatusOK)
				a.web.shareTpl.Execute(w, v)
				return
			}
		}
	}
	it, state := a.findShare(tok)
	if state != "missing" {
		a.renderShare(w, it, state, false)
		return
	}
	b, bstate := a.findBatch(tok, false)
	if bstate != "missing" {
		a.renderBatchView(w, b, bstate, 0, "")
		return
	}
	// Le limiteur 404 ne joue que pour les jetons inconnus : les visiteurs des liens valides
	// ne doivent pas être bloqués par les essais infructueux d'autres adresses IP partagées.
	ipKey := "share404:" + a.clientIP(r)
	if !a.limiter.allow(ipKey, maxShare404) {
		a.renderShareView(w, nil, "missing", false, http.StatusTooManyRequests, "Trop d'essais. Réessayez dans quelques minutes.")
		return
	}
	a.limiter.fail(ipKey)
	a.renderShare(w, nil, "missing", false)
}

// handleSharePreview sert l'aperçu inline d'une image pour un lien public illimité, sans mot
// de passe. Ne décompte aucun téléchargement.
func (a *App) handleSharePreview(w http.ResponseWriter, r *http.Request) {
	it, state := a.findShare(r.PathValue("token"))
	if state != "ok" || it.kind != "file" || it.max.Valid || it.passHash.Valid {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(a.filePath(it.spaceID, it.itemID))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	sniffed := http.DetectContentType(head[:n])
	if !isImageMime(sniffed) {
		http.NotFound(w, r)
		return
	}
	f.Seek(0, io.SeekStart)
	setFileHeaders(w, it.name, sniffed, "inline")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeContent(w, r, "", time.Time{}, f)
}

func (a *App) recordShareDownload(tok, spaceID string, r *http.Request, itemName string) {
	_, _ = a.db.Exec(`INSERT INTO share_downloads (token, space_id, at, device, ip, item_name)
		VALUES (?, ?, ?, ?, ?, ?)`,
		tok, spaceID, time.Now().Unix(), deviceLabel(r.UserAgent()), a.clientIP(r), itemName)
}

func (a *App) handleShareReveal(w http.ResponseWriter, r *http.Request) {
	tok := r.PathValue("token")
	it, state := a.findShare(tok)
	if state != "ok" || it.kind != "text" {
		a.renderShare(w, it, state, false)
		return
	}
	if !a.checkSharePassword(w, r, it) {
		return
	}
	if it.max.Valid {
		if !a.consumeShare(it.token) {
			a.renderShare(w, nil, "used", false)
			return
		}
		it.downloads++
		a.recordShareDownload(it.token, it.spaceID, r, "")
		a.events.publish(it.spaceID)
	} else {
		a.recordShareDownload(it.token, it.spaceID, r, "")
	}
	if it.notifyEmail != "" {
		var maxPtr *int64
		if it.max.Valid {
			v := it.max.Int64
			maxPtr = &v
		}
		go a.sendNotifyMail(it.notifyEmail, it.name, "lu", it.downloads, maxPtr)
	}
	// PRG : redirige vers GET /s/{tok}?r={rid} pour qu'un rafraîchissement (pull-to-refresh)
	// ne renvoie jamais le POST et ne consomme pas une seconde lecture.
	rid := a.reveals.put(revealedEntry{
		token: tok, name: it.name, text: it.text, note: it.note,
		version: it.revealVersion, notes: a.shareNotes(it, true),
	})
	http.Redirect(w, r, a.cfg.BasePath+"/s/"+tok+"?r="+rid, http.StatusSeeOther)
}

// handleShareDownload : GET pour un lien illimité sans mot de passe (reprise Range possible,
// pratique pour un gros fichier ou curl), POST obligatoire pour un lien limité ou protégé.
func (a *App) handleShareDownload(w http.ResponseWriter, r *http.Request) {
	tok := r.PathValue("token")
	it, state := a.findShare(tok)
	if state == "missing" {
		if b, bstate := a.findBatch(tok, true); bstate != "missing" {
			a.handleBatchDownload(w, r, b, bstate)
			return
		}
	}
	if state != "ok" || it.kind != "file" {
		a.renderShare(w, it, state, false)
		return
	}
	limited := it.max.Valid
	if (limited || it.passHash.Valid) && r.Method != http.MethodPost {
		http.Redirect(w, r, a.cfg.BasePath+"/s/"+tok, http.StatusSeeOther)
		return
	}
	if !a.checkSharePassword(w, r, it) {
		return
	}
	if limited {
		if !a.consumeShare(tok) {
			a.renderShare(w, nil, "used", false)
			return
		}
		for _, k := range []string{"Range", "If-Range", "If-Modified-Since", "If-None-Match"} {
			r.Header.Del(k) // téléchargement entier, sinon on récupérerait tout par tranches sans « finir »
		}
	}
	f, err := os.Open(a.filePath(it.spaceID, it.itemID))
	if err != nil {
		if limited {
			a.db.Exec(`UPDATE shares SET downloads = downloads - 1 WHERE token = ? AND downloads > 0`, tok)
		}
		a.renderShare(w, nil, "missing", false)
		return
	}
	defer f.Close()
	setFileHeaders(w, it.name, it.mime, "attachment")

	if !limited {
		w.Header().Set("Cache-Control", "private, max-age=3600")
		if r.Header.Get("Range") == "" && r.Method != http.MethodHead {
			a.db.Exec(`UPDATE shares SET downloads = downloads + 1 WHERE token = ?`, tok)
			a.recordShareDownload(tok, it.spaceID, r, "")
			a.events.publish(it.spaceID)
			if it.notifyEmail != "" {
				go a.sendNotifyMail(it.notifyEmail, it.name, "téléchargé", it.downloads+1, nil)
			}
		}
		http.ServeContent(w, r, "", time.Time{}, f)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	cw := &countingWriter{ResponseWriter: w}
	http.ServeContent(cw, r, "", time.Time{}, f)
	if cw.n != it.size {
		// Téléchargement interrompu : le téléchargement réservé est rendu.
		a.db.Exec(`UPDATE shares SET downloads = downloads - 1 WHERE token = ? AND downloads > 0`, tok)
		return
	}
	a.recordShareDownload(tok, it.spaceID, r, "")
	a.events.publish(it.spaceID)
	if it.notifyEmail != "" {
		v := it.max.Int64
		go a.sendNotifyMail(it.notifyEmail, it.name, "téléchargé", it.downloads+1, &v)
	}
}

func (a *App) handleBatchDownload(w http.ResponseWriter, r *http.Request, b *sharedBatch, state string) {
	if state != "ok" {
		a.renderBatchView(w, b, state, 0, "")
		return
	}
	limited := b.max.Valid
	if (limited || b.passHash.Valid) && r.Method != http.MethodPost {
		http.Redirect(w, r, a.cfg.BasePath+"/s/"+b.token, http.StatusSeeOther)
		return
	}
	if !a.checkBatchPassword(w, r, b) {
		return
	}
	// Téléchargement unitaire d'un fichier d'un lot illimité et sans mot de passe (?item=<id>).
	if itemID := r.URL.Query().Get("item"); itemID != "" && !limited && !b.passHash.Valid {
		for _, bi := range b.items {
			if bi.ID == itemID && bi.Kind == "file" {
				f, err := os.Open(a.filePath(b.spaceID, bi.ID))
				if err != nil {
					http.NotFound(w, r)
					return
				}
				defer f.Close()
				setFileHeaders(w, bi.Name, bi.Mime, "attachment")
				w.Header().Set("Cache-Control", "private, max-age=3600")
				if r.Header.Get("Range") == "" && r.Method != http.MethodHead {
					a.recordShareDownload(b.token, b.spaceID, r, bi.Name)
				}
				http.ServeContent(w, r, "", time.Time{}, f)
				return
			}
		}
		http.NotFound(w, r)
		return
	}
	if limited {
		if !a.consumeBatch(b.token) {
			a.renderBatchView(w, nil, "used", 0, "")
			return
		}
	} else if r.Method != http.MethodHead {
		a.db.Exec(`UPDATE share_batches SET downloads = downloads + 1 WHERE token = ?`, b.token)
	}
	setFileHeaders(w, "flashycopy-"+b.token+".zip", "application/zip", "attachment")
	w.Header().Set("Cache-Control", "no-store")
	// Un lot limité dont le ZIP est interrompu rend son téléchargement réservé, comme un lien
	// simple : le destinataire peut réessayer tant qu'il reste des téléchargements.
	complete := false
	defer func() {
		if limited && !complete {
			a.db.Exec(`UPDATE share_batches SET downloads = downloads - 1 WHERE token = ? AND downloads > 0`, b.token)
		}
	}()
	zw := zip.NewWriter(w)
	taken := map[string]bool{}
	for _, bi := range b.items {
		if bi.Kind == "text" {
			name := bi.Name
			if !strings.HasSuffix(strings.ToLower(name), ".txt") {
				name += ".txt"
			}
			fw, err := zw.CreateHeader(&zip.FileHeader{
				Name: zipName(taken, cleanName(name)), Method: zip.Store, Modified: time.Unix(bi.CreatedAt, 0).In(paris),
			})
			if err == nil {
				_, err = io.WriteString(fw, bi.Text)
			}
			if err != nil {
				return
			}
			continue
		}
		f, err := os.Open(a.filePath(b.spaceID, bi.ID))
		if err != nil {
			continue
		}
		fw, err := zw.CreateHeader(&zip.FileHeader{
			Name: zipName(taken, bi.Name), Method: zip.Store, Modified: time.Unix(bi.CreatedAt, 0).In(paris),
		})
		if err == nil {
			_, err = io.Copy(fw, f)
		}
		f.Close()
		if err != nil {
			return
		}
	}
	if err := zw.Close(); err != nil {
		return
	}
	complete = true
	if r.Method != http.MethodHead {
		a.recordShareDownload(b.token, b.spaceID, r, "Archive ZIP")
	}
	a.events.publish(b.spaceID)
	if b.notifyEmail != "" {
		var maxPtr *int64
		if b.max.Valid {
			v := b.max.Int64
			maxPtr = &v
		}
		go a.sendNotifyMail(b.notifyEmail, fmt.Sprintf("Lot (%d éléments)", len(b.items)), "téléchargé", b.downloads+1, maxPtr)
	}
}

/* ---------- Libellés en français ---------- */

func humanSize(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d o", n)
	}
	units := []string{"Ko", "Mo", "Go", "To"}
	f, i := float64(n)/1024, 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	// Une décimale au plus, sans « ,0 » : même affichage que fmtSize côté interface (48,8 Ko, 20 Mo).
	s := strings.TrimSuffix(strconv.FormatFloat(f, 'f', 1, 64), ".0")
	return strings.Replace(s, ".", ",", 1) + " " + units[i]
}

var frMonths = []string{"janv.", "févr.", "mars", "avr.", "mai", "juin", "juil.", "août", "sept.", "oct.", "nov.", "déc."}

func frDate(ts int64) string {
	t := time.Unix(ts, 0).In(paris)
	return fmt.Sprintf("%d %s à %02d:%02d", t.Day(), frMonths[t.Month()-1], t.Hour(), t.Minute())
}

func leftLabel(kind string, left, max int64) string {
	what := "téléchargement"
	if kind == "text" {
		what = "lecture"
	}
	switch {
	case left <= 0:
		return "C'était la dernière " + map[string]string{"text": "lecture", "file": "fois", "batch": "fois"}[kind] + " : ce lien ne fonctionne plus."
	case max == 1:
		return "Lien à usage unique"
	case left == 1:
		return "Encore 1 " + what + " possible"
	default:
		return fmt.Sprintf("Encore %d %ss possibles", left, what)
	}
}
