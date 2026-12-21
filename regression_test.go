package main

// Tests de régression : comportements corrigés qui ne doivent jamais régresser.
// Préfixe « TestRegression » pour les lancer seul : go test -run TestRegression ./...

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// publicPostNoRedirect imite publicPost (formulaire simple, Origin « null ») mais sans suivre
// la redirection : renvoie le statut, l'en-tête Location et le corps, pour inspecter l'URL
// PRG ?r=… émise par POST /s/{jeton}/reveal.
func publicPostNoRedirect(t *testing.T, url string) (int, string, []byte) {
	t.Helper()
	req, _ := http.NewRequest("POST", url, strings.NewReader(""))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "null")
	hc := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	res, err := hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Header.Get("Location"), b
}

// revealURL déclenche la révélation publique d'un texte et renvoie l'URL absolue ?r=… de la
// redirection PRG (303), celle qu'un rafraîchissement de page rejouera en GET.
func revealURL(t *testing.T, srv *httptest.Server, tok string) string {
	t.Helper()
	code, loc, _ := publicPostNoRedirect(t, srv.URL+"/s/"+tok+"/reveal")
	if code != http.StatusSeeOther || !strings.Contains(loc, "/s/"+tok+"?r=") {
		t.Fatalf("révélation PRG : attendu 303 vers /s/%s?r=…, reçu %d Location=%q", tok, code, loc)
	}
	return srv.URL + loc
}

func getBody(t *testing.T, url string) (int, string) {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

// 1) Le champ « encrypted » (E2EE retiré) doit être refusé explicitement, même à false :
// un ancien client qui l'envoie ne doit pas croire que son contenu reste chiffré.
// NB : la route de création d'un texte est POST /api/texts (POST /api/items n'existe pas).
func TestRegressionEncryptedFieldRefused(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")

	code, out := c.do("POST", "/api/texts", map[string]any{"text": "bonjour", "ttl": "7d", "encrypted": true})
	if code != 400 || out["error"] != "encryption_removed" {
		t.Errorf("texte avec encrypted:true : attendu 400 encryption_removed, reçu %d %v", code, out)
	}
	code, out = c.do("POST", "/api/uploads", map[string]any{"name": "a.bin", "size": 3, "ttl": "7d", "encrypted": false})
	if code != 400 || out["error"] != "encryption_removed" {
		t.Errorf("envoi avec encrypted:false (présence du champ suffit) : attendu 400 encryption_removed, reçu %d %v", code, out)
	}
	if n := len(items(c)); n != 0 {
		t.Fatalf("aucun élément n'aurait dû être créé, %d présent(s)", n)
	}
}

// 2) Le cache PRG des textes révélés ne doit jamais survivre à la révocation du lien ni à
// l'édition du texte : l'URL ?r=… déjà émise ne doit plus servir l'ancien contenu.
func TestRegressionPRGCacheRevocable(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")

	// Scénario 1 : révocation du lien par son propriétaire.
	_, out := c.do("POST", "/api/texts", map[string]any{"text": "secret-prg-42", "ttl": "7d"})
	id1 := out["id"].(string)
	tok1, _ := createShare(c, id1, map[string]any{"ttl": "7d"})
	u1 := revealURL(t, srv, tok1)

	code, page := getBody(t, u1)
	if code != 200 || !strings.Contains(page, "secret-prg-42") {
		t.Fatalf("URL PRG après révélation : attendu 200 avec le texte, reçu %d", code)
	}
	if code, _ := c.do("DELETE", "/api/shares/"+tok1, nil); code != 200 {
		t.Fatalf("révocation du lien : attendu 200, reçu %d", code)
	}
	code, page = getBody(t, u1)
	if code != 404 || strings.Contains(page, "secret-prg-42") {
		t.Fatalf("URL PRG après révocation : attendu 404 sans le texte, reçu %d (texte présent : %v)", code, strings.Contains(page, "secret-prg-42"))
	}

	// Scénario 2 : édition du texte après révélation.
	_, out = c.do("POST", "/api/texts", map[string]any{"text": "ancien texte", "ttl": "7d"})
	id2 := out["id"].(string)
	tok2, _ := createShare(c, id2, map[string]any{"ttl": "7d"})
	u2 := revealURL(t, srv, tok2)
	if code, page = getBody(t, u2); code != 200 || !strings.Contains(page, "ancien texte") {
		t.Fatalf("URL PRG avant édition : attendu 200 avec l'ancien texte, reçu %d", code)
	}
	if code, _ := c.do("PATCH", "/api/items/"+id2, map[string]any{"text": "nouveau texte"}); code != 200 {
		t.Fatalf("édition du texte : attendu 200, reçu %d", code)
	}
	if _, page = getBody(t, u2); strings.Contains(page, "ancien texte") {
		t.Fatal("l'ancienne URL PRG sert encore l'ancien texte après édition")
	}
}

// 3) L'unicité de l'email ignore la casse : deux espaces ne peuvent pas partager la même
// adresse, quelle que soit la casse saisie.
func TestRegressionEmailUniqueIgnoreCase(t *testing.T) {
	_, srv := newTestServer(t, nil)
	code, out := newClient(t, srv).do("POST", "/api/spaces", map[string]string{
		"space": "alpha", "email": "dup@example.fr", "password": "motdepasse-solide", "invite": testInvite,
	})
	if code != 201 {
		t.Fatalf("première inscription : attendu 201, reçu %d %v", code, out)
	}
	code, out = newClient(t, srv).do("POST", "/api/spaces", map[string]string{
		"space": "beta", "email": "DUP@Example.FR", "password": "motdepasse-solide", "invite": testInvite,
	})
	if code != 409 || out["error"] != "email_taken" {
		t.Fatalf("même email en casse différente : attendu 409 email_taken, reçu %d %v", code, out)
	}
}

// 4) Changer le mot de passe révoque les jetons d'API : un script avec un jeton volé ne
// doit pas survivre au changement d'identifiant de son propriétaire.
func TestRegressionPasswordChangeRevokesAPIToken(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")
	tok := newAPIToken(c)
	if code, _ := apiReq(t, srv, tok, "GET", "/api/items", nil); code != 200 {
		t.Fatalf("jeton valide avant changement : attendu 200, reçu %d", code)
	}
	if code, out := c.do("POST", "/api/account/password", map[string]string{
		"current": "motdepasse-solide", "next": "nouveau-motdepasse",
	}); code != 200 {
		t.Fatalf("changement de mot de passe : attendu 200, reçu %d %v", code, out)
	}
	if code, _ := apiReq(t, srv, tok, "GET", "/api/items", nil); code != 401 {
		t.Fatalf("ancien jeton après changement de mot de passe : attendu 401, reçu %d", code)
	}
}

// 5) Un fichier absent du disque ne doit jamais consommer un téléchargement : la lecture
// n'est réservée qu'après l'ouverture du fichier.
func TestRegressionMissingFileNoConsume(t *testing.T) {
	app, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")
	id := upload(c, "a.bin", []byte("contenu unique"), 1)

	var spaceID string
	if err := app.db.QueryRow(`SELECT space_id FROM items WHERE id = ?`, id).Scan(&spaceID); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(app.filePath(spaceID, id)); err != nil {
		t.Fatal(err)
	}
	if code, _ := c.raw("/api/items/"+id+"/raw", nil); code != 404 {
		t.Fatalf("fichier absent du disque : attendu 404, reçu %d", code)
	}
	var reads int
	if err := app.db.QueryRow(`SELECT reads FROM items WHERE id = ?`, id).Scan(&reads); err != nil {
		t.Fatalf("l'élément aurait dû survivre à l'échec : %v", err)
	}
	if reads != 0 {
		t.Fatalf("le téléchargement avorté a consommé une lecture : reads=%d", reads)
	}
}

// 6) Un « linkMax » invalide est refusé AVANT toute écriture : pas de fichier importé
// orphelin sans lien, ni de lien aux limites nulles.
func TestRegressionInvalidLinkMax(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")
	code, out := c.do("PUT", "/api/files/note.txt?share=1&linkMax=abc", []byte("contenu"))
	if code != 400 {
		t.Fatalf("linkMax invalide : attendu 400, reçu %d %v", code, out)
	}
	if n := len(items(c)); n != 0 {
		t.Fatalf("le fichier refusé a été gardé : %d élément(s)", n)
	}
}

// 7) Un lien simple accepte une note (PATCH) : elle est enregistrée, affichée sur /s/ et
// toute modification incrémente reveal_version, qui invalide les URL PRG déjà émises.
func TestRegressionShareNotePatch(t *testing.T) {
	app, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")
	_, out := c.do("POST", "/api/texts", map[string]any{"text": "bonjour", "ttl": "7d"})
	id := out["id"].(string)
	tok, _ := createShare(c, id, map[string]any{"ttl": "7d"})

	var v0 int
	if err := app.db.QueryRow(`SELECT reveal_version FROM shares WHERE token = ?`, tok).Scan(&v0); err != nil {
		t.Fatal(err)
	}
	code, up := c.do("PATCH", "/api/shares/"+tok, map[string]any{"note": "À lire avant vendredi"})
	if code != 200 {
		t.Fatalf("PATCH note : attendu 200, reçu %d %v", code, up)
	}
	if got := up["share"].(map[string]any)["note"]; got != "À lire avant vendredi" {
		t.Fatalf("note non renvoyée par le PATCH : %v", got)
	}
	var v1 int
	if err := app.db.QueryRow(`SELECT reveal_version FROM shares WHERE token = ?`, tok).Scan(&v1); err != nil {
		t.Fatal(err)
	}
	if v1 != v0+1 {
		t.Fatalf("reveal_version devrait être incrémenté par le PATCH : %d → %d", v0, v1)
	}
	code, page := newClient(t, srv).raw("/s/"+tok, nil)
	if code != 200 || !strings.Contains(string(page), "À lire avant vendredi") {
		t.Fatalf("page /s/ sans la note : %d", code)
	}
}

// failAfterWriter est un http.ResponseWriter qui coupe la connexion au-delà de limit octets :
// il simule un client parti en plein téléchargement de ZIP.
type failAfterWriter struct {
	h       http.Header
	limit   int
	written int
	code    int
}

func (w *failAfterWriter) Header() http.Header  { return w.h }
func (w *failAfterWriter) WriteHeader(code int) { w.code = code }
func (w *failAfterWriter) Write(p []byte) (int, error) {
	if w.written+len(p) > w.limit {
		return 0, errors.New("connexion coupée par le client")
	}
	w.written += len(p)
	return len(p), nil
}

// 8) Le ZIP d'un lot à téléchargements limités qui échoue en cours d'envoi rend son
// téléchargement réservé : le destinataire peut réessayer tant qu'il reste des essais.
func TestRegressionBatchZipInterruptedRefunds(t *testing.T) {
	app, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")
	f1 := upload(c, "un.txt", []byte("111"), 0)
	f2 := upload(c, "deux.txt", []byte("222"), 0)
	code, out := c.do("POST", "/api/shares", map[string]any{"itemIds": []string{f1, f2}, "ttl": "1d", "maxDownloads": 1})
	if code != 201 {
		t.Fatalf("création du lot : %d %v", code, out)
	}
	tok := out["share"].(map[string]any)["token"].(string)

	b, state := app.findBatch(tok, true)
	if b == nil || state != "ok" {
		t.Fatalf("lot introuvable ou inutilisable : state=%q", state)
	}
	w := &failAfterWriter{h: http.Header{}, limit: 16}
	req := httptest.NewRequest("POST", "/s/"+tok+"/dl", nil)
	app.handleBatchDownload(w, req, b, state)

	var downloads int
	if err := app.db.QueryRow(`SELECT downloads FROM share_batches WHERE token = ?`, tok).Scan(&downloads); err != nil {
		t.Fatal(err)
	}
	if downloads != 0 {
		t.Fatalf("téléchargement interrompu non rendu : downloads=%d au lieu de 0", downloads)
	}
}

// 9) Une base en version 2 contenant des emails dupliqués (casse différente) doit faire
// échouer openDB avec une erreur qui nomme la migration, pas démarrer sur des comptes
// ambigus.
func TestRegressionMigrationDuplicateEmail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "doublons.sqlite")
	db, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	// Simule une base v2 : l'index unique sur l'email n'existait pas encore, sinon la
	// seconde insertion serait refusée par la base elle-même.
	if _, err := db.Exec(`DROP INDEX IF EXISTS spaces_email_unique`); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	for _, sp := range []struct{ slug, email string }{
		{"alpha", "dup@example.fr"},
		{"beta", "DUP@Example.FR"},
	} {
		if _, err := db.Exec(`INSERT INTO spaces (id, slug, pass_hash, email, created_at) VALUES (?, ?, ?, ?, ?)`,
			newID(), sp.slug, "hash", sp.email, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`PRAGMA user_version = 2`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	_, err = openDB(path)
	if err == nil {
		t.Fatal("openDB devait refuser une base avec des emails dupliqués")
	}
	if !strings.Contains(err.Error(), "migration") {
		t.Fatalf("l'erreur devrait mentionner la migration fautive : %v", err)
	}
}
