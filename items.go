package main

import (
	"archive/zip"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	idRe   = regexp.MustCompile(`^[0-9a-f]{32}$`)
	mimeRe = regexp.MustCompile(`^[a-z0-9][a-z0-9.+-]*/[a-z0-9][a-z0-9.+-]*$`)
	daysRe = regexp.MustCompile(`^([1-9][0-9]{0,2})d$`)
	// Seuls ces formats, reconnus sur leurs premiers octets, s'affichent dans le navigateur (?inline=1).
	// Tout le reste (dont SVG et HTML) part en pièce jointe : rien d'exécutable ne s'ouvre chez nous.
	previewable = map[string]bool{
		"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true,
		"application/pdf": true,
		"video/mp4": true, "video/webm": true,
		"audio/mpeg": true, "audio/ogg": true, "audio/wave": true,
		"text/plain; charset=utf-8": true,
	}
)

type item struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Text      string `json:"text,omitempty"`
	Name      string `json:"name,omitempty"`
	Mime      string `json:"mime,omitempty"`
	Size      int64  `json:"size"`
	CreatedAt int64  `json:"createdAt"`
	ExpiresAt *int64 `json:"expiresAt"`
	MaxReads  *int64 `json:"maxReads"`
	Reads     int64  `json:"reads"`
	Pinned     bool   `json:"pinned,omitempty"`
	DropToken  string `json:"dropToken,omitempty"`
	DropLabel  string `json:"dropLabel,omitempty"`
	DropAuthor string `json:"dropAuthor,omitempty"`
	DropNote   string `json:"dropNote,omitempty"`
	Locked     bool   `json:"locked,omitempty"` // texte à lecture limitée : le contenu ne sort que par /reveal
	Shares     int64  `json:"shares"`           // liens publics encore utilisables
}

// expiresAt traduit la durée choisie : « 1h », « <n>d » (1 à 365 jours) ou « never ».
func expiresAt(ttl string) (*int64, bool) {
	var d time.Duration
	switch {
	case ttl == "never":
		return nil, true
	case ttl == "1h":
		d = time.Hour
	case daysRe.MatchString(ttl):
		n, _ := strconv.Atoi(daysRe.FindStringSubmatch(ttl)[1])
		if n > 365 {
			return nil, false
		}
		d = time.Duration(n) * 24 * time.Hour
	default:
		return nil, false
	}
	v := time.Now().Add(d).Unix()
	return &v, true
}

// capExpiry plafonne la durée de vie à 24 h en mode démo (HOP_DEMO=1).
func (a *App) capExpiry(exp *int64) *int64 {
	if !a.cfg.DemoMode {
		return exp
	}
	limit := time.Now().Add(24 * time.Hour).Unix()
	if exp == nil || *exp > limit {
		return &limit
	}
	return exp
}

// readLimit : 0 = illimité (NULL en base), sinon 1 à 100 téléchargements ou lectures.
func readLimit(n int64) (*int64, bool) {
	if n == 0 {
		return nil, true
	}
	if n < 0 || n > 100 {
		return nil, false
	}
	return &n, true
}

// consumeRead réserve une lecture d'un élément limité, atomiquement : deux téléchargements
// simultanés d'un fichier à usage unique ne peuvent pas réussir tous les deux.
func (a *App) consumeRead(spaceID, id string) bool {
	res, err := a.db.Exec(`UPDATE items SET reads = reads + 1
		WHERE id = ? AND space_id = ? AND max_reads IS NOT NULL AND reads < max_reads`, id, spaceID)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n == 1
}

// afterRead efface l'élément quand sa dernière lecture autorisée vient d'être servie.
func (a *App) afterRead(spaceID, id, kind string) {
	var reads, max int64
	err := a.db.QueryRow(`SELECT reads, max_reads FROM items WHERE id = ? AND space_id = ?`, id, spaceID).Scan(&reads, &max)
	if err == nil && reads >= max {
		a.removeItem(spaceID, id, kind)
	}
	a.events.publish(spaceID)
}

func (a *App) validLimits(w http.ResponseWriter, ttl string, maxReads int64) (exp, reads *int64, ok bool) {
	if exp, ok = expiresAt(ttl); !ok {
		jsonErr(w, http.StatusBadRequest, "bad_ttl", "Durée de conservation inconnue.")
		return
	}
	exp = a.capExpiry(exp)
	if reads, ok = readLimit(maxReads); !ok {
		jsonErr(w, http.StatusBadRequest, "bad_reads", "Limite de téléchargements : 0 (illimité) à 100.")
	}
	return
}

// usage compte aussi les envois en cours : la place est réservée dès leur création.
func (a *App) usage(spaceID string) (int64, error) {
	var u int64
	err := a.db.QueryRow(`SELECT COALESCE(SUM(size), 0) FROM items WHERE space_id = ?`, spaceID).Scan(&u)
	return u, err
}

func (a *App) filePath(spaceID, id string) string {
	return filepath.Join(a.cfg.DataDir, "files", spaceID, id)
}

// removeItem efface le fichier puis la ligne. Toujours filtré par espace.
func (a *App) removeItem(spaceID, id, kind string) error {
	if kind == "file" {
		_ = os.Remove(a.thumbPath(spaceID, id))
		if err := os.Remove(a.filePath(spaceID, id)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	_, err := a.db.Exec(`DELETE FROM items WHERE id = ? AND space_id = ?`, id, spaceID)
	return err
}

func (a *App) listItems(spaceID string) ([]item, error) {
	rows, err := a.db.Query(`SELECT id, kind, COALESCE(body, ''), COALESCE(name, ''), COALESCE(mime, ''),
			size, created_at, expires_at, max_reads, reads, pinned,
			COALESCE(drop_token, ''), COALESCE(drop_label, ''), COALESCE(drop_author, ''), COALESCE(drop_note, ''),
			(SELECT COUNT(*) FROM shares sh WHERE sh.item_id = items.id
				AND (sh.expires_at IS NULL OR sh.expires_at > ?1)
				AND (sh.max_downloads IS NULL OR sh.downloads < sh.max_downloads))
			+ (SELECT COUNT(*) FROM share_batch_items sbi JOIN share_batches sb ON sb.token = sbi.batch_token
				WHERE sbi.item_id = items.id
				AND (sb.expires_at IS NULL OR sb.expires_at > ?1)
				AND (sb.max_downloads IS NULL OR sb.downloads < sb.max_downloads))
		FROM items WHERE space_id = ?2 AND ready = 1 AND (pinned = 1 OR expires_at IS NULL OR expires_at > ?1)
		ORDER BY pinned DESC, created_at DESC, id DESC`, time.Now().Unix(), spaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []item{}
	for rows.Next() {
		var it item
		var exp, max sql.NullInt64
		var pinned int
		if err := rows.Scan(&it.ID, &it.Kind, &it.Text, &it.Name, &it.Mime, &it.Size, &it.CreatedAt, &exp, &max, &it.Reads, &pinned,
			&it.DropToken, &it.DropLabel, &it.DropAuthor, &it.DropNote, &it.Shares); err != nil {
			return nil, err
		}
		it.Pinned = pinned != 0
		if exp.Valid {
			it.ExpiresAt = &exp.Int64
		}
		if max.Valid {
			it.MaxReads = &max.Int64
			if it.Kind == "text" {
				it.Text, it.Locked = "", true
			}
		}
		list = append(list, it)
	}
	return list, rows.Err()
}

func (a *App) handleList(w http.ResponseWriter, r *http.Request, s *session) {
	list, err := a.listItems(s.SpaceID)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	used, err := a.usage(s.SpaceID)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": list, "usage": used})
}

func (a *App) handleAddText(w http.ResponseWriter, r *http.Request, s *session) {
	var in struct {
		Text, Name, TTL string
		MaxReads        int64
	}
	if !readJSON(w, r, &in) {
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
	exp, maxReads, ok := a.validLimits(w, in.TTL, in.MaxReads)
	if !ok {
		return
	}
	a.quotaMu.Lock()
	used, err := a.usage(s.SpaceID)
	if err != nil {
		a.quotaMu.Unlock()
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	if used+int64(len(in.Text)) > a.spaceQuota(s.SpaceID, s.Slug) {
		a.quotaMu.Unlock()
		jsonErr(w, http.StatusRequestEntityTooLarge, "quota", "Espace plein : supprimez des éléments.")
		return
	}
	title := cleanTitle(in.Name)
	id := newID()
	_, err = a.db.Exec(`INSERT INTO items (id, space_id, kind, name, body, size, ready, expires_at, max_reads, created_at)
		VALUES (?, ?, 'text', ?, ?, ?, 1, ?, ?, ?)`, id, s.SpaceID, nullableStr(title), in.Text, len(in.Text), exp, maxReads, time.Now().Unix())
	a.quotaMu.Unlock()
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	a.events.publish(s.SpaceID)
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

func cleanTitle(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	if r := []rune(s); len(r) > 120 {
		s = string(r[:120])
	}
	return s
}

func nullableStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// handlePatchItem met à jour un élément : épinglage, renommage (fichier ou titre de texte),
// ou édition du contenu d'un texte non limité.
func fileExt(name string) string {
	low := strings.ToLower(name)
	for _, multi := range []string{".tar.gz", ".tar.bz2", ".tar.xz", ".tar.zst"} {
		if strings.HasSuffix(low, multi) && len(name) > len(multi) {
			return name[len(name)-len(multi):]
		}
	}
	if dot := strings.LastIndexByte(name, '.'); dot > 0 && dot < len(name)-1 {
		return name[dot:]
	}
	return ""
}

func (a *App) handlePatchItem(w http.ResponseWriter, r *http.Request, s *session) {
	id := r.PathValue("id")
	if !idRe.MatchString(id) {
		jsonErr(w, http.StatusNotFound, "not_found", "Élément introuvable.")
		return
	}
	var kind, curName string
	var size int64
	var maxReads sql.NullInt64
	err := a.db.QueryRow(`SELECT kind, COALESCE(name, ''), size, max_reads FROM items WHERE id = ? AND space_id = ? AND ready = 1`,
		id, s.SpaceID).Scan(&kind, &curName, &size, &maxReads)
	if err != nil {
		jsonErr(w, http.StatusNotFound, "not_found", "Élément introuvable.")
		return
	}
	var in struct {
		Pinned *bool   `json:"pinned"`
		Name   *string `json:"name"`
		Text   *string `json:"text"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Pinned != nil {
		if *in.Pinned && maxReads.Valid {
			jsonErr(w, http.StatusBadRequest, "bad_pin", "Un élément à lectures limitées ne peut pas être épinglé.")
			return
		}
		if *in.Pinned {
			if _, err := a.db.Exec(`UPDATE items SET pinned = 1, expires_at = NULL WHERE id = ? AND space_id = ?`, id, s.SpaceID); err != nil {
				jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
				return
			}
		} else {
			if _, err := a.db.Exec(`UPDATE items SET pinned = 0 WHERE id = ? AND space_id = ?`, id, s.SpaceID); err != nil {
				jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
				return
			}
		}
	}
	if in.Name != nil {
		var nv any
		if kind == "file" {
			next := cleanName(*in.Name)
			if ext := fileExt(curName); ext != "" && !strings.HasSuffix(strings.ToLower(next), strings.ToLower(ext)) {
				if rn, re := []rune(next), []rune(ext); len(rn)+len(re) > 200 {
					next = string(rn[:max(1, 200-len(re))])
				}
				next = cleanName(next + ext)
			}
			nv = next
		} else {
			nv = nullableStr(cleanTitle(*in.Name))
		}
		if _, err := a.db.Exec(`UPDATE items SET name = ? WHERE id = ? AND space_id = ?`, nv, id, s.SpaceID); err != nil {
			jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
			return
		}
	}
	if in.Text != nil {
		if kind != "text" || maxReads.Valid {
			jsonErr(w, http.StatusBadRequest, "not_editable", "Cet élément ne peut pas être modifié.")
			return
		}
		if strings.TrimSpace(*in.Text) == "" {
			jsonErr(w, http.StatusBadRequest, "empty", "Texte vide.")
			return
		}
		if len(*in.Text) > maxText {
			jsonErr(w, http.StatusRequestEntityTooLarge, "too_large", "Texte trop long (1 Mo maximum).")
			return
		}
		delta := int64(len(*in.Text)) - size
		a.quotaMu.Lock()
		used, err := a.usage(s.SpaceID)
		if err != nil {
			a.quotaMu.Unlock()
			jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
			return
		}
		if delta > 0 && used+delta > a.spaceQuota(s.SpaceID, s.Slug) {
			a.quotaMu.Unlock()
			jsonErr(w, http.StatusRequestEntityTooLarge, "quota", "Espace plein : supprimez des éléments.")
			return
		}
		if _, err := a.db.Exec(`UPDATE items SET body = ?, size = ? WHERE id = ? AND space_id = ?`,
			*in.Text, len(*in.Text), id, s.SpaceID); err != nil {
			a.quotaMu.Unlock()
			jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
			return
		}
		// Invalide les textes déjà révélés par un lien public : l'ancienne version ne doit plus être servie.
		if _, err := a.db.Exec(`UPDATE shares SET reveal_version = reveal_version + 1 WHERE item_id = ? AND space_id = ?`, id, s.SpaceID); err != nil {
			a.quotaMu.Unlock()
			jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
			return
		}
		a.quotaMu.Unlock()
	}
	a.events.publish(s.SpaceID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleDeleteBatch supprime une sélection d'éléments de l'espace en une requête.
func (a *App) handleDeleteBatch(w http.ResponseWriter, r *http.Request, s *session) {
	var in struct {
		IDs []string `json:"ids"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if len(in.IDs) == 0 || len(in.IDs) > 500 {
		jsonErr(w, http.StatusBadRequest, "bad_ids", "Sélection invalide.")
		return
	}
	deleted := 0
	for _, id := range in.IDs {
		if !idRe.MatchString(id) {
			continue
		}
		var kind string
		if err := a.db.QueryRow(`SELECT kind FROM items WHERE id = ? AND space_id = ?`, id, s.SpaceID).Scan(&kind); err != nil {
			continue
		}
		if a.removeItem(s.SpaceID, id, kind) == nil {
			deleted++
		}
	}
	if deleted > 0 {
		a.events.publish(s.SpaceID)
	}
	writeJSON(w, http.StatusOK, map[string]int{"deleted": deleted})
}

func (a *App) handleDelete(w http.ResponseWriter, r *http.Request, s *session) {
	id := r.PathValue("id")
	var kind string
	err := a.db.QueryRow(`SELECT kind FROM items WHERE id = ? AND space_id = ?`, id, s.SpaceID).Scan(&kind)
	if err != nil || !idRe.MatchString(id) {
		jsonErr(w, http.StatusNotFound, "not_found", "Élément introuvable.")
		return
	}
	if err := a.removeItem(s.SpaceID, id, kind); err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	a.events.publish(s.SpaceID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleClear vide l'espace (envois en cours compris), tout en préservant les éléments épinglés et les dépôts reçus.
func (a *App) handleClear(w http.ResponseWriter, r *http.Request, s *session) {
	rows, err := a.db.Query(`SELECT id, kind FROM items WHERE space_id = ? AND pinned = 0 AND drop_token IS NULL`, s.SpaceID)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	type target struct{ id, kind string }
	var targets []target
	for rows.Next() {
		var t target
		if rows.Scan(&t.id, &t.kind) == nil {
			targets = append(targets, t)
		}
	}
	rows.Close() // obligatoire avant toute autre requête (connexion SQLite unique)
	for _, t := range targets {
		if err := a.removeItem(s.SpaceID, t.id, t.kind); err != nil {
			jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
			return
		}
	}
	a.events.publish(s.SpaceID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleReveal livre un texte à lecture limitée et décompte la lecture. POST et non GET :
// un aperçu de lien ou un préchargement ne doit pas pouvoir la consommer.
func (a *App) handleReveal(w http.ResponseWriter, r *http.Request, s *session) {
	id := r.PathValue("id")
	var body string
	var max sql.NullInt64
	err := a.db.QueryRow(`SELECT COALESCE(body, ''), max_reads FROM items WHERE id = ? AND space_id = ? AND kind = 'text'`,
		id, s.SpaceID).Scan(&body, &max)
	if err != nil {
		jsonErr(w, http.StatusNotFound, "not_found", "Texte introuvable.")
		return
	}
	if max.Valid {
		if !a.consumeRead(s.SpaceID, id) {
			jsonErr(w, http.StatusGone, "used", "Ce texte a déjà été lu le nombre de fois prévu.")
			return
		}
		a.afterRead(s.SpaceID, id, "text")
	}
	writeJSON(w, http.StatusOK, map[string]string{"text": body})
}

// countingWriter mesure ce qui a réellement été envoyé, pour ne décompter un téléchargement
// limité que s'il est allé jusqu'au bout.
type countingWriter struct {
	http.ResponseWriter
	n int64
}

func (c *countingWriter) Write(b []byte) (int, error) {
	n, err := c.ResponseWriter.Write(b)
	c.n += int64(n)
	return n, err
}

// handleRaw sert un fichier. http.ServeContent gère Range (reprise, lecture vidéo) et
// If-Modified-Since ; sous Linux l'envoi passe par sendfile, sans copie en mémoire.
func (a *App) handleRaw(w http.ResponseWriter, r *http.Request, s *session) {
	id := r.PathValue("id")
	var name, ctype string
	var created, size int64
	var max sql.NullInt64
	err := a.db.QueryRow(`SELECT COALESCE(name, ''), COALESCE(mime, ''), created_at, size, max_reads FROM items
		WHERE id = ? AND space_id = ? AND kind = 'file' AND ready = 1`, id, s.SpaceID).Scan(&name, &ctype, &created, &size, &max)
	if err != nil || !idRe.MatchString(id) {
		jsonErr(w, http.StatusNotFound, "not_found", "Fichier introuvable.")
		return
	}
	if r.URL.Query().Get("thumb") == "1" && !max.Valid && a.serveThumb(w, r, s.SpaceID, id, created) {
		return
	}
	// Ouvrir le fichier AVANT de réserver une lecture : un fichier absent du disque ne doit
	// jamais consommer un téléchargement (et un fichier limité n'a pas d'aperçu gratuit).
	f, err := os.Open(a.filePath(s.SpaceID, id))
	if err != nil {
		jsonErr(w, http.StatusNotFound, "gone", "Fichier absent du disque.")
		return
	}
	defer f.Close()
	limited := max.Valid
	if limited {
		if !a.consumeRead(s.SpaceID, id) {
			jsonErr(w, http.StatusGone, "used", "Ce fichier a déjà été téléchargé le nombre de fois prévu.")
			return
		}
		// Téléchargement entier obligatoire : sinon on pourrait tout récupérer par tranches
		// sans jamais « finir » le téléchargement qui décompte.
		for _, k := range []string{"Range", "If-Range", "If-Modified-Since", "If-None-Match"} {
			r.Header.Del(k)
		}
	}

	disposition := "attachment"
	if r.URL.Query().Get("inline") == "1" && !limited { // pas d'aperçu gratuit d'un fichier à usage limité
		head := make([]byte, 512)
		n, _ := io.ReadFull(f, head)
		if sniffed := http.DetectContentType(head[:n]); previewable[sniffed] {
			if sniffed == "text/plain; charset=utf-8" {
				sniffed = "text/plain"
			}
			disposition, ctype = "inline", sniffed
		}
		f.Seek(0, io.SeekStart)
	}
	setFileHeaders(w, name, ctype, disposition)
	h := w.Header()
	if !limited {
		h.Set("Cache-Control", "private, max-age=86400") // contenu immuable : un id ne change jamais de fichier
		http.ServeContent(w, r, "", time.Unix(created, 0), f)
		return
	}
	h.Set("Cache-Control", "no-store")
	cw := &countingWriter{ResponseWriter: w}
	http.ServeContent(cw, r, "", time.Unix(created, 0), f)
	f.Close() // avant un éventuel effacement (Windows refuse de supprimer un fichier ouvert)
	if cw.n != size || r.Method == http.MethodHead {
		// Téléchargement interrompu : la lecture réservée est rendue.
		a.db.Exec(`UPDATE items SET reads = reads - 1 WHERE id = ? AND space_id = ? AND reads > 0`, id, s.SpaceID)
		return
	}
	a.afterRead(s.SpaceID, id, "file")
}

// handleZip livre tous les fichiers de l'espace dans un zip produit au fil de l'envoi (rien
// d'écrit sur le disque). Les fichiers à téléchargements limités en sont exclus : un « tout
// télécharger » ne doit pas consommer, ni effacer, un usage unique sans qu'on l'ait choisi.
// Méthode Store : photos, vidéos et PDF sont déjà compressés, Deflate coûterait du CPU pour rien.
func (a *App) handleZip(w http.ResponseWriter, r *http.Request, s *session) {
	list, err := a.listItems(s.SpaceID)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	var want map[string]bool
	if raw := strings.TrimSpace(r.URL.Query().Get("ids")); raw != "" {
		want = map[string]bool{}
		for _, id := range strings.Split(raw, ",") {
			if id = strings.TrimSpace(id); id != "" {
				want[id] = true
			}
		}
	}
	files := list[:0]
	for _, it := range list {
		if it.Kind == "file" && it.MaxReads == nil && (want == nil || want[it.ID]) {
			files = append(files, it)
		}
	}
	if len(files) == 0 {
		jsonErr(w, http.StatusNotFound, "empty", "Aucun fichier à télécharger.")
		return
	}
	setFileHeaders(w, "flashycopy-"+s.Slug+"-"+time.Now().In(paris).Format("20060102")+".zip", "application/zip", "attachment")
	w.Header().Set("Cache-Control", "no-store")
	zw := zip.NewWriter(w)
	taken := map[string]bool{}
	for _, it := range files {
		f, err := os.Open(a.filePath(s.SpaceID, it.ID))
		if err != nil {
			continue // expiré ou supprimé depuis la lecture de la liste
		}
		fw, err := zw.CreateHeader(&zip.FileHeader{
			Name: zipName(taken, it.Name), Method: zip.Store, Modified: time.Unix(it.CreatedAt, 0).In(paris),
		})
		if err == nil {
			_, err = io.Copy(fw, f)
		}
		f.Close()
		if err != nil {
			return // client parti : les en-têtes sont envoyés, il n'y a plus rien à lui dire
		}
	}
	zw.Close()
}

// zipName rend un nom unique dans l'archive (« photo (2).jpg »), sans tenir compte de la casse :
// Windows et macOS écraseraient sinon un fichier par un autre à l'extraction.
func zipName(taken map[string]bool, name string) string {
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for n, cand := 2, name; ; n++ {
		if !taken[strings.ToLower(cand)] {
			taken[strings.ToLower(cand)] = true
			return cand
		}
		cand = base + " (" + strconv.Itoa(n) + ")" + ext
	}
}
