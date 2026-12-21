package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const cookieName = "fc_session"

var slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,30}[a-z0-9]$`)

type session struct {
	ID      string
	SpaceID string
	Slug    string
}

func newToken(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func newID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// randomAlphabet tire n caractères uniformément dans alphabet : rejection sampling au-delà
// du dernier multiple de len(alphabet) dans 256, pour qu'aucun caractère ne soit favorisé.
func randomAlphabet(alphabet string, n int) string {
	alphaLen := len(alphabet)
	limit := 256 - 256%alphaLen
	out := make([]byte, 0, n)
	b := make([]byte, 1)
	for len(out) < n {
		rand.Read(b)
		if int(b[0]) < limit {
			out = append(out, alphabet[int(b[0])%alphaLen])
		}
	}
	return string(out)
}

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

func normSlug(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func (a *App) cookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name: cookieName, Value: value, Path: a.cfg.BasePath + "/", MaxAge: maxAge,
		HttpOnly: true, Secure: a.cfg.CookieSecure, SameSite: http.SameSiteLaxMode,
	}
}

func (a *App) createSession(w http.ResponseWriter, r *http.Request, spaceID string) error {
	tok := newToken(32)
	now := time.Now().Unix()
	_, err := a.db.Exec(`INSERT INTO sessions (token_hash, id, space_id, label, created_at, last_seen, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		hashToken(tok), newID(), spaceID, deviceLabel(r.UserAgent()), now, now, now+int64(sessionTTL/time.Second))
	if err != nil {
		return err
	}
	http.SetCookie(w, a.cookie(tok, int(sessionTTL/time.Second)))
	return nil
}

// sessionFor retrouve la session du cookie. Elle glisse : au plus une fois par heure, l'échéance
// est repoussée de 30 jours (base ET cookie), si bien qu'un appareil utilisé ne se déconnecte jamais.
func (a *App) sessionFor(w http.ResponseWriter, r *http.Request) (*session, error) {
	c, err := r.Cookie(cookieName)
	if err != nil || c.Value == "" {
		return nil, nil
	}
	h := hashToken(c.Value)
	var s session
	var lastSeen, exp int64
	err = a.db.QueryRow(`SELECT se.id, se.space_id, sp.slug, se.last_seen, se.expires_at
		FROM sessions se JOIN spaces sp ON sp.id = se.space_id WHERE se.token_hash = ?`, h).
		Scan(&s.ID, &s.SpaceID, &s.Slug, &lastSeen, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	if exp <= now {
		a.db.Exec(`DELETE FROM sessions WHERE token_hash = ?`, h)
		return nil, nil
	}
	if now-lastSeen > 3600 {
		a.db.Exec(`UPDATE sessions SET last_seen = ?, expires_at = ? WHERE token_hash = ?`,
			now, now+int64(sessionTTL/time.Second), h)
		http.SetCookie(w, a.cookie(c.Value, int(sessionTTL/time.Second)))
	}
	return &s, nil
}

type authedHandler func(http.ResponseWriter, *http.Request, *session)

// authed : session d'appareil (cookie) uniquement. Un jeton d'API n'ouvre que les routes
// déclarées avec apiOrSession (cf. api.go).
func (a *App) authed(h authedHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			jsonErr(w, http.StatusUnauthorized, "token_refused", "Un jeton d'API n'ouvre pas cette fonction.")
			return
		}
		s, err := a.sessionFor(w, r)
		if err != nil {
			jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
			return
		}
		if s == nil {
			jsonErr(w, http.StatusUnauthorized, "unauthorized", "Session expirée, reconnectez-vous.")
			return
		}
		h(w, r, s)
	}
}

func (a *App) handlePublic(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{
		"signup": a.signupOpen(),
		"setup":  a.needsSetup(),
		"demo":   a.cfg.DemoMode,
	})
}

func (a *App) handleLogin(w http.ResponseWriter, r *http.Request) {
	var in struct{ Space, Login, Email, Password string }
	if !readJSON(w, r, &in) {
		return
	}
	ident := strings.ToLower(strings.TrimSpace(in.Space))
	if ident == "" {
		ident = strings.ToLower(strings.TrimSpace(in.Login))
	}
	if ident == "" {
		ident = normEmail(in.Email)
	}
	ipKey, spaceKey := "ip:"+a.clientIP(r), "space:"+ident
	if !a.limiter.allow(ipKey, maxLoginFail) || !a.limiter.allow(spaceKey, maxSpaceFail) {
		jsonErr(w, http.StatusTooManyRequests, "too_many", "Trop d'essais. Réessayez dans quelques minutes.")
		return
	}
	var id, hash string
	var err error
	if strings.Contains(ident, "@") {
		err = a.db.QueryRow(`SELECT id, pass_hash FROM spaces WHERE LOWER(email) = ?`, ident).Scan(&id, &hash)
	} else {
		err = a.db.QueryRow(`SELECT id, pass_hash FROM spaces WHERE slug = ?`, ident).Scan(&id, &hash)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	if id == "" {
		hash = a.dummyHash // même coût bcrypt qu'un vrai essai : la durée ne trahit pas les comptes existants
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Password)) != nil || id == "" {
		a.limiter.fail(ipKey)
		a.limiter.fail(spaceKey)
		jsonErr(w, http.StatusUnauthorized, "bad_credentials", "Identifiant ou mot de passe incorrect.")
		return
	}
	if err := a.createSession(w, r, id); err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) handleCreateSpace(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Space     string `json:"space"`
		FirstName string `json:"firstName"`
		LastName  string `json:"lastName"`
		Email     string `json:"email"`
		Password  string `json:"password"`
		Invite    string `json:"invite"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if !a.signupOpen() {
		jsonErr(w, http.StatusForbidden, "closed", "La création de compte est fermée.")
		return
	}
	ipKey := "ip:" + a.clientIP(r)
	if !a.limiter.allow(ipKey, maxLoginFail) {
		jsonErr(w, http.StatusTooManyRequests, "too_many", "Trop d'essais. Réessayez dans quelques minutes.")
		return
	}
	a.signupMu.Lock()
	defer a.signupMu.Unlock()
	first := formatFirstName(in.FirstName)
	last := formatLastName(in.LastName)
	email := normEmail(in.Email)

	slug := normSlug(in.Space)
	if slug == "" {
		// Nouveau flux d'inscription : Prénom, NOM et Email obligatoires (pas de pseudo).
		if first == "" || last == "" {
			jsonErr(w, http.StatusBadRequest, "bad_name", "Prénom et nom requis.")
			return
		}
		if email == "" {
			jsonErr(w, http.StatusBadRequest, "bad_email", "Adresse e-mail invalide.")
			return
		}
	} else if !slugRe.MatchString(slug) || strings.Contains(slug, "--") {
		jsonErr(w, http.StatusBadRequest, "bad_space", "Nom d'espace : 3 à 32 caractères, minuscules, chiffres ou tirets.")
		return
	}
	if email != "" && !emailRe.MatchString(email) {
		jsonErr(w, http.StatusBadRequest, "bad_email", "Adresse e-mail invalide.")
		return
	}
	if email != "" {
		var exists int
		if err := a.db.QueryRow(`SELECT COUNT(*) FROM spaces WHERE LOWER(email) = ?`, email).Scan(&exists); err != nil {
			jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
			return
		}
		if exists > 0 {
			jsonErr(w, http.StatusConflict, "email_taken", "Un compte existe déjà avec cette adresse e-mail.")
			return
		}
	}
	if slug == "" {
		slug = a.slugFromIdentity(first, last, email)
	}
	if len(in.Password) < 10 || len(in.Password) > 72 { // bcrypt ignore tout au-delà de 72 octets
		jsonErr(w, http.StatusBadRequest, "weak_password", "Mot de passe : 10 à 72 caractères.")
		return
	}
	// Premier démarrage (zéro-config) ou mode démo : pas de code d'invitation requis.
	firstAdmin := a.needsSetup()
	freeSignup := firstAdmin || a.cfg.DemoMode
	master := a.cfg.InviteCode != "" &&
		subtle.ConstantTimeCompare([]byte(strings.TrimSpace(in.Invite)), []byte(a.cfg.InviteCode)) == 1
	inviteID := ""
	if !freeSignup && !master {
		if inviteID = a.claimInvite(in.Invite); inviteID == "" {
			a.limiter.fail(ipKey)
			jsonErr(w, http.StatusForbidden, "bad_invite", "Code d'invitation incorrect, expiré ou déjà utilisé.")
			return
		}
	}
	// Si la création échoue ensuite (nom déjà pris…), l'invitation réservée est rendue.
	release := func() {
		if inviteID != "" {
			a.db.Exec(`UPDATE invites SET used_at = NULL, used_by = NULL WHERE id = ?`, inviteID)
		}
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcryptCost)
	if err != nil {
		release()
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	id := newID()
	isAdm := 0
	if firstAdmin {
		isAdm = 1
	}
	_, err = a.db.Exec(`INSERT INTO spaces (id, slug, pass_hash, is_admin, first_name, last_name, email, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		id, slug, string(hash), isAdm, nullableStr(first), nullableStr(last), nullableStr(email), time.Now().Unix())
	if err != nil {
		release()
		if strings.Contains(err.Error(), "UNIQUE") && strings.Contains(err.Error(), "email") {
			jsonErr(w, http.StatusConflict, "email_taken", "Un compte existe déjà avec cette adresse e-mail.")
			return
		}
		if strings.Contains(err.Error(), "UNIQUE") {
			jsonErr(w, http.StatusConflict, "taken", "Ce compte existe déjà.")
			return
		}
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	if inviteID != "" {
		if _, err := a.db.Exec(`UPDATE invites SET used_by = ? WHERE id = ?`, displayName(first, last, slug), inviteID); err != nil {
			a.db.Exec(`DELETE FROM spaces WHERE id = ?`, id)
			release()
			jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
			return
		}
	}
	if err := a.createSession(w, r, id); err != nil {
		a.db.Exec(`DELETE FROM spaces WHERE id = ?`, id)
		release()
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]bool{"ok": true})
}

func (a *App) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		a.db.Exec(`DELETE FROM sessions WHERE token_hash = ?`, hashToken(c.Value))
	}
	http.SetCookie(w, a.cookie("", -1))
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) handleMe(w http.ResponseWriter, r *http.Request, s *session) {
	first, last, email, hasAv := a.loadProfile(s.SpaceID)
	usage, err := a.usage(s.SpaceID)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	notify := a.cfg.DefaultNotifyEmail
	if email != "" {
		notify = email
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"space": s.Slug, "displayName": displayName(first, last, s.Slug),
		"firstName": first, "lastName": last, "email": email, "hasAvatar": hasAv,
		"usage": usage, "quota": a.spaceQuota(s.SpaceID, s.Slug),
		"maxFile": a.cfg.MaxFile, "maxText": maxText, "admin": a.isAdmin(s.SpaceID, s.Slug),
		"mail": a.mailOnFor(s.SpaceID, s.Slug), "notifyEmail": notify, "demo": a.cfg.DemoMode,
		"version": a.web.version,
	})
}

// revokeSpaceAccess révoque les accès persistants d'un espace. Une session peut être
// préservée lors d'un changement de mot de passe par son propriétaire.
func (a *App) revokeSpaceAccess(spaceID, exceptSessionID string) error {
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if exceptSessionID == "" {
		_, err = tx.Exec(`DELETE FROM sessions WHERE space_id = ?`, spaceID)
	} else {
		_, err = tx.Exec(`DELETE FROM sessions WHERE space_id = ? AND id != ?`, spaceID, exceptSessionID)
	}
	if err != nil {
		return err
	}
	for _, query := range []string{
		`DELETE FROM api_tokens WHERE space_id = ?`,
		`DELETE FROM pair_tokens WHERE space_id = ?`,
		`DELETE FROM login_pairs WHERE space_id = ?`,
	} {
		if _, err := tx.Exec(query, spaceID); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.events.publish(spaceID)
	return nil
}

// handleChangePassword permet à un utilisateur de modifier le mot de passe de son espace
// et révoque les autres sessions, les jetons API et les appairages en cours.
func (a *App) handleChangePassword(w http.ResponseWriter, r *http.Request, s *session) {
	var in struct{ Current, Next string }
	if !readJSON(w, r, &in) {
		return
	}
	if len(in.Next) < 10 || len(in.Next) > 72 {
		jsonErr(w, http.StatusBadRequest, "weak_password", "Nouveau mot de passe : 10 à 72 caractères.")
		return
	}
	var hash string
	if err := a.db.QueryRow(`SELECT pass_hash FROM spaces WHERE id = ?`, s.SpaceID).Scan(&hash); err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Current)) != nil {
		jsonErr(w, http.StatusForbidden, "bad_password", "Mot de passe actuel incorrect.")
		return
	}
	newHash, err := bcrypt.GenerateFromPassword([]byte(in.Next), bcryptCost)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	if _, err := a.db.Exec(`UPDATE spaces SET pass_hash = ? WHERE id = ?`, string(newHash), s.SpaceID); err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	if err := a.revokeSpaceAccess(s.SpaceID, s.ID); err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleDeleteAccount permet à un utilisateur de supprimer définitivement son propre espace.
func (a *App) handleDeleteAccount(w http.ResponseWriter, r *http.Request, s *session) {
	var in struct{ Password string }
	if !readJSON(w, r, &in) {
		return
	}
	var hash string
	if err := a.db.QueryRow(`SELECT pass_hash FROM spaces WHERE id = ?`, s.SpaceID).Scan(&hash); err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Password)) != nil {
		jsonErr(w, http.StatusForbidden, "bad_password", "Mot de passe incorrect.")
		return
	}
	if _, err := a.db.Exec(`DELETE FROM spaces WHERE id = ?`, s.SpaceID); err != nil {
		jsonErr(w, http.StatusInternalServerError, "server", "Erreur serveur.")
		return
	}
	_ = a.removeSpaceFiles(s.SpaceID)
	http.SetCookie(w, a.cookie("", -1))
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// deviceLabel résume l'User-Agent en « Navigateur · Système » pour la liste des appareils.
func deviceLabel(ua string) string {
	osName := "Appareil"
	for _, c := range []struct{ needle, name string }{
		{"iPhone", "iPhone"}, {"iPad", "iPad"}, {"Android", "Android"}, {"Windows", "Windows"},
		{"Macintosh", "Mac"}, {"CrOS", "ChromeOS"}, {"Linux", "Linux"},
	} {
		if strings.Contains(ua, c.needle) {
			osName = c.name
			break
		}
	}
	browser := "Navigateur"
	for _, c := range []struct{ needle, name string }{
		{"Edg/", "Edge"}, {"OPR/", "Opera"}, {"Firefox/", "Firefox"}, {"FxiOS", "Firefox"},
		{"CriOS", "Chrome"}, {"Chrome/", "Chrome"}, {"Safari/", "Safari"},
	} {
		if strings.Contains(ua, c.needle) {
			browser = c.name
			break
		}
	}
	return browser + " · " + osName
}

// limiter compte les échecs récents par clé (IP ou espace) sur une fenêtre glissante.
// En mémoire : un redémarrage remet les compteurs à zéro, ce qui est acceptable pour une seule instance.
type limiter struct {
	mu     sync.Mutex
	window time.Duration
	fails  map[string][]time.Time
}

func newLimiter(window time.Duration) *limiter {
	return &limiter{window: window, fails: map[string][]time.Time{}}
}

func (l *limiter) prune(key string, now time.Time) {
	kept := l.fails[key][:0]
	for _, t := range l.fails[key] {
		if now.Sub(t) < l.window {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 {
		delete(l.fails, key)
	} else {
		l.fails[key] = kept
	}
}

func (l *limiter) allow(key string, max int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.prune(key, time.Now())
	return len(l.fails[key]) < max
}

func (l *limiter) fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.fails[key] = append(l.fails[key], time.Now())
}

func (l *limiter) sweep() {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	for k := range l.fails {
		l.prune(k, now)
	}
}
