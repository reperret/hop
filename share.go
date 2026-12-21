package main

// Liens de partage publics : donner un élément (ou un lot) à quelqu'un qui n'a pas d'espace.
//
// Un lien mène toujours à une PAGE, jamais directement au fichier. Les messageries (WhatsApp,
// Slack, Outlook…) ouvrent les liens toutes seules pour en faire un aperçu : un lien à usage
// unique servant directement le fichier serait consommé par leur robot avant que le
// destinataire clique. Seul le bouton de la page décompte un téléchargement — et c'est un POST
// quand le lien est limité, qu'aucun robot d'aperçu n'envoie.
//
// Chaque lien a sa propre durée et sa propre limite, indépendantes de celles de l'élément
// (qui concernent les appareils de l'espace). Un lien simple meurt avec son élément.

import (
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
	_ "time/tzdata" // l'image alpine n'a pas de fuseaux : sans lui, les dates de la page seraient en UTC

	"golang.org/x/crypto/bcrypt"
)

var paris = func() *time.Location {
	if l, err := time.LoadLocation("Europe/Paris"); err == nil {
		return l
	}
	return time.UTC
}()

const shortAlphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// newShortToken tire n caractères uniformément dans base62 (rejet au-delà du dernier multiple).
// 8 caractères = 62^8 ≈ 2,18×10^14 combinaisons (~47 bits), protégé par le limiteur 404 par IP.
func newShortToken(n int) string {
	return randomAlphabet(shortAlphabet, n)
}

func (a *App) uniqueShareToken() string {
	for i := 0; i < 10; i++ {
		tok := newShortToken(8)
		var c1, c2 int
		a.db.QueryRow(`SELECT COUNT(*) FROM shares WHERE token = ?`, tok).Scan(&c1)
		a.db.QueryRow(`SELECT COUNT(*) FROM share_batches WHERE token = ?`, tok).Scan(&c2)
		if c1 == 0 && c2 == 0 {
			return tok
		}
	}
	return newToken(12)
}

type shareBatchItem struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

type shareLinkView struct {
	share
	ItemID   string `json:"itemId"`
	ItemKind string `json:"itemKind"`
	ItemName string `json:"itemName"`
	ItemSize int64  `json:"itemSize"`
}

type share struct {
	Token        string           `json:"token"`
	URL          string           `json:"url"`
	CreatedAt    int64            `json:"createdAt"`
	ExpiresAt    *int64           `json:"expiresAt"`
	MaxDownloads *int64           `json:"maxDownloads"`
	Downloads    int64            `json:"downloads"`
	Protected    bool             `json:"protected"`
	Email        string           `json:"email,omitempty"`       // destinataire, quand le lien a été envoyé par mail
	Note         string           `json:"note,omitempty"`        // note facultative affichée sur /s/
	NotifyEmail  string           `json:"notifyEmail,omitempty"` // accusé de téléchargement
	ItemCount    int              `json:"itemCount,omitempty"`   // > 0 pour un partage par lot
	TotalSize    int64            `json:"totalSize,omitempty"`
	Items        []shareBatchItem `json:"items,omitempty"`
}

// shareOpts : règles communes à tous les liens créés d'un même geste (un par destinataire).
type shareOpts struct {
	exp, max    *int64
	passHash    *string
	note        string
	notifyEmail string
}

func cleanNote(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	if r := []rune(s); len(r) > 240 {
		s = string(r[:240])
	}
	return s
}

// newShare enregistre un lien. Commun au lien simple et aux liens envoyés par mail.
func (a *App) newShare(spaceID, itemID string, o shareOpts, email string) (share, error) {
	sh := share{
		Token: a.uniqueShareToken(), CreatedAt: time.Now().Unix(), ExpiresAt: o.exp, MaxDownloads: o.max,
		Protected: o.passHash != nil, Email: email, Note: o.note, NotifyEmail: o.notifyEmail,
	}
	sh.URL = a.shareURL(sh.Token)
	_, err := a.db.Exec(`INSERT INTO shares (token, item_id, space_id, created_at, expires_at, max_downloads, pass_hash, email, note, notify_email)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sh.Token, itemID, spaceID, sh.CreatedAt, o.exp, o.max, o.passHash, nullableStr(email), nullableStr(o.note), nullableStr(o.notifyEmail))
	return sh, err
}

func (a *App) newBatchShare(spaceID string, itemIDs []string, o shareOpts, email string) (share, error) {
	sh := share{
		Token: a.uniqueShareToken(), CreatedAt: time.Now().Unix(), ExpiresAt: o.exp, MaxDownloads: o.max,
		Protected: o.passHash != nil, Email: email, Note: o.note, NotifyEmail: o.notifyEmail, ItemCount: len(itemIDs),
	}
	sh.URL = a.shareURL(sh.Token)
	if _, err := a.db.Exec(`INSERT INTO share_batches (token, space_id, created_at, expires_at, max_downloads, pass_hash, email, note, notify_email)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sh.Token, spaceID, sh.CreatedAt, o.exp, o.max, o.passHash, nullableStr(email), nullableStr(o.note), nullableStr(o.notifyEmail)); err != nil {
		return sh, err
	}
	for _, id := range itemIDs {
		a.db.Exec(`INSERT OR IGNORE INTO share_batch_items (batch_token, item_id) VALUES (?, ?)`, sh.Token, id)
	}
	return sh, nil
}

const (
	maxShareFail   = 10 // mauvais mots de passe tolérés par lien sur la fenêtre du limiteur
	maxShareIPFail = 20 // et par IP, tous liens confondus
	maxShare404    = 30 // 404 tolérées par IP sur 15 min (protège les jetons courts 8 car.)
)

func (a *App) shareURL(tok string) string {
	if a.cfg.ShortURL != "" {
		return a.cfg.ShortURL + "/" + tok
	}
	return a.cfg.PublicURL + "/s/" + tok
}

func (a *App) parseShareOpts(w http.ResponseWriter, s *session, ttl, password, note, notifyEmail string, maxDownloads int64, capExp *int64) (shareOpts, bool) {
	exp, max, ok := a.validLimits(w, ttl, maxDownloads)
	if !ok {
		return shareOpts{}, false
	}
	if capExp != nil && (exp == nil || *exp > *capExp) {
		exp = capExp // un lien ne survit pas à son élément
	}
	var passHash *string
	if password != "" {
		if len(password) < 6 || len(password) > 72 {
			jsonErr(w, http.StatusBadRequest, "weak_password", "Mot de passe du lien : 6 à 72 caractères.")
			return shareOpts{}, false
		}
		h, err := bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
		if err != nil {
			jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
			return shareOpts{}, false
		}
		hs := string(h)
		passHash = &hs
	}
	notify := ""
	if strings.TrimSpace(notifyEmail) != "" {
		if !a.mailOnFor(s.SpaceID, s.Slug) {
			jsonErr(w, http.StatusForbidden, "mail_off", "L'envoi par mail n'est pas ouvert à cet espace.")
			return shareOpts{}, false
		}
		emails, bad := parseEmails([]string{notifyEmail})
		if bad != "" || len(emails) != 1 {
			jsonErr(w, http.StatusBadRequest, "bad_email", "Adresse d'accusé invalide.")
			return shareOpts{}, false
		}
		notify = emails[0]
	}
	return shareOpts{exp: exp, max: max, passHash: passHash, note: cleanNote(note), notifyEmail: notify}, true
}

func (a *App) handleShareCreate(w http.ResponseWriter, r *http.Request, s *session) {
	id := r.PathValue("id")
	var itemExp sql.NullInt64
	if err := a.db.QueryRow(`SELECT expires_at FROM items WHERE id = ? AND space_id = ? AND ready = 1`,
		id, s.SpaceID).Scan(&itemExp); err != nil {
		jsonErr(w, http.StatusNotFound, "not_found", "Élément introuvable.")
		return
	}
	var in struct {
		TTL, Password, Note, NotifyEmail string
		MaxDownloads                     int64
		Emails                           []string // facultatif : un lien par destinataire, envoyé par mail (mail.go)
	}
	if !readJSON(w, r, &in) {
		return
	}
	var capExp *int64
	if itemExp.Valid {
		capExp = &itemExp.Int64
	}
	opts, ok := a.parseShareOpts(w, s, in.TTL, in.Password, in.Note, in.NotifyEmail, in.MaxDownloads, capExp)
	if !ok {
		return
	}
	if len(in.Emails) > 0 {
		a.mailShares(w, s, id, opts, in.Emails)
		return
	}
	sh, err := a.newShare(s.SpaceID, id, opts, "")
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	svg, _ := qrSVG(sh.URL)
	a.events.publish(s.SpaceID)
	writeJSON(w, http.StatusCreated, map[string]any{"share": sh, "svg": svg})
}

func (a *App) handleShareList(w http.ResponseWriter, r *http.Request, s *session) {
	rows, err := a.db.Query(`SELECT token, created_at, expires_at, max_downloads, downloads, pass_hash IS NOT NULL,
			COALESCE(email, ''), COALESCE(note, ''), COALESCE(notify_email, '') FROM shares
		WHERE item_id = ? AND space_id = ? AND (expires_at IS NULL OR expires_at > ?) ORDER BY created_at DESC`,
		r.PathValue("id"), s.SpaceID, time.Now().Unix())
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	defer rows.Close()
	list := []share{}
	for rows.Next() {
		var sh share
		var exp, max sql.NullInt64
		if rows.Scan(&sh.Token, &sh.CreatedAt, &exp, &max, &sh.Downloads, &sh.Protected, &sh.Email, &sh.Note, &sh.NotifyEmail) != nil {
			continue
		}
		if exp.Valid {
			sh.ExpiresAt = &exp.Int64
		}
		if max.Valid {
			sh.MaxDownloads = &max.Int64
		}
		sh.URL = a.shareURL(sh.Token)
		list = append(list, sh)
	}
	writeJSON(w, http.StatusOK, map[string]any{"shares": list})
}

// handleBatchShareCreate crée un lien public unique pour un lot d'éléments sélectionnés.
func (a *App) handleBatchShareCreate(w http.ResponseWriter, r *http.Request, s *session) {
	var in struct {
		ItemIDs                          []string `json:"itemIds"`
		TTL, Password, Note, NotifyEmail string
		MaxDownloads                     int64
		Emails                           []string
	}
	if !readJSON(w, r, &in) {
		return
	}
	if len(in.ItemIDs) < 2 || len(in.ItemIDs) > 200 {
		jsonErr(w, http.StatusBadRequest, "bad_items", "Sélectionnez entre 2 et 200 éléments.")
		return
	}
	seen := map[string]bool{}
	valid := []string{}
	var totalSize int64
	for _, id := range in.ItemIDs {
		if seen[id] || !idRe.MatchString(id) {
			continue
		}
		var sz int64
		if err := a.db.QueryRow(`SELECT size FROM items WHERE id = ? AND space_id = ? AND ready = 1`, id, s.SpaceID).Scan(&sz); err == nil {
			seen[id] = true
			valid = append(valid, id)
			totalSize += sz
		}
	}
	if len(valid) < 2 {
		jsonErr(w, http.StatusNotFound, "not_found", "Éléments introuvables.")
		return
	}
	opts, ok := a.parseShareOpts(w, s, in.TTL, in.Password, in.Note, in.NotifyEmail, in.MaxDownloads, nil)
	if !ok {
		return
	}
	if len(in.Emails) > 0 {
		emails, code, kind, msg := a.mailCheck(s, in.Emails)
		if code != 0 {
			jsonErr(w, code, kind, msg)
			return
		}
		rep := mailReport{Sent: []share{}, Failed: []mailFail{}}
		label := fmt.Sprintf("%d éléments", len(valid))
		for _, e := range emails {
			logID, err := a.reserveMail(s.SpaceID)
			if err != nil {
				rep.Failed = append(rep.Failed, mailFail{e, err.Error()})
				continue
			}
			sh, err := a.newBatchShare(s.SpaceID, valid, opts, e)
			if err == nil {
				err = a.sendMail(e, "batch", label, totalSize, sh)
				if err != nil {
					a.db.Exec(`DELETE FROM share_batches WHERE token = ?`, sh.Token)
				}
			}
			if err != nil {
				a.releaseMail(logID)
				rep.Failed = append(rep.Failed, mailFail{e, err.Error()})
				continue
			}
			rep.Sent = append(rep.Sent, sh)
		}
		a.events.publish(s.SpaceID)
		if len(rep.Sent) == 0 {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "mail_failed", "message": "Aucun mail n'est parti : " + rep.Failed[0].Message, "failed": rep.Failed})
			return
		}
		writeJSON(w, http.StatusCreated, rep)
		return
	}
	sh, err := a.newBatchShare(s.SpaceID, valid, opts, "")
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	svg, _ := qrSVG(sh.URL)
	a.events.publish(s.SpaceID)
	writeJSON(w, http.StatusCreated, map[string]any{"share": sh, "svg": svg})
}

func (a *App) handleBatchShareList(w http.ResponseWriter, r *http.Request, s *session) {
	now := time.Now().Unix()
	rows, err := a.db.Query(`SELECT sb.token, sb.created_at, sb.expires_at, sb.max_downloads, sb.downloads,
			sb.pass_hash IS NOT NULL, COALESCE(sb.email, ''), COALESCE(sb.note, ''), COALESCE(sb.notify_email, '')
		FROM share_batches sb
		WHERE sb.space_id = ?
			AND (sb.expires_at IS NULL OR sb.expires_at > ?)
			AND (sb.max_downloads IS NULL OR sb.downloads < sb.max_downloads)
		ORDER BY sb.created_at DESC`, s.SpaceID, now)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	batches := []share{}
	for rows.Next() {
		var sh share
		var exp, max sql.NullInt64
		if rows.Scan(&sh.Token, &sh.CreatedAt, &exp, &max, &sh.Downloads, &sh.Protected, &sh.Email, &sh.Note, &sh.NotifyEmail) != nil {
			continue
		}
		if exp.Valid {
			sh.ExpiresAt = &exp.Int64
		}
		if max.Valid {
			sh.MaxDownloads = &max.Int64
		}
		sh.URL = a.shareURL(sh.Token)
		batches = append(batches, sh)
	}
	rows.Close()

	// SQLite MaxOpenConns=1 : fermer les curseurs avant d'enchaîner les requêtes suivantes.
	activeBatches := []share{}
	for _, b := range batches {
		ir, err := a.db.Query(`SELECT i.id, i.kind,
				CASE WHEN i.kind = 'text' THEN COALESCE(NULLIF(i.name, ''), SUBSTR(COALESCE(i.body, ''), 1, 80)) ELSE COALESCE(i.name, '') END,
				COALESCE(i.size, 0)
			FROM share_batch_items sbi
			JOIN items i ON i.id = sbi.item_id
			WHERE sbi.batch_token = ? AND i.ready = 1 AND (i.expires_at IS NULL OR i.expires_at > ?)
			ORDER BY sbi.rowid ASC`, b.Token, now)
		if err != nil {
			continue
		}
		var items []shareBatchItem
		var totalSize int64
		for ir.Next() {
			var it shareBatchItem
			if ir.Scan(&it.ID, &it.Kind, &it.Name, &it.Size) == nil {
				items = append(items, it)
				totalSize += it.Size
			}
		}
		ir.Close()
		if len(items) == 0 {
			continue
		}
		b.Items = items
		b.ItemCount = len(items)
		b.TotalSize = totalSize
		activeBatches = append(activeBatches, b)
	}

	links := []shareLinkView{}
	lr, err := a.db.Query(`SELECT sh.token, sh.created_at, sh.expires_at, sh.max_downloads, sh.downloads,
			sh.pass_hash IS NOT NULL, COALESCE(sh.email, ''), COALESCE(sh.notify_email, ''),
			i.id, i.kind,
			CASE WHEN i.kind = 'text' THEN COALESCE(NULLIF(i.name, ''), SUBSTR(COALESCE(i.body, ''), 1, 80)) ELSE COALESCE(i.name, '') END,
			COALESCE(i.size, 0)
		FROM shares sh
		JOIN items i ON i.id = sh.item_id
		WHERE sh.space_id = ?
			AND i.ready = 1
			AND (i.expires_at IS NULL OR i.expires_at > ?)
			AND (sh.expires_at IS NULL OR sh.expires_at > ?)
			AND (sh.max_downloads IS NULL OR sh.downloads < sh.max_downloads)
		ORDER BY sh.created_at DESC`, s.SpaceID, now, now)
	if err == nil {
		for lr.Next() {
			var lv shareLinkView
			var exp, max sql.NullInt64
			if lr.Scan(&lv.Token, &lv.CreatedAt, &exp, &max, &lv.Downloads, &lv.Protected, &lv.Email, &lv.NotifyEmail,
				&lv.ItemID, &lv.ItemKind, &lv.ItemName, &lv.ItemSize) != nil {
				continue
			}
			if exp.Valid {
				lv.ExpiresAt = &exp.Int64
			}
			if max.Valid {
				lv.MaxDownloads = &max.Int64
			}
			lv.URL = a.shareURL(lv.Token)
			links = append(links, lv)
		}
		lr.Close()
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"batches": activeBatches,
		"links":   links,
	})
}

func (a *App) handleShareQR(w http.ResponseWriter, r *http.Request, s *session) {
	tok := r.PathValue("token")
	var exists int
	a.db.QueryRow(`SELECT COUNT(*) FROM shares WHERE token = ? AND space_id = ?`, tok, s.SpaceID).Scan(&exists)
	if exists == 0 {
		a.db.QueryRow(`SELECT COUNT(*) FROM share_batches WHERE token = ? AND space_id = ?`, tok, s.SpaceID).Scan(&exists)
	}
	if exists == 0 {
		jsonErr(w, http.StatusNotFound, "not_found", "Lien introuvable.")
		return
	}
	u := a.shareURL(tok)
	svg, err := qrSVG(u)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"url": u, "svg": svg})
}

type shareDownloadEvent struct {
	At       int64  `json:"at"`
	Device   string `json:"device"`
	IP       string `json:"ip"`
	ItemName string `json:"itemName,omitempty"`
}

func (a *App) handleShareDownloads(w http.ResponseWriter, r *http.Request, s *session) {
	tok := r.PathValue("token")
	var exists int
	if err := a.db.QueryRow(`SELECT 1 FROM shares WHERE token = ? AND space_id = ?
		UNION ALL SELECT 1 FROM share_batches WHERE token = ? AND space_id = ? LIMIT 1`,
		tok, s.SpaceID, tok, s.SpaceID).Scan(&exists); err != nil {
		jsonErr(w, http.StatusNotFound, "not_found", "Lien introuvable.")
		return
	}
	rows, err := a.db.Query(`SELECT at, device, ip, item_name FROM share_downloads
		WHERE token = ? AND space_id = ? ORDER BY at DESC, id DESC LIMIT 50`, tok, s.SpaceID)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	defer rows.Close()
	list := []shareDownloadEvent{}
	for rows.Next() {
		var ev shareDownloadEvent
		if rows.Scan(&ev.At, &ev.Device, &ev.IP, &ev.ItemName) == nil {
			list = append(list, ev)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"downloads": list})
}

// handleShareUpdate modifie les réglages d'un lien existant en conservant la même URL.
func (a *App) handleShareUpdate(w http.ResponseWriter, r *http.Request, s *session) {
	tok := r.PathValue("token")
	var itemID string
	var itemExp, curExp sql.NullInt64
	var curPass sql.NullString
	var isBatch bool
	var curNote string
	err := a.db.QueryRow(`SELECT sh.item_id, i.expires_at, sh.expires_at, sh.pass_hash, COALESCE(sh.note, '')
		FROM shares sh JOIN items i ON i.id = sh.item_id
		WHERE sh.token = ? AND sh.space_id = ?`, tok, s.SpaceID).Scan(&itemID, &itemExp, &curExp, &curPass, &curNote)
	if err != nil {
		err = a.db.QueryRow(`SELECT expires_at, pass_hash, COALESCE(note, '')
			FROM share_batches WHERE token = ? AND space_id = ?`, tok, s.SpaceID).Scan(&curExp, &curPass, &curNote)
		if err != nil {
			jsonErr(w, http.StatusNotFound, "not_found", "Lien introuvable.")
			return
		}
		isBatch = true
	}
	var in struct {
		TTL, Password, NotifyEmail string
		Note                       *string
		MaxDownloads               int64
		ClearPassword              bool
	}
	if !readJSON(w, r, &in) {
		return
	}
	var capExp *int64
	if itemExp.Valid {
		capExp = &itemExp.Int64
	}
	ttlArg := in.TTL
	if ttlArg == "" {
		ttlArg = "never"
	}
	opts, ok := a.parseShareOpts(w, s, ttlArg, in.Password, "", in.NotifyEmail, in.MaxDownloads, capExp)
	if !ok {
		return
	}
	if in.TTL == "" {
		if curExp.Valid {
			v := curExp.Int64
			opts.exp = &v
		} else {
			opts.exp = nil
		}
	}
	var nextPass any
	switch {
	case in.ClearPassword:
		nextPass = nil
	case opts.passHash != nil:
		nextPass = *opts.passHash
	case curPass.Valid:
		nextPass = curPass.String
	default:
		nextPass = nil
	}
	nextNote := curNote
	if in.Note != nil {
		nextNote = cleanNote(*in.Note)
	}
	if isBatch {
		if _, err := a.db.Exec(`UPDATE share_batches SET expires_at = ?, max_downloads = ?, pass_hash = ?, notify_email = ?, note = ?
			WHERE token = ? AND space_id = ?`, opts.exp, opts.max, nextPass, nullableStr(opts.notifyEmail), nullableStr(nextNote), tok, s.SpaceID); err != nil {
			jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
			return
		}
		var sh share
		var exp, max sql.NullInt64
		a.db.QueryRow(`SELECT token, created_at, expires_at, max_downloads, downloads, pass_hash IS NOT NULL, COALESCE(email, ''), COALESCE(note, ''), COALESCE(notify_email, ''),
				(SELECT COUNT(*) FROM share_batch_items sbi WHERE sbi.batch_token = share_batches.token)
			FROM share_batches WHERE token = ? AND space_id = ?`, tok, s.SpaceID).
			Scan(&sh.Token, &sh.CreatedAt, &exp, &max, &sh.Downloads, &sh.Protected, &sh.Email, &sh.Note, &sh.NotifyEmail, &sh.ItemCount)
		if exp.Valid {
			sh.ExpiresAt = &exp.Int64
		}
		if max.Valid {
			sh.MaxDownloads = &max.Int64
		}
		sh.URL = a.shareURL(sh.Token)
		a.events.publish(s.SpaceID)
		writeJSON(w, http.StatusOK, map[string]any{"share": sh})
		return
	}
	// note et reveal_version : un lien simple accepte aussi une note, et toute modification
	// invalide les textes déjà révélés en cache PRG.
	if _, err := a.db.Exec(`UPDATE shares SET expires_at = ?, max_downloads = ?, pass_hash = ?, notify_email = ?, note = ?, reveal_version = reveal_version + 1
		WHERE token = ? AND space_id = ?`, opts.exp, opts.max, nextPass, nullableStr(opts.notifyEmail), nullableStr(nextNote), tok, s.SpaceID); err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	var sh share
	var exp, max sql.NullInt64
	a.db.QueryRow(`SELECT token, created_at, expires_at, max_downloads, downloads, pass_hash IS NOT NULL, COALESCE(email, ''), COALESCE(note, ''), COALESCE(notify_email, '')
		FROM shares WHERE token = ? AND space_id = ?`, tok, s.SpaceID).
		Scan(&sh.Token, &sh.CreatedAt, &exp, &max, &sh.Downloads, &sh.Protected, &sh.Email, &sh.Note, &sh.NotifyEmail)
	if exp.Valid {
		sh.ExpiresAt = &exp.Int64
	}
	if max.Valid {
		sh.MaxDownloads = &max.Int64
	}
	sh.URL = a.shareURL(sh.Token)
	a.events.publish(s.SpaceID)
	writeJSON(w, http.StatusOK, map[string]any{"share": sh})
}

func (a *App) handleShareRevoke(w http.ResponseWriter, r *http.Request, s *session) {
	tok := r.PathValue("token")
	res, err := a.db.Exec(`DELETE FROM shares WHERE token = ? AND space_id = ?`, tok, s.SpaceID)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		res2, err2 := a.db.Exec(`DELETE FROM share_batches WHERE token = ? AND space_id = ?`, tok, s.SpaceID)
		if err2 != nil {
			jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
			return
		}
		n, _ = res2.RowsAffected()
	}
	if n == 0 {
		jsonErr(w, http.StatusNotFound, "not_found", "Lien introuvable.")
		return
	}
	a.db.Exec(`DELETE FROM share_downloads WHERE token = ? AND space_id = ?`, tok, s.SpaceID)
	a.events.publish(s.SpaceID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) handleShareRevokeAll(w http.ResponseWriter, r *http.Request, s *session) {
	kind := r.URL.Query().Get("kind")
	if kind != "" && kind != "all" && kind != "batches" && kind != "links" {
		jsonErr(w, http.StatusBadRequest, "bad_kind", "Paramètre kind invalide (all, batches ou links).")
		return
	}
	var deleted int64
	if kind == "" || kind == "all" || kind == "links" {
		_, _ = a.db.Exec(`DELETE FROM share_downloads WHERE space_id = ? AND token IN (SELECT token FROM shares WHERE space_id = ?)`, s.SpaceID, s.SpaceID)
		res, err := a.db.Exec(`DELETE FROM shares WHERE space_id = ?`, s.SpaceID)
		if err != nil {
			jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
			return
		}
		n, _ := res.RowsAffected()
		deleted += n
	}
	if kind == "" || kind == "all" || kind == "batches" {
		_, _ = a.db.Exec(`DELETE FROM share_downloads WHERE space_id = ? AND token IN (SELECT token FROM share_batches WHERE space_id = ?)`, s.SpaceID, s.SpaceID)
		res, err := a.db.Exec(`DELETE FROM share_batches WHERE space_id = ?`, s.SpaceID)
		if err != nil {
			jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
			return
		}
		n, _ := res.RowsAffected()
		deleted += n
	}
	a.events.publish(s.SpaceID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": deleted})
}

/* ---------- Cache PRG pour /s/{token}/reveal (évite de reconsommer au rafraîchissement) ---------- */

type revealedEntry struct {
	token, name, text, note string
	version                 int64 // reveal_version du lien au moment de la révélation
	notes                   []string
	exp                     time.Time
}

type revealCache struct {
	mu      sync.Mutex
	entries map[string]revealedEntry
}

func newRevealCache() *revealCache { return &revealCache{entries: map[string]revealedEntry{}} }

func (rc *revealCache) put(e revealedEntry) string {
	id := newToken(16)
	e.exp = time.Now().Add(10 * time.Minute)
	rc.mu.Lock()
	rc.entries[id] = e
	rc.mu.Unlock()
	return id
}

func (rc *revealCache) get(id, token string) (revealedEntry, bool) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	e, ok := rc.entries[id]
	if !ok || e.token != token || time.Now().After(e.exp) {
		return revealedEntry{}, false
	}
	return e, true
}

func (rc *revealCache) sweep() {
	now := time.Now()
	rc.mu.Lock()
	for k, e := range rc.entries {
		if now.After(e.exp) {
			delete(rc.entries, k)
		}
	}
	rc.mu.Unlock()
}
