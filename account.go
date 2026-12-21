package main

// Profil utilisateur (Prénom NOM, email) et avatar photo.

import (
	"database/sql"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

const maxAvatarBytes = 512 << 10 // 512 Ko max (le client redimensionne en carré 256×256)

// formatFirstName met chaque mot / segment composé en capitale initiale (ex. « jean-luc » → « Jean-Luc »).
func formatFirstName(s string) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	if s == "" {
		return ""
	}
	var out strings.Builder
	capNext := true
	for _, r := range s {
		if r == ' ' || r == '-' || r == '\'' || r == '’' {
			out.WriteRune(r)
			capNext = true
			continue
		}
		if capNext {
			out.WriteRune(unicode.ToUpper(r))
			capNext = false
		} else {
			out.WriteRune(unicode.ToLower(r))
		}
	}
	return truncRunes(out.String(), 80)
}

// formatLastName met le nom de famille en MAJUSCULES propres (ex. « durand » → « DURAND »).
func formatLastName(s string) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	return truncRunes(strings.ToUpper(s), 80)
}

func truncRunes(s string, max int) string {
	r := []rune(s)
	if len(r) > max {
		return string(r[:max])
	}
	return s
}

func normEmail(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func displayName(first, last, slug string) string {
	full := strings.TrimSpace(strings.TrimSpace(first) + " " + strings.TrimSpace(last))
	if full != "" {
		return full
	}
	return slug
}

// slugFromName fabrique un identifiant interne unique à partir de « Prénom NOM » ou de l'email.
func (a *App) slugFromIdentity(first, last, email string) string {
	raw := strings.ToLower(strings.TrimSpace(first + "-" + last))
	if raw == "-" || raw == "" {
		local, _, _ := strings.Cut(email, "@")
		raw = strings.ToLower(local)
	}
	// Translittération simple des accents français courants.
	repl := strings.NewReplacer(
		"à", "a", "â", "a", "ä", "a", "é", "e", "è", "ê", "ë", "e",
		"î", "i", "ï", "i", "ô", "o", "ö", "o", "ù", "u", "û", "u", "ü", "u",
		"ç", "c", "œ", "oe", "æ", "ae",
	)
	raw = repl.Replace(raw)
	var b strings.Builder
	prevDash := true
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash {
			b.WriteByte('-')
			prevDash = true
		}
	}
	base := strings.Trim(b.String(), "-")
	if len(base) < 3 {
		base = "user-" + newToken(4)
	}
	if len(base) > 26 {
		base = strings.TrimRight(base[:26], "-")
	}
	candidate := base
	for i := 2; i < 1000; i++ {
		var exists int
		if a.db.QueryRow(`SELECT COUNT(*) FROM spaces WHERE slug = ?`, candidate).Scan(&exists) == nil && exists == 0 {
			return candidate
		}
		candidate = base + "-" + strings.ToLower(newToken(2))
	}
	return "u-" + newToken(6)
}

func (a *App) avatarPath(spaceID string) string {
	return filepath.Join(a.cfg.DataDir, "avatars", spaceID)
}

func (a *App) handleUpdateProfile(w http.ResponseWriter, r *http.Request, s *session) {
	var in struct {
		FirstName string `json:"firstName"`
		LastName  string `json:"lastName"`
		Email     string `json:"email"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	first := formatFirstName(in.FirstName)
	last := formatLastName(in.LastName)
	email := normEmail(in.Email)
	if first == "" || last == "" {
		jsonErr(w, http.StatusBadRequest, "bad_name", "Prénom et nom requis.")
		return
	}
	if email == "" || !emailRe.MatchString(email) {
		jsonErr(w, http.StatusBadRequest, "bad_email", "Adresse e-mail invalide.")
		return
	}
	var other string
	err := a.db.QueryRow(`SELECT id FROM spaces WHERE LOWER(email) = ? AND id != ?`, email, s.SpaceID).Scan(&other)
	if err == nil {
		jsonErr(w, http.StatusConflict, "email_taken", "Cette adresse e-mail est déjà utilisée.")
		return
	}
	if err != sql.ErrNoRows {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	if _, err := a.db.Exec(`UPDATE spaces SET first_name = ?, last_name = ?, email = ? WHERE id = ?`,
		nullableStr(first), nullableStr(last), nullableStr(email), s.SpaceID); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") && strings.Contains(err.Error(), "email") {
			jsonErr(w, http.StatusConflict, "email_taken", "Cette adresse e-mail est déjà utilisée.")
		} else {
			jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"firstName":   first,
		"lastName":    last,
		"displayName": displayName(first, last, s.Slug),
		"email":       email,
	})
}

func (a *App) handleUploadAvatar(w http.ResponseWriter, r *http.Request, s *session) {
	r.Body = http.MaxBytesReader(w, r.Body, maxAvatarBytes)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		jsonErr(w, http.StatusRequestEntityTooLarge, "too_large", "Image trop lourde (512 Ko max).")
		return
	}
	ctype := http.DetectContentType(data)
	if ctype != "image/png" && ctype != "image/jpeg" && ctype != "image/webp" {
		jsonErr(w, http.StatusBadRequest, "bad_image", "Format accepté : PNG, JPEG ou WebP.")
		return
	}
	dir := filepath.Join(a.cfg.DataDir, "avatars")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	if err := os.WriteFile(a.avatarPath(s.SpaceID), data, 0o600); err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	a.db.Exec(`UPDATE spaces SET has_avatar = 1 WHERE id = ?`, s.SpaceID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) handleDeleteAvatar(w http.ResponseWriter, r *http.Request, s *session) {
	_ = os.Remove(a.avatarPath(s.SpaceID))
	a.db.Exec(`UPDATE spaces SET has_avatar = 0 WHERE id = ?`, s.SpaceID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) handleGetAvatar(w http.ResponseWriter, r *http.Request, s *session) {
	var has int
	if err := a.db.QueryRow(`SELECT has_avatar FROM spaces WHERE id = ?`, s.SpaceID).Scan(&has); err != nil || has == 0 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	data, err := os.ReadFile(a.avatarPath(s.SpaceID))
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	ctype := http.DetectContentType(data)
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(data)
}

func (a *App) loadProfile(spaceID string) (first, last, email string, hasAvatar bool) {
	var fn, ln, em sql.NullString
	var av int
	if a.db.QueryRow(`SELECT first_name, last_name, email, has_avatar FROM spaces WHERE id = ?`, spaceID).
		Scan(&fn, &ln, &em, &av) == nil {
		return fn.String, ln.String, em.String, av == 1
	}
	return "", "", "", false
}
