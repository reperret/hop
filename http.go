package main

import (
	"encoding/json"
	"io"
	"mime"
	"net"
	"net/http"
	"strings"
)

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

// jsonErr renvoie un code machine (pour le front) et un message lisible (affiché tel quel).
func jsonErr(w http.ResponseWriter, code int, kind, msg string) {
	writeJSON(w, code, map[string]string{"error": kind, "message": msg})
}

// readJSON décode un corps JSON borné. Le champ « encrypted » de l'ancienne mouture est
// refusé explicitement : le chiffrement de bout en bout incomplet a été retiré, et ignorer
// le champ ferait croire à l'appelant que ses données sont chiffrées alors qu'elles sont en clair.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "bad_json", "Requête illisible.")
		return false
	}
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(body, &probe); err != nil {
		jsonErr(w, http.StatusBadRequest, "bad_json", "Requête illisible.")
		return false
	}
	if _, present := probe["encrypted"]; present {
		jsonErr(w, http.StatusBadRequest, "encryption_removed", "Le chiffrement de bout en bout a été retiré : renvoyez le contenu en clair.")
		return false
	}
	if err := json.Unmarshal(body, v); err != nil {
		jsonErr(w, http.StatusBadRequest, "bad_json", "Requête illisible.")
		return false
	}
	return true
}

func (a *App) clientIP(r *http.Request) string {
	if a.cfg.TrustProxy {
		if ip := r.Header.Get("X-Real-IP"); ip != "" {
			return ip
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// setFileHeaders : en-têtes communs à tout fichier servi, depuis l'espace comme depuis un lien
// public. Une seule copie pour que les deux chemins ne divergent jamais sur la sécurité.
func setFileHeaders(w http.ResponseWriter, name, ctype, disposition string) {
	if !mimeRe.MatchString(ctype) {
		ctype = "application/octet-stream"
	}
	cd := mime.FormatMediaType(disposition, map[string]string{"filename": name})
	if cd == "" {
		cd = disposition
	}
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("Content-Disposition", cd)
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
}

const pageCSP = "default-src 'self'; img-src 'self' blob: data:; style-src 'self'; script-src 'self'; " +
	"media-src 'self' blob:; frame-src 'self' blob:; " +
	"connect-src 'self'; font-src 'self'; manifest-src 'self'; worker-src 'self'; " +
	"frame-ancestors 'none'; base-uri 'self'; form-action 'self'"

// secure pose les en-têtes de sécurité sur toute réponse et bloque les requêtes d'écriture
// forgées depuis un autre site : un formulaire ou un <img> tiers ne peut ni ajouter l'en-tête
// X-FC (il faudrait un pré-vol CORS, que l'app ne répond jamais) ni imiter notre Origin.
// Origin « null » est admise : avec Referrer-Policy no-referrer, des navigateurs l'envoient
// même pour nos propres requêtes ; X-FC reste exigé, c'est lui le vrai verrou.
// Les pages publiques /s/ en sont dispensées : sans session, il n'y a rien à usurper, et
// leurs boutons sont de simples formulaires.
// Une requête à jeton d'API (Authorization: Bearer) en est dispensée aussi : un site tiers ne
// peut pas poser cet en-tête sans pré-vol CORS, et une telle requête est authentifiée par le
// jeton SEUL — authed() refuse tout en-tête Authorization, apiOrSession() ignore alors le cookie.
func (a *App) secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer") // le lien d'appairage porte un jeton dans l'URL
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Robots-Tag", "noindex, nofollow")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.Set("Content-Security-Policy", pageCSP)
		bearer := strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ")
		publicPath := strings.HasPrefix(r.URL.Path, "/s/") || strings.HasPrefix(r.URL.Path, "/d/")
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !publicPath && !bearer {
			origin := r.Header.Get("Origin")
			if r.Header.Get("X-FC") != "1" || (origin != "" && origin != "null" && origin != a.cfg.origin) {
				jsonErr(w, http.StatusForbidden, "forbidden", "Requête refusée.")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
