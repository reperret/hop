package main

// Envoi de fichiers par morceaux numérotés, reprenable et parallélisable.
//
// Pourquoi pas un seul POST multipart : Nginx limite la taille d'une requête, une coupure
// réseau à 95 % oblige à tout renvoyer, et une seule connexion TCP plafonne le débit sur
// les liaisons à forte latence. Ici le client crée l'envoi (la place est réservée), pousse
// les morceaux dans n'importe quel ordre (3 en parallèle), peut demander lesquels sont déjà
// arrivés pour reprendre, puis valide. Chaque morceau est écrit directement à son offset
// dans le fichier final : rien n'est assemblé, rien n'est gardé en mémoire.

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// cleanName garde un nom affichable : pas de chemin, pas de caractère de contrôle, longueur bornée.
func cleanName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, `\`, "/"))
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, name)
	name = strings.Trim(name, " .")
	if name == "" || name == "/" {
		name = "fichier"
	}
	if r := []rune(name); len(r) > 200 {
		name = string(r[:200])
	}
	return name
}

// roomFor vérifie taille maximale, quota de l'espace et place sur le disque. Commun à l'envoi
// par morceaux et à l'envoi en une requête (api.go) : les deux ne doivent jamais diverger.
func (a *App) roomFor(w http.ResponseWriter, s *session, size int64) bool {
	used, err := a.usage(s.SpaceID)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return false
	}
	switch {
	case size <= 0:
		jsonErr(w, http.StatusBadRequest, "empty", "Fichier vide.")
	case size > a.cfg.MaxFile:
		jsonErr(w, http.StatusRequestEntityTooLarge, "too_large",
			fmt.Sprintf("Fichier trop volumineux (%d Mo maximum).", a.cfg.MaxFile>>20))
	case used+size > a.spaceQuota(s.SpaceID, s.Slug):
		jsonErr(w, http.StatusRequestEntityTooLarge, "quota", "Espace plein : supprimez des éléments ou attendez leur expiration.")
	default:
		if free, ok := diskFree(a.cfg.DataDir); ok && free-size < a.cfg.DiskReserve {
			jsonErr(w, http.StatusInsufficientStorage, "disk_full", "Le serveur manque de place pour ce fichier.")
			return false
		}
		return true
	}
	return false
}

// normMime normalise le type MIME déclaré par le client, avec repli sur application/octet-stream.
func normMime(mime string) string {
	ctype := strings.ToLower(mime)
	if !mimeRe.MatchString(ctype) {
		ctype = "application/octet-stream"
	}
	return ctype
}

// createSparseFile crée le fichier creux d'un envoi par morceaux (la place disque ne se
// consomme qu'au fil des morceaux) et renvoie son chemin. En cas d'erreur, le fichier est retiré.
// Commun à l'envoi depuis l'espace et au dépôt public : les deux ne doivent jamais diverger.
func (a *App) createSparseFile(spaceID, id string, size int64) (string, error) {
	dir := filepath.Join(a.cfg.DataDir, "files", spaceID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := a.filePath(spaceID, id)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err == nil {
		err = f.Truncate(size) // fichier creux : la place disque se consomme au fil des morceaux
		f.Close()
	}
	if err != nil {
		os.Remove(path)
		return "", err
	}
	return path, nil
}

func (a *App) handleUploadCreate(w http.ResponseWriter, r *http.Request, s *session) {
	var in struct {
		Name, Mime, TTL string
		Size, MaxReads  int64
	}
	if !readJSON(w, r, &in) {
		return
	}
	exp, maxReads, ok := a.validLimits(w, in.TTL, in.MaxReads)
	if !ok {
		return
	}
	a.quotaMu.Lock()
	defer a.quotaMu.Unlock()
	if !a.roomFor(w, s, in.Size) {
		return
	}
	ctype := normMime(in.Mime)

	id := newID()
	path, err := a.createSparseFile(s.SpaceID, id, in.Size)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	chunks := (in.Size + chunkSize - 1) / chunkSize
	_, err = a.db.Exec(`INSERT INTO items (id, space_id, kind, name, mime, size, ready, chunk_size, chunks, expires_at, max_reads, created_at)
		VALUES (?, ?, 'file', ?, ?, ?, 0, ?, ?, ?, ?, ?)`,
		id, s.SpaceID, cleanName(in.Name), ctype, in.Size, chunkSize, chunks, exp, maxReads, time.Now().Unix())
	if err != nil {
		os.Remove(path)
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "chunkSize": chunkSize, "chunks": chunks})
}

func (a *App) pendingUpload(id, spaceID string) (size, cs, chunks int64, ok bool) {
	err := a.db.QueryRow(`SELECT size, chunk_size, chunks FROM items
		WHERE id = ? AND space_id = ? AND kind = 'file' AND ready = 0`, id, spaceID).Scan(&size, &cs, &chunks)
	return size, cs, chunks, err == nil && idRe.MatchString(id)
}

func (a *App) handleUploadStatus(w http.ResponseWriter, r *http.Request, s *session) {
	id := r.PathValue("id")
	_, cs, chunks, ok := a.pendingUpload(id, s.SpaceID)
	if !ok {
		jsonErr(w, http.StatusNotFound, "not_found", "Envoi introuvable ou déjà terminé.")
		return
	}
	rows, err := a.db.Query(`SELECT idx FROM chunks WHERE item_id = ?`, id)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	received := []int64{}
	for rows.Next() {
		var i int64
		if rows.Scan(&i) == nil {
			received = append(received, i)
		}
	}
	rows.Close()
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "chunkSize": cs, "chunks": chunks, "received": received})
}

// writeChunk écrit un morceau à son offset dans le fichier de l'envoi, puis le marque reçu.
// Commun à l'envoi depuis l'espace et au dépôt public, après leur lookup pending DISTINCT :
// seul le préambule et le lookup diffèrent, le corps ne doit jamais diverger.
func (a *App) writeChunk(w http.ResponseWriter, r *http.Request, spaceID, id string, size, cs, chunks int64) {
	idx, err := strconv.ParseInt(r.PathValue("idx"), 10, 64)
	if err != nil || idx < 0 || idx >= chunks {
		jsonErr(w, http.StatusBadRequest, "bad_chunk", "Numéro de morceau invalide.")
		return
	}
	off := idx * cs
	want := min(cs, size-off)
	if r.ContentLength != -1 && r.ContentLength != want {
		jsonErr(w, http.StatusBadRequest, "bad_chunk", "Morceau de taille inattendue.")
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(2 * time.Minute))
	f, err := os.OpenFile(a.filePath(spaceID, id), os.O_WRONLY, 0)
	if err != nil {
		jsonErr(w, http.StatusGone, "gone", "Envoi abandonné côté serveur.")
		return
	}
	n, err := io.Copy(io.NewOffsetWriter(f, off), io.LimitReader(r.Body, want))
	extra, _ := r.Body.Read(make([]byte, 1)) // un octet de trop = morceau mal découpé
	cerr := f.Close()
	if err != nil || cerr != nil || n != want || extra > 0 {
		jsonErr(w, http.StatusBadRequest, "bad_chunk", "Morceau incomplet, il sera renvoyé.")
		return
	}
	if _, err := a.db.Exec(`INSERT OR IGNORE INTO chunks (item_id, idx) VALUES (?, ?)`, id, idx); err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) handleUploadChunk(w http.ResponseWriter, r *http.Request, s *session) {
	id := r.PathValue("id")
	size, cs, chunks, ok := a.pendingUpload(id, s.SpaceID)
	if !ok {
		jsonErr(w, http.StatusNotFound, "not_found", "Envoi introuvable ou déjà terminé.")
		return
	}
	a.writeChunk(w, r, s.SpaceID, id, size, cs, chunks)
}

func (a *App) handleUploadComplete(w http.ResponseWriter, r *http.Request, s *session) {
	id := r.PathValue("id")
	_, _, chunks, ok := a.pendingUpload(id, s.SpaceID)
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
	if _, err := a.db.Exec(`UPDATE items SET ready = 1, created_at = ? WHERE id = ?`, time.Now().Unix(), id); err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	a.db.Exec(`DELETE FROM chunks WHERE item_id = ?`, id)
	a.events.publish(s.SpaceID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
