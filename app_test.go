package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func init() {
	bcryptCost = bcrypt.MinCost
}

const testInvite = "invitation-de-test"

func newTestServer(t *testing.T, mutate func(*Config)) (*App, *httptest.Server) {
	t.Helper()
	cfg := Config{
		DataDir: t.TempDir(), PublicURL: "http://example.test", origin: "http://example.test",
		InviteCode: testInvite, SpaceQuota: 64 << 20, MaxFile: 32 << 20, CookieSecure: false,
	}
	if mutate != nil {
		mutate(&cfg)
	}
	app, err := newApp(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(app.routes())
	t.Cleanup(func() { srv.Close(); app.db.Close() })
	return app, srv
}

type client struct {
	t    *testing.T
	base string
	http *http.Client
}

func newClient(t *testing.T, srv *httptest.Server) *client {
	jar, _ := cookiejar.New(nil)
	return &client{t: t, base: srv.URL, http: &http.Client{Jar: jar}}
}

// do envoie une requête de l'app (en-tête X-FC compris) et décode la réponse JSON éventuelle.
func (c *client) do(method, path string, body any) (int, map[string]any) {
	c.t.Helper()
	var rd io.Reader
	if b, ok := body.([]byte); ok {
		rd = bytes.NewReader(b)
	} else if body != nil {
		j, _ := json.Marshal(body)
		rd = bytes.NewReader(j)
	}
	req, _ := http.NewRequest(method, c.base+path, rd)
	req.Header.Set("X-FC", "1")
	res, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	out := map[string]any{}
	json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func (c *client) raw(path string, hdr map[string]string) (int, []byte) {
	c.t.Helper()
	req, _ := http.NewRequest(http.MethodGet, c.base+path, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, b
}

func (c *client) signup(space string) {
	c.t.Helper()
	if code, out := c.do("POST", "/api/spaces", map[string]string{"space": space, "password": "motdepasse-solide", "invite": testInvite}); code != 201 {
		c.t.Fatalf("création de %s : %d %v", space, code, out)
	}
}

func items(c *client) []any {
	c.t.Helper()
	code, out := c.do("GET", "/api/items", nil)
	if code != 200 {
		c.t.Fatalf("liste : %d %v", code, out)
	}
	return out["items"].([]any)
}

// upload pousse un fichier en morceaux, dans le désordre pour vérifier l'écriture à l'offset.
func upload(c *client, name string, data []byte, maxReads int) string {
	c.t.Helper()
	code, out := c.do("POST", "/api/uploads", map[string]any{"name": name, "size": len(data), "mime": "application/octet-stream", "ttl": "7d", "maxReads": maxReads})
	if code != 201 {
		c.t.Fatalf("création envoi : %d %v", code, out)
	}
	id := out["id"].(string)
	n := int(out["chunks"].(float64))
	for i := n - 1; i >= 0; i-- {
		end := min(len(data), (i+1)*int(chunkSize))
		if code, out := c.do("PUT", fmt.Sprintf("/api/uploads/%s/%d", id, i), data[i*int(chunkSize):end]); code != 200 {
			c.t.Fatalf("morceau %d : %d %v", i, code, out)
		}
	}
	if code, out := c.do("POST", "/api/uploads/"+id+"/complete", nil); code != 200 {
		c.t.Fatalf("validation : %d %v", code, out)
	}
	return id
}

func TestWriteRequiresHeader(t *testing.T) {
	_, srv := newTestServer(t, nil)
	res, err := http.Post(srv.URL+"/api/login", "application/json", strings.NewReader(`{"space":"a","password":"b"}`))
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 403 {
		t.Fatalf("sans X-FC : attendu 403, reçu %d", res.StatusCode)
	}
	req, _ := http.NewRequest("POST", srv.URL+"/api/login", strings.NewReader(`{}`))
	req.Header.Set("X-FC", "1")
	req.Header.Set("Origin", "https://evil.example")
	res, _ = http.DefaultClient.Do(req)
	if res.StatusCode != 403 {
		t.Fatalf("Origin étrangère : attendu 403, reçu %d", res.StatusCode)
	}
}

func TestSignupRules(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	if code, _ := c.do("POST", "/api/spaces", map[string]string{"space": "alice", "password": "motdepasse-solide", "invite": "faux"}); code != 403 {
		t.Fatalf("mauvaise invitation : attendu 403, reçu %d", code)
	}
	if code, _ := c.do("POST", "/api/spaces", map[string]string{"space": "Ré my", "password": "motdepasse-solide", "invite": testInvite}); code != 400 {
		t.Fatalf("nom invalide : attendu 400, reçu %d", code)
	}
	if code, _ := c.do("POST", "/api/spaces", map[string]string{"space": "alice", "password": "court", "invite": testInvite}); code != 400 {
		t.Fatalf("mot de passe court : attendu 400, reçu %d", code)
	}
	c.signup("alice")
	if code, _ := newClient(t, srv).do("POST", "/api/spaces", map[string]string{"space": "alice", "password": "motdepasse-solide", "invite": testInvite}); code != 409 {
		t.Fatalf("doublon : attendu 409, reçu %d", code)
	}
}

func TestSignupClosedWithoutInvite(t *testing.T) {
	_, srv := newTestServer(t, func(c *Config) { c.InviteCode = "" })
	// Premier démarrage zéro-config : le 1er espace est créé sans invitation et devient admin.
	first := newClient(t, srv)
	if code, _ := first.do("POST", "/api/spaces", map[string]string{"space": "alice", "password": "motdepasse-solide", "invite": ""}); code != 201 {
		t.Fatalf("premier espace zéro-config : attendu 201, reçu %d", code)
	}
	_, me := first.do("GET", "/api/me", nil)
	if me["admin"] != true {
		t.Fatalf("premier espace devait être admin : %v", me)
	}
	// Ensuite, sans invitation, la création d'un 2e espace est refusée.
	if code, _ := newClient(t, srv).do("POST", "/api/spaces", map[string]string{"space": "autre", "password": "motdepasse-solide", "invite": ""}); code != 403 {
		t.Fatalf("création sans invitation : attendu 403, reçu %d", code)
	}
}

func TestLoginRateLimit(t *testing.T) {
	_, srv := newTestServer(t, nil)
	newClient(t, srv).signup("alice")
	c := newClient(t, srv)
	for i := 0; i < maxLoginFail; i++ {
		if code, _ := c.do("POST", "/api/login", map[string]string{"space": "alice", "password": "mauvais"}); code != 401 {
			t.Fatalf("essai %d : attendu 401, reçu %d", i, code)
		}
	}
	if code, _ := c.do("POST", "/api/login", map[string]string{"space": "alice", "password": "motdepasse-solide"}); code != 429 {
		t.Fatalf("après %d échecs : attendu 429 même avec le bon mot de passe, reçu %d", maxLoginFail, code)
	}
}

func TestSpaceIsolation(t *testing.T) {
	_, srv := newTestServer(t, nil)
	a, b := newClient(t, srv), newClient(t, srv)
	a.signup("alice")
	b.signup("bob")
	if code, _ := a.do("POST", "/api/texts", map[string]any{"text": "secret d'alice", "ttl": "7d"}); code != 201 {
		t.Fatalf("ajout texte : %d", code)
	}
	fileID := upload(a, "a.bin", []byte("contenu d'alice"), 0)

	if n := len(items(b)); n != 0 {
		t.Fatalf("bob voit %d élément(s) d'alice", n)
	}
	if code, _ := b.raw("/api/items/"+fileID+"/raw", nil); code != 404 {
		t.Fatalf("bob télécharge le fichier d'alice : %d", code)
	}
	if code, _ := b.do("DELETE", "/api/items/"+fileID, nil); code != 404 {
		t.Fatalf("bob supprime le fichier d'alice : %d", code)
	}
	if code, _ := b.do("PUT", "/api/uploads/"+fileID+"/0", []byte("x")); code != 404 {
		t.Fatalf("bob écrit dans un envoi d'alice : %d", code)
	}
	b.do("DELETE", "/api/items", nil)
	if n := len(items(a)); n != 2 {
		t.Fatalf("alice devrait garder 2 éléments, en a %d", n)
	}
}

func TestChunkedUploadAndRange(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")
	data := bytes.Repeat([]byte("0123456789abcdef"), int(chunkSize)/16+100) // 2 morceaux, le dernier partiel
	id := upload(c, "gros.bin", data, 0)

	code, got := c.raw("/api/items/"+id+"/raw", nil)
	if code != 200 || !bytes.Equal(got, data) {
		t.Fatalf("téléchargement complet : %d, %d octets sur %d", code, len(got), len(data))
	}
	code, got = c.raw("/api/items/"+id+"/raw", map[string]string{"Range": "bytes=10-19"})
	if code != 206 || string(got) != string(data[10:20]) {
		t.Fatalf("Range : %d %q", code, got)
	}
}

func TestChunkSizeChecked(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")
	_, out := c.do("POST", "/api/uploads", map[string]any{"name": "x", "size": 100, "ttl": "1d"})
	id := out["id"].(string)
	if code, _ := c.do("PUT", "/api/uploads/"+id+"/0", make([]byte, 99)); code != 400 {
		t.Fatalf("morceau trop court : attendu 400, reçu %d", code)
	}
	if code, _ := c.do("POST", "/api/uploads/"+id+"/complete", nil); code != 409 {
		t.Fatalf("validation incomplète : attendu 409, reçu %d", code)
	}
}

func TestQuota(t *testing.T) {
	_, srv := newTestServer(t, func(c *Config) { c.SpaceQuota = 1000 })
	c := newClient(t, srv)
	c.signup("alice")
	if code, _ := c.do("POST", "/api/uploads", map[string]any{"name": "x", "size": 2000, "ttl": "1d"}); code != 413 {
		t.Fatalf("dépassement de quota : attendu 413, reçu %d", code)
	}
	if code, _ := c.do("POST", "/api/texts", map[string]any{"text": strings.Repeat("a", 1500), "ttl": "1d"}); code != 413 {
		t.Fatalf("texte au-delà du quota : attendu 413, reçu %d", code)
	}
}

func TestQuotaOverride(t *testing.T) {
	_, srv := newTestServer(t, func(c *Config) {
		c.SpaceQuota = 1000
		c.Quotas = map[string]int64{"alice": 5000}
	})
	big := newClient(t, srv)
	big.signup("alice")
	if code, _ := big.do("POST", "/api/uploads", map[string]any{"name": "x", "size": 2000, "ttl": "1d"}); code != 201 {
		t.Fatalf("espace avec exception : attendu 201, reçu %d", code)
	}
	other := newClient(t, srv)
	other.signup("autre")
	if code, _ := other.do("POST", "/api/uploads", map[string]any{"name": "x", "size": 2000, "ttl": "1d"}); code != 413 {
		t.Fatalf("autre espace : attendu 413, reçu %d", code)
	}
}

func TestSingleDownload(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")
	id := upload(c, "unique.txt", []byte("une seule fois"), 1)
	if code, _ := c.raw("/api/items/"+id+"/raw?inline=1", map[string]string{"Range": "bytes=0-3"}); code != 200 {
		t.Fatalf("premier téléchargement (Range ignoré) : attendu 200, reçu %d", code)
	}
	if code, _ := c.raw("/api/items/"+id+"/raw", nil); code == 200 {
		t.Fatal("second téléchargement accepté")
	}
	if n := len(items(c)); n != 0 {
		t.Fatalf("le fichier à usage unique devrait être effacé, il reste %d élément(s)", n)
	}
}

func TestLimitedText(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")
	_, out := c.do("POST", "/api/texts", map[string]any{"text": "mot de passe wifi", "ttl": "1d", "maxReads": 2})
	id := out["id"].(string)
	list := items(c)
	if it := list[0].(map[string]any); it["text"] != nil || it["locked"] != true {
		t.Fatalf("un texte limité ne doit pas sortir dans la liste : %v", it)
	}
	for i := 0; i < 2; i++ {
		if code, out := c.do("POST", "/api/items/"+id+"/reveal", nil); code != 200 || out["text"] != "mot de passe wifi" {
			t.Fatalf("lecture %d : %d %v", i+1, code, out)
		}
	}
	if code, _ := c.do("POST", "/api/items/"+id+"/reveal", nil); code == 200 {
		t.Fatal("troisième lecture acceptée")
	}
	if n := len(items(c)); n != 0 {
		t.Fatalf("texte épuisé encore listé (%d)", n)
	}
}

func TestTTLValidation(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")
	for ttl, want := range map[string]int{"1h": 201, "3d": 201, "365d": 201, "never": 201, "366d": 400, "0d": 400, "2w": 400} {
		if code, _ := c.do("POST", "/api/texts", map[string]any{"text": "x", "ttl": ttl}); code != want {
			t.Errorf("ttl %q : attendu %d, reçu %d", ttl, want, code)
		}
	}
	if code, _ := c.do("POST", "/api/texts", map[string]any{"text": "x", "ttl": "1d", "maxReads": 101}); code != 400 {
		t.Errorf("maxReads 101 : attendu 400, reçu %d", code)
	}
}

func TestExpirySweep(t *testing.T) {
	app, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")
	upload(c, "vieux.bin", []byte("périmé"), 0)
	app.db.Exec(`UPDATE items SET expires_at = ?`, time.Now().Unix()-1)
	app.sweep()
	var n int
	app.db.QueryRow(`SELECT COUNT(*) FROM items`).Scan(&n)
	if n != 0 {
		t.Fatalf("élément expiré non effacé (%d)", n)
	}
}

func TestPairingIsSingleUse(t *testing.T) {
	_, srv := newTestServer(t, nil)
	pc := newClient(t, srv)
	pc.signup("alice")
	_, out := pc.do("POST", "/api/pair", nil)
	link := strings.TrimPrefix(out["url"].(string), "http://example.test")

	phone := newClient(t, srv)
	if code, _ := phone.raw(link, nil); code != 200 { // suit la redirection vers l'app
		t.Fatalf("appairage : %d", code)
	}
	if code, _ := phone.do("GET", "/api/me", nil); code != 200 {
		t.Fatalf("le téléphone appairé n'est pas connecté : %d", code)
	}
	other := newClient(t, srv)
	other.raw(link, nil)
	if code, _ := other.do("GET", "/api/me", nil); code != 401 {
		t.Fatalf("lien réutilisé : attendu 401, reçu %d", code)
	}

	_, out = pc.do("GET", "/api/devices", nil)
	if n := len(out["devices"].([]any)); n != 2 {
		t.Fatalf("2 appareils attendus, %d listés", n)
	}
}

func TestRevokeDevice(t *testing.T) {
	_, srv := newTestServer(t, nil)
	pc := newClient(t, srv)
	pc.signup("alice")
	phone := newClient(t, srv)
	if code, _ := phone.do("POST", "/api/login", map[string]string{"space": "alice", "password": "motdepasse-solide"}); code != 200 {
		t.Fatalf("connexion : %d", code)
	}
	_, out := pc.do("GET", "/api/devices", nil)
	for _, d := range out["devices"].([]any) {
		if dev := d.(map[string]any); dev["current"] != true {
			pc.do("DELETE", "/api/devices/"+dev["id"].(string), nil)
		}
	}
	if code, _ := phone.do("GET", "/api/items", nil); code != 401 {
		t.Fatalf("appareil retiré encore connecté : %d", code)
	}
}

// publicPost imite le bouton d'une page publique : formulaire simple, sans cookie ni X-FC,
// Origin « null » comme l'envoient les navigateurs sous Referrer-Policy no-referrer.
func publicPost(t *testing.T, url string) (int, []byte) {
	t.Helper()
	req, _ := http.NewRequest("POST", url, strings.NewReader(""))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "null")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, b
}

func createShare(c *client, itemID string, body map[string]any) (token string, out map[string]any) {
	c.t.Helper()
	code, out := c.do("POST", "/api/items/"+itemID+"/shares", body)
	if code != 201 {
		c.t.Fatalf("création du lien : %d %v", code, out)
	}
	return out["share"].(map[string]any)["token"].(string), out
}

func TestPublicShareUnlimited(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")
	data := []byte("rapport annuel")
	id := upload(c, "rapport.pdf", data, 0)
	tok, _ := createShare(c, id, map[string]any{"ttl": "7d", "maxDownloads": 0})

	anon := newClient(t, srv) // aucun espace, aucune session
	code, page := anon.raw("/s/"+tok, nil)
	if code != 200 || !strings.Contains(string(page), "rapport.pdf") {
		t.Fatalf("page publique : %d", code)
	}
	if code, got := anon.raw("/s/"+tok+"/dl", nil); code != 200 || !bytes.Equal(got, data) {
		t.Fatalf("téléchargement public : %d %q", code, got)
	}
	if code, got := anon.raw("/s/"+tok+"/dl", map[string]string{"Range": "bytes=0-6"}); code != 206 || string(got) != "rapport" {
		t.Fatalf("Range sur lien illimité : %d %q", code, got)
	}
	if code, _ := anon.do("GET", "/api/items", nil); code != 401 {
		t.Fatalf("le lien ne doit donner aucun accès à l'espace : %d", code)
	}
}

func TestPublicShareSingleUse(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")
	id := upload(c, "photo.jpg", []byte("octets de la photo"), 0)
	tok, _ := createShare(c, id, map[string]any{"ttl": "1d", "maxDownloads": 1})

	// Un robot d'aperçu (WhatsApp, Slack…) ouvre la page et suit les liens en GET : rien n'est consommé.
	for i := 0; i < 3; i++ {
		if code, _ := http.Get(srv.URL + "/s/" + tok); code.StatusCode != 200 {
			t.Fatalf("ouverture %d de la page : %d", i, code.StatusCode)
		}
	}
	if res, _ := http.Get(srv.URL + "/s/" + tok + "/dl"); res.Request.URL.Path != "/s/"+tok {
		t.Fatalf("un GET sur un lien limité doit renvoyer vers la page, pas servir le fichier (%s)", res.Request.URL.Path)
	}
	if code, got := publicPost(t, srv.URL+"/s/"+tok+"/dl"); code != 200 || string(got) != "octets de la photo" {
		t.Fatalf("premier téléchargement : %d %q", code, got)
	}
	if code, _ := publicPost(t, srv.URL+"/s/"+tok+"/dl"); code != 410 {
		t.Fatalf("second téléchargement : attendu 410, reçu %d", code)
	}
	if code, _ := http.Get(srv.URL + "/s/" + tok); code.StatusCode != 410 {
		t.Fatalf("page d'un lien épuisé : attendu 410, reçu %d", code.StatusCode)
	}
	if n := len(items(c)); n != 1 {
		t.Fatalf("l'élément doit rester dans l'espace (%d)", n)
	}
	_, out := c.do("GET", "/api/items/"+id+"/shares", nil)
	if sh := out["shares"].([]any)[0].(map[string]any); sh["downloads"].(float64) != 1 {
		t.Fatalf("compteur du lien : %v", sh)
	}
}

func TestPublicShareLimitedText(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")
	_, out := c.do("POST", "/api/texts", map[string]any{"text": "code porte 4821", "ttl": "1d"})
	tok, _ := createShare(c, out["id"].(string), map[string]any{"ttl": "1h", "maxDownloads": 1})
	if _, page := (&client{t: t, base: srv.URL, http: http.DefaultClient}).raw("/s/"+tok, nil); strings.Contains(string(page), "4821") {
		t.Fatal("un texte à lecture limitée ne doit pas apparaître avant le clic")
	}
	if code, page := publicPost(t, srv.URL+"/s/"+tok+"/reveal"); code != 200 || !strings.Contains(string(page), "4821") {
		t.Fatalf("lecture : %d", code)
	}
	if code, page := publicPost(t, srv.URL+"/s/"+tok+"/reveal"); code != 410 || strings.Contains(string(page), "4821") {
		t.Fatalf("seconde lecture : attendu 410 sans le texte, reçu %d", code)
	}
}

func TestShareIsolationAndRevoke(t *testing.T) {
	_, srv := newTestServer(t, nil)
	a, b := newClient(t, srv), newClient(t, srv)
	a.signup("alice")
	b.signup("bob")
	id := upload(a, "a.bin", []byte("alice"), 0)
	if code, _ := b.do("POST", "/api/items/"+id+"/shares", map[string]any{"ttl": "1d"}); code != 404 {
		t.Fatalf("bob crée un lien sur l'élément d'alice : %d", code)
	}
	tok, _ := createShare(a, id, map[string]any{"ttl": "1d"})
	if code, _ := b.do("DELETE", "/api/shares/"+tok, nil); code != 404 {
		t.Fatalf("bob révoque le lien d'alice : %d", code)
	}
	if code, _ := a.do("DELETE", "/api/shares/"+tok, nil); code != 200 {
		t.Fatalf("révocation : %d", code)
	}
	if res, _ := http.Get(srv.URL + "/s/" + tok); res.StatusCode != 404 {
		t.Fatalf("lien révoqué encore ouvert : %d", res.StatusCode)
	}
}

func TestShareCappedByItemAndDiesWithIt(t *testing.T) {
	app, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")
	_, out := c.do("POST", "/api/uploads", map[string]any{"name": "x", "size": 3, "ttl": "1h"})
	id := out["id"].(string)
	c.do("PUT", "/api/uploads/"+id+"/0", []byte("abc"))
	c.do("POST", "/api/uploads/"+id+"/complete", nil)
	_, out = createShare(c, id, map[string]any{"ttl": "30d"})
	exp := int64(out["share"].(map[string]any)["expiresAt"].(float64))
	if exp > time.Now().Add(time.Hour).Unix()+5 {
		t.Fatalf("un lien de 30 j sur un élément d'1 h doit être ramené à 1 h (expire à %d)", exp)
	}
	tok := out["share"].(map[string]any)["token"].(string)
	c.do("DELETE", "/api/items/"+id, nil)
	var n int
	app.db.QueryRow(`SELECT COUNT(*) FROM shares`).Scan(&n)
	if n != 0 {
		t.Fatalf("le lien doit disparaître avec l'élément (%d restant)", n)
	}
	if res, _ := http.Get(srv.URL + "/s/" + tok); res.StatusCode != 404 {
		t.Fatalf("lien d'un élément supprimé : %d", res.StatusCode)
	}
}

func publicForm(t *testing.T, url, password string) (int, []byte) {
	t.Helper()
	res, err := http.PostForm(url, map[string][]string{"password": {password}})
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, b
}

func TestPasswordProtectedShare(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")
	id := upload(c, "contrat.pdf", []byte("clauses confidentielles"), 0)
	if code, _ := c.do("POST", "/api/items/"+id+"/shares", map[string]any{"ttl": "1d", "password": "abc"}); code != 400 {
		t.Fatalf("mot de passe trop court : attendu 400, reçu %d", code)
	}
	tok, out := createShare(c, id, map[string]any{"ttl": "1d", "maxDownloads": 1, "password": "soleil-42"})
	if out["share"].(map[string]any)["protected"] != true {
		t.Fatal("le lien devrait être marqué protégé")
	}
	dl := srv.URL + "/s/" + tok + "/dl"

	if res, _ := http.Get(dl); res.Request.URL.Path != "/s/"+tok {
		t.Fatal("un GET sur un lien protégé doit renvoyer vers la page")
	}
	if code, _ := publicForm(t, dl, ""); code != 403 {
		t.Fatalf("sans mot de passe : attendu 403, reçu %d", code)
	}
	if code, body := publicForm(t, dl, "mauvais"); code != 403 || strings.Contains(string(body), "confidentielles") {
		t.Fatalf("mauvais mot de passe : attendu 403 sans le fichier, reçu %d", code)
	}
	// Les échecs n'ont pas consommé le lien unique.
	if code, got := publicForm(t, dl, "soleil-42"); code != 200 || string(got) != "clauses confidentielles" {
		t.Fatalf("bon mot de passe : %d %q", code, got)
	}
	if code, _ := publicForm(t, dl, "soleil-42"); code != 410 {
		t.Fatalf("lien unique déjà servi : attendu 410, reçu %d", code)
	}
}

// Après un mauvais mot de passe, la page est rendue sous /s/<jeton>/dl : ses chemins doivent
// rester valables (régression trouvée en revue UX : page sans style, formulaire cassé).
func TestSharePageAbsolutePathsAfterPost(t *testing.T) {
	_, srv := newTestServer(t, nil) // préfixe vide : les chemins doivent quand même commencer par « / »
	c := newClient(t, srv)
	c.signup("alice")
	id := upload(c, "a.bin", []byte("x"), 0)
	tok, _ := createShare(c, id, map[string]any{"ttl": "1d", "password": "bon-mot-de-passe"})
	code, body := publicForm(t, srv.URL+"/s/"+tok+"/dl", "faux")
	page := string(body)
	if code != 403 {
		t.Fatalf("mauvais mot de passe : %d", code)
	}
	for _, want := range []string{`href="/assets/app.css`, `action="/s/` + tok + `/dl"`, `src="/assets/share.js`} {
		if !strings.Contains(page, want) {
			t.Errorf("page après POST : %q absent", want)
		}
	}
}

func TestShareBruteForceLimited(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")
	id := upload(c, "a.bin", []byte("x"), 0)
	tok, _ := createShare(c, id, map[string]any{"ttl": "1d", "password": "bon-mot-de-passe"})
	dl := srv.URL + "/s/" + tok + "/dl"
	for i := 0; i < maxShareFail; i++ {
		publicForm(t, dl, fmt.Sprintf("essai-%d", i))
	}
	if code, _ := publicForm(t, dl, "bon-mot-de-passe"); code != 429 {
		t.Fatalf("après %d échecs : attendu 429 même avec le bon mot de passe, reçu %d", maxShareFail, code)
	}
}

func TestPasswordProtectedText(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")
	_, out := c.do("POST", "/api/texts", map[string]any{"text": "IBAN FR76 0000", "ttl": "1d"})
	tok, _ := createShare(c, out["id"].(string), map[string]any{"ttl": "1d", "password": "partage-ok"})
	res, _ := http.Get(srv.URL + "/s/" + tok)
	page, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if strings.Contains(string(page), "FR76") {
		t.Fatal("un texte protégé ne doit pas apparaître avant le mot de passe, même sur un lien illimité")
	}
	if code, page := publicForm(t, srv.URL+"/s/"+tok+"/reveal", "faux"); code != 403 || strings.Contains(string(page), "FR76") {
		t.Fatalf("mauvais mot de passe : %d", code)
	}
	if code, page := publicForm(t, srv.URL+"/s/"+tok+"/reveal", "partage-ok"); code != 200 || !strings.Contains(string(page), "FR76") {
		t.Fatalf("bon mot de passe : %d", code)
	}
}

// Une base créée avant l'ajout du mot de passe (prod du 21/10/2026) doit gagner la colonne.
func TestMigrationAddsPassHash(t *testing.T) {
	path := t.TempDir() + "/ancienne.sqlite"
	old, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	old.Exec(`DROP TABLE shares`)
	old.Exec(`CREATE TABLE shares (token TEXT PRIMARY KEY, item_id TEXT NOT NULL, space_id TEXT NOT NULL,
		created_at INTEGER NOT NULL, expires_at INTEGER, max_downloads INTEGER, downloads INTEGER NOT NULL DEFAULT 0)`)
	// Sans remise à zéro, user_version vaut déjà 3 et les migrations ne rejoueraient pas.
	old.Exec(`PRAGMA user_version = 0`)
	old.Close()
	db, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('shares') WHERE name = 'pass_hash'`).Scan(&n)
	if n != 1 {
		t.Fatal("colonne pass_hash absente après migration")
	}
}

func signupWith(t *testing.T, srv *httptest.Server, space, invite string) (int, map[string]any) {
	t.Helper()
	return newClient(t, srv).do("POST", "/api/spaces", map[string]string{"space": space, "password": "motdepasse-solide", "invite": invite})
}

func TestInvitations(t *testing.T) {
	app, srv := newTestServer(t, func(c *Config) { c.Admins = map[string]bool{"admin": true} })
	adm := newClient(t, srv)
	adm.signup("admin") // par le code fixe de secours
	_, out := adm.do("GET", "/api/me", nil)
	if out["admin"] != true {
		t.Fatal("l'espace admin devrait être signalé administrateur")
	}
	code, out := adm.do("POST", "/api/invites", nil)
	if code != 201 {
		t.Fatalf("création d'invitation : %d %v", code, out)
	}
	inv := out["invite"].(map[string]any)["code"].(string)

	// Nom déjà pris : l'invitation n'est pas grillée.
	if code, _ := signupWith(t, srv, "admin", inv); code != 409 {
		t.Fatalf("nom pris : attendu 409, reçu %d", code)
	}
	// Saisie à la main : minuscules et espaces tolérés.
	if code, out := signupWith(t, srv, "bob", strings.ToLower(strings.ReplaceAll(inv, "-", " "))); code != 201 {
		t.Fatalf("inscription avec invitation : %d %v", code, out)
	}
	if code, _ := signupWith(t, srv, "carole", inv); code != 403 {
		t.Fatalf("invitation réutilisée : attendu 403, reçu %d", code)
	}
	_, out = adm.do("GET", "/api/invites", nil)
	if got := out["invites"].([]any)[0].(map[string]any); got["usedBy"] != "bob" {
		t.Fatalf("l'invitation devrait indiquer « bob » : %v", got)
	}

	// Un espace ordinaire ne peut pas inviter.
	bob := newClient(t, srv)
	bob.do("POST", "/api/login", map[string]string{"space": "bob", "password": "motdepasse-solide"})
	if code, _ := bob.do("POST", "/api/invites", nil); code != 403 {
		t.Fatalf("invitation par un non-administrateur : attendu 403, reçu %d", code)
	}

	// Invitation expirée.
	_, out = adm.do("POST", "/api/invites", nil)
	old := out["invite"].(map[string]any)
	app.db.Exec(`UPDATE invites SET expires_at = ? WHERE id = ?`, time.Now().Unix()-1, old["id"])
	if code, _ := signupWith(t, srv, "dan", old["code"].(string)); code != 403 {
		t.Fatalf("invitation expirée : attendu 403, reçu %d", code)
	}
}

func TestInviteRevoke(t *testing.T) {
	_, srv := newTestServer(t, func(c *Config) { c.Admins = map[string]bool{"admin": true} })
	adm := newClient(t, srv)
	adm.signup("admin")
	_, out := adm.do("POST", "/api/invites", nil)
	inv := out["invite"].(map[string]any)
	if code, _ := adm.do("DELETE", "/api/invites/"+inv["id"].(string), nil); code != 200 {
		t.Fatalf("annulation : %d", code)
	}
	if code, _ := signupWith(t, srv, "bob", inv["code"].(string)); code != 403 {
		t.Fatalf("invitation annulée encore valable : %d", code)
	}
}

func TestOriginNullAccepted(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	req, _ := http.NewRequest("POST", srv.URL+"/api/spaces",
		strings.NewReader(`{"space":"alice","password":"motdepasse-solide","invite":"`+testInvite+`"}`))
	req.Header.Set("X-FC", "1")
	req.Header.Set("Origin", "null")
	res, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 201 {
		t.Fatalf("Origin null avec X-FC : attendu 201, reçu %d", res.StatusCode)
	}
}

func TestPdfOpensInline(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")
	id := upload(c, "facture.pdf", []byte("%PDF-1.4\n%fin"), 0)
	req, _ := http.NewRequest("GET", srv.URL+"/api/items/"+id+"/raw?inline=1", nil)
	res, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if cd := res.Header.Get("Content-Disposition"); !strings.HasPrefix(cd, "inline") {
		t.Fatalf("un PDF doit s'ouvrir dans le navigateur : %q", cd)
	}
	if ct := res.Header.Get("Content-Type"); ct != "application/pdf" {
		t.Fatalf("type : %q", ct)
	}
	if !strings.Contains(res.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatal("CSP sandbox absente")
	}
}

func TestRawNeverRendersActiveContent(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")
	page := []byte("<html><script>alert(1)</script></html>")
	_, out := c.do("POST", "/api/uploads", map[string]any{"name": "piege.html", "size": len(page), "mime": "text/html", "ttl": "1d"})
	id := out["id"].(string)
	if code, _ := c.do("PUT", "/api/uploads/"+id+"/0", page); code != 200 {
		t.Fatalf("morceau : %d", code)
	}
	c.do("POST", "/api/uploads/"+id+"/complete", nil)
	req, _ := http.NewRequest("GET", srv.URL+"/api/items/"+id+"/raw?inline=1", nil)
	res, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if cd := res.Header.Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment") {
		t.Fatalf("un HTML ne doit jamais être servi inline : %q", cd)
	}
	if !strings.Contains(res.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatal("CSP sandbox absente")
	}
}

// Tout télécharger : les fichiers de l'espace et eux seuls, sans texte ni fichier à
// téléchargements limités (qui serait consommé), noms en double rendus uniques.
func TestZipAll(t *testing.T) {
	_, srv := newTestServer(t, nil)
	a, b := newClient(t, srv), newClient(t, srv)
	a.signup("alice")
	b.signup("bob")
	if code, _ := a.raw("/api/zip", nil); code != 404 {
		t.Fatalf("espace vide : attendu 404, reçu %d", code)
	}
	upload(a, "photo.jpg", []byte("premiere"), 0)
	upload(a, "Photo.JPG", []byte("seconde"), 0)
	upload(a, "notes.txt", []byte("des notes"), 0)
	unique := upload(a, "unique.bin", []byte("une seule fois"), 1)
	a.do("POST", "/api/texts", map[string]any{"text": "un texte", "ttl": "7d"})
	upload(b, "de-bob.txt", []byte("à bob"), 0)

	code, body := a.raw("/api/zip", nil)
	if code != 200 {
		t.Fatalf("zip : %d %s", code, body)
	}
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatalf("zip illisible : %v", err)
	}
	// Clés en minuscules : deux envois de la même seconde sortent dans un ordre quelconque,
	// on ne sait donc pas lequel des deux « photo » garde son nom.
	got := map[string]bool{}
	for _, f := range zr.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		got[strings.ToLower(f.Name)+"="+string(b)] = true
	}
	ok := len(got) == 3 && got["notes.txt=des notes"] &&
		(got["photo.jpg=premiere"] && got["photo (2).jpg=seconde"] || got["photo.jpg=seconde"] && got["photo (2).jpg=premiere"])
	if !ok {
		t.Fatalf("contenu du zip inattendu : %v", got)
	}
	if code, _ := a.raw("/api/items/"+unique+"/raw", nil); code != 200 {
		t.Fatalf("le zip a consommé le fichier à usage unique : %d", code)
	}
}

/* ---------- API (jetons) et envoi par mail ---------- */

// apiReq : requête d'un script, par jeton d'API, SANS cookie ni en-tête X-FC.
func apiReq(t *testing.T, srv *httptest.Server, tok, method, path string, body io.Reader) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, srv.URL+path, body)
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out := map[string]any{}
	json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func newAPIToken(c *client) string {
	c.t.Helper()
	code, out := c.do("POST", "/api/tokens", nil)
	tok, _ := out["token"].(string)
	if code != 201 || !strings.HasPrefix(tok, "fc_") {
		c.t.Fatalf("création de jeton : %d %v", code, out)
	}
	return tok
}

func TestAPIToken(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c, other := newClient(t, srv), newClient(t, srv)
	c.signup("alice")
	other.signup("bob")
	tok := newAPIToken(c)

	code, out := apiReq(t, srv, tok, "PUT", "/api/files/rapport.pdf?ttl=1d", strings.NewReader("contenu du rapport"))
	if code != 201 || out["name"] != "rapport.pdf" {
		t.Fatalf("envoi par l'API : %d %v", code, out)
	}
	list := items(c)
	if len(list) != 1 || list[0].(map[string]any)["mime"] != "application/pdf" {
		t.Fatalf("le fichier envoyé par l'API n'est pas dans l'espace : %v", list)
	}
	if code, body := c.raw("/api/items/"+out["id"].(string)+"/raw", nil); code != 200 || string(body) != "contenu du rapport" {
		t.Fatalf("contenu relu : %d %q", code, body)
	}
	if n := len(items(other)); n != 0 {
		t.Fatalf("le jeton d'alice a écrit chez bob : %d élément(s)", n)
	}
	// Un jeton n'ouvre que le contenu : ni jetons, ni appareils, ni appairage.
	for _, p := range []struct{ method, path string }{{"GET", "/api/tokens"}, {"POST", "/api/tokens"}, {"GET", "/api/devices"}, {"POST", "/api/pair"}} {
		if code, _ := apiReq(t, srv, tok, p.method, p.path, nil); code != 401 {
			t.Fatalf("%s %s avec un jeton : attendu 401, reçu %d", p.method, p.path, code)
		}
	}
	if code, _ := apiReq(t, srv, "fc_faux", "GET", "/api/items", nil); code != 401 {
		t.Fatalf("faux jeton : attendu 401, reçu %d", code)
	}
	// Sans longueur annoncée, impossible de vérifier le quota avant de recevoir : refusé.
	if code, _ := apiReq(t, srv, tok, "PUT", "/api/files/x.bin", io.MultiReader(strings.NewReader("x"))); code != 411 {
		t.Fatalf("sans Content-Length : attendu 411, reçu %d", code)
	}
	_, l := c.do("GET", "/api/tokens", nil)
	id := l["tokens"].([]any)[0].(map[string]any)["id"].(string)
	if code, _ := c.do("DELETE", "/api/tokens/"+id, nil); code != 200 {
		t.Fatalf("révocation : %d", code)
	}
	if code, _ := apiReq(t, srv, tok, "GET", "/api/items", nil); code != 401 {
		t.Fatalf("jeton révoqué encore accepté : %d", code)
	}
}

// fakeBrevo tient lieu de l'API Brevo : il garde les mails reçus et refuse les adresses de fail.
type fakeBrevo struct {
	mu    sync.Mutex
	mails []map[string]any
	keys  []string
	fail  map[string]bool
}

func mailTestServer(t *testing.T) (*App, *httptest.Server, *fakeBrevo) {
	fb := &fakeBrevo{fail: map[string]bool{}}
	brevo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		json.NewDecoder(r.Body).Decode(&m)
		to := m["to"].([]any)[0].(map[string]any)["email"].(string)
		fb.mu.Lock()
		defer fb.mu.Unlock()
		fb.keys = append(fb.keys, r.Header.Get("api-key"))
		if fb.fail[to] {
			w.WriteHeader(400)
			w.Write([]byte(`{"code":"invalid_parameter","message":"refus"}`))
			return
		}
		fb.mails = append(fb.mails, m)
		w.WriteHeader(201)
		w.Write([]byte(`{"messageId":"<x@brevo>"}`))
	}))
	t.Cleanup(brevo.Close)
	app, srv := newTestServer(t, func(c *Config) {
		c.Admins = map[string]bool{"alice": true}
		c.BrevoKey, c.MailFrom, c.MailFromName, c.brevoURL = "cle-brevo-test", "hop@example.test", "hop", brevo.URL
	})
	return app, srv, fb
}

func TestMailShares(t *testing.T) {
	_, srv, fb := mailTestServer(t)
	c, bob := newClient(t, srv), newClient(t, srv)
	c.signup("alice")
	bob.signup("bob")
	id := upload(c, "devis.pdf", []byte("devis"), 0)

	// Un lien par destinataire (doublons et casse fusionnés), mot de passe JAMAIS dans le mail.
	code, out := c.do("POST", "/api/items/"+id+"/shares", map[string]any{"ttl": "7d", "maxDownloads": 1,
		"password": "secret-du-lien", "emails": []string{"Anne@exemple.fr, bruno@exemple.fr", "anne@exemple.fr"}})
	if code != 201 || len(out["sent"].([]any)) != 2 {
		t.Fatalf("envoi : %d %v", code, out)
	}
	if len(fb.mails) != 2 || fb.keys[0] != "cle-brevo-test" {
		t.Fatalf("mails reçus par Brevo : %d, clef %q", len(fb.mails), fb.keys)
	}
	urls := map[string]bool{}
	for i, m := range fb.mails {
		body := m["htmlContent"].(string) + m["textContent"].(string)
		url := out["sent"].([]any)[i].(map[string]any)["url"].(string)
		if !strings.Contains(body, url) || strings.Contains(body, "secret-du-lien") {
			t.Fatalf("mail %d : lien absent ou mot de passe présent", i)
		}
		urls[url] = true
	}
	if len(urls) != 2 {
		t.Fatal("les deux destinataires ont reçu le même lien")
	}
	_, l := c.do("GET", "/api/items/"+id+"/shares", nil)
	if sh := l["shares"].([]any); len(sh) != 2 || sh[0].(map[string]any)["email"] == nil {
		t.Fatalf("liens listés : %v", sh)
	}

	// Refus : espace non administrateur, adresse invalide, trop de destinataires.
	bobID := upload(bob, "b.txt", []byte("b"), 0)
	if code, _ := bob.do("POST", "/api/items/"+bobID+"/shares", map[string]any{"ttl": "7d", "emails": []string{"x@exemple.fr"}}); code != 403 {
		t.Fatalf("espace non administrateur : attendu 403, reçu %d", code)
	}
	if code, _ := c.do("POST", "/api/items/"+id+"/shares", map[string]any{"ttl": "7d", "emails": []string{"pas-une-adresse"}}); code != 400 {
		t.Fatalf("adresse invalide : attendu 400, reçu %d", code)
	}
	many := make([]string, maxMailTo+1)
	for i := range many {
		many[i] = fmt.Sprintf("p%d@exemple.fr", i)
	}
	if code, _ := c.do("POST", "/api/items/"+id+"/shares", map[string]any{"ttl": "7d", "emails": many}); code != 400 {
		t.Fatalf("trop de destinataires : attendu 400, reçu %d", code)
	}

	// Brevo refuse une adresse : son lien est retiré, l'autre part.
	fb.fail["refus@exemple.fr"] = true
	code, out = c.do("POST", "/api/items/"+id+"/shares", map[string]any{"ttl": "7d", "emails": []string{"ok@exemple.fr", "refus@exemple.fr"}})
	if code != 201 || len(out["sent"].([]any)) != 1 || len(out["failed"].([]any)) != 1 {
		t.Fatalf("envoi partiel : %d %v", code, out)
	}
	_, l = c.do("GET", "/api/items/"+id+"/shares", nil)
	if n := len(l["shares"].([]any)); n != 3 {
		t.Fatalf("le lien du mail refusé devait être retiré : %d lien(s)", n)
	}
}

func TestFilePutWithMailAndDailyCap(t *testing.T) {
	app, srv, fb := mailTestServer(t)
	c := newClient(t, srv)
	c.signup("alice")
	tok := newAPIToken(c)

	code, out := apiReq(t, srv, tok, "PUT", "/api/files/note.txt?to=claire@exemple.fr&linkMax=1", strings.NewReader("bonjour"))
	if code != 201 || len(out["sent"].([]any)) != 1 || len(fb.mails) != 1 {
		t.Fatalf("envoi + mail par l'API : %d %v", code, out)
	}
	url := out["sent"].([]any)[0].(map[string]any)["url"].(string)
	res, err := http.Get(strings.Replace(url, "http://example.test", srv.URL, 1))
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("la page du lien envoyé ne s'ouvre pas : %v %v", res, err)
	}
	res.Body.Close()

	// Plafond de 24 h : vérifié AVANT de recevoir le fichier.
	var space string
	app.db.QueryRow(`SELECT id FROM spaces WHERE slug = 'alice'`).Scan(&space)
	for i := 0; i < maxMailDay-2; i++ {
		app.db.Exec(`INSERT INTO mail_log (space_id, sent_at) VALUES (?, ?)`, space, time.Now().Unix())
	}
	if code, _ := apiReq(t, srv, tok, "PUT", "/api/files/b.txt?to=a@exemple.fr,b@exemple.fr", strings.NewReader("b")); code != 429 {
		t.Fatalf("plafond quotidien : attendu 429, reçu %d", code)
	}
	if n := len(items(c)); n != 1 {
		t.Fatalf("le fichier refusé a été gardé : %d élément(s)", n)
	}
}

func TestPinRenameEditBatchDeleteAndSelectiveZip(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")

	_, t1 := c.do("POST", "/api/texts", map[string]any{"text": "bonjour", "ttl": "7d"})
	id1 := t1["id"].(string)
	f1 := upload(c, "a.txt", []byte("AAA"), 0)
	f2 := upload(c, "b.txt", []byte("BBB"), 0)

	// Épingler t1, renommer + éditer son texte, renommer f1.
	if code, out := c.do("PATCH", "/api/items/"+id1, map[string]any{"pinned": true, "name": "Note", "text": "salut"}); code != 200 {
		t.Fatalf("patch texte : %d %v", code, out)
	}
	if code, out := c.do("PATCH", "/api/items/"+f1, map[string]any{"name": "alpha.txt"}); code != 200 {
		t.Fatalf("renommage fichier : %d %v", code, out)
	}
	// L'élément épinglé passe en premier et n'a plus d'expiration.
	list := items(c)
	first := list[0].(map[string]any)
	if first["id"] != id1 || first["pinned"] != true || first["name"] != "Note" || first["text"] != "salut" || first["expiresAt"] != nil {
		t.Fatalf("élément épinglé inattendu : %v", first)
	}
	// Zip sélectif (?ids=f1) ne contient que alpha.txt.
	code, zbytes := c.raw("/api/zip?ids="+f1, nil)
	if code != 200 {
		t.Fatalf("zip sélectif : %d", code)
	}
	zr, err := zip.NewReader(bytes.NewReader(zbytes), int64(len(zbytes)))
	if err != nil || len(zr.File) != 1 || zr.File[0].Name != "alpha.txt" {
		t.Fatalf("contenu zip sélectif inattendu : %v %d", err, len(zr.File))
	}
	// Suppression multiple de f2.
	if code, out := c.do("POST", "/api/items/delete", map[string]any{"ids": []string{f2}}); code != 200 || out["deleted"].(float64) != 1 {
		t.Fatalf("suppression multiple : %d %v", code, out)
	}
	// Vider l'espace préserve l'élément épinglé (id1) mais efface f1.
	if code, _ := c.do("DELETE", "/api/items", nil); code != 200 {
		t.Fatalf("clear : %d", code)
	}
	list = items(c)
	if len(list) != 1 || list[0].(map[string]any)["id"] != id1 {
		t.Fatalf("clear aurait dû préserver l'épinglé : %v", list)
	}
}

func TestShareShortTokenNotePreviewPRGAndNotify(t *testing.T) {
	_, srv, fb := mailTestServer(t)
	c := newClient(t, srv)
	c.signup("alice")

	// Texte à lecture unique avec note et accusé de réception.
	_, t1 := c.do("POST", "/api/texts", map[string]any{"text": "secret-prg-42", "name": "Code", "ttl": "1d"})
	tid := t1["id"].(string)
	code, out := c.do("POST", "/api/items/"+tid+"/shares", map[string]any{
		"ttl": "1d", "maxDownloads": 1, "note": "Pour le client", "notifyEmail": "alice@exemple.fr",
	})
	if code != 201 {
		t.Fatalf("création lien : %d %v", code, out)
	}
	tok := out["share"].(map[string]any)["token"].(string)
	if len(tok) != 8 {
		t.Fatalf("jeton court attendu (8 car.), reçu %q", tok)
	}
	// QR code pour lien existant.
	if code, qrOut := c.do("GET", "/api/shares/"+tok+"/qr", nil); code != 200 || !strings.Contains(qrOut["svg"].(string), "<svg") {
		t.Fatalf("qr existant : %d", code)
	}
	// Page /s/ affiche la note.
	res, err := http.Get(srv.URL + "/s/" + tok)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if !strings.Contains(string(body), "Pour le client") {
		t.Fatal("note absente de /s/")
	}
	// PRG : POST /reveal redirige en 303 vers GET /s/{tok}?r=... ; recharger ce GET ne reconsomme pas.
	jarClient := newClient(t, srv)
	r1, err := jarClient.http.Post(srv.URL+"/s/"+tok+"/reveal", "application/x-www-form-urlencoded", nil)
	if err != nil {
		t.Fatal(err)
	}
	p1, _ := io.ReadAll(r1.Body)
	r1.Body.Close()
	if r1.StatusCode != 200 || !strings.Contains(string(p1), "secret-prg-42") || !strings.Contains(r1.Request.URL.RawQuery, "r=") {
		t.Fatalf("PRG reveal : status=%d url=%s", r1.StatusCode, r1.Request.URL)
	}
	// Rafraîchissement GET sur la même URL ?r=... : le texte reste lisible sans erreur 410.
	r2, err := jarClient.http.Get(r1.Request.URL.String())
	if err != nil {
		t.Fatal(err)
	}
	p2, _ := io.ReadAll(r2.Body)
	r2.Body.Close()
	if r2.StatusCode != 200 || !strings.Contains(string(p2), "secret-prg-42") {
		t.Fatalf("refresh après PRG : status=%d", r2.StatusCode)
	}
	// Attendre la goroutine d'accusé mail.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		fb.mu.Lock()
		n := len(fb.mails)
		fb.mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	fb.mu.Lock()
	nMails := len(fb.mails)
	fb.mu.Unlock()
	if nMails != 1 {
		t.Fatalf("accusé de lecture attendu (1 mail), reçu %d", nMails)
	}
}

func TestBatchShare(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")

	f1 := upload(c, "un.txt", []byte("111"), 0)
	f2 := upload(c, "deux.txt", []byte("222"), 0)
	code, out := c.do("POST", "/api/shares", map[string]any{"itemIds": []string{f1, f2}, "ttl": "1d", "note": "Mon lot"})
	if code != 201 {
		t.Fatalf("création lot : %d %v", code, out)
	}
	tok := out["share"].(map[string]any)["token"].(string)
	res, err := http.Get(srv.URL + "/s/" + tok)
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(page), "un.txt") || !strings.Contains(string(page), "deux.txt") || !strings.Contains(string(page), "Mon lot") {
		t.Fatalf("page lot incomplète : %d", res.StatusCode)
	}
	// Téléchargement zip du lot.
	res, err = http.Get(srv.URL + "/s/" + tok + "/dl")
	if err != nil {
		t.Fatal(err)
	}
	zb, _ := io.ReadAll(res.Body)
	res.Body.Close()
	zr, err := zip.NewReader(bytes.NewReader(zb), int64(len(zb)))
	if err != nil || len(zr.File) != 2 {
		t.Fatalf("zip du lot invalide : %v %d", err, len(zr.File))
	}
	// Téléchargement unitaire ?item=f1.
	res, err = http.Get(srv.URL + "/s/" + tok + "/dl?item=" + f1)
	if err != nil {
		t.Fatal(err)
	}
	one, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || string(one) != "111" {
		t.Fatalf("dl unitaire lot : %d %q", res.StatusCode, one)
	}
}

func TestDropBox(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")

	code, out := c.do("POST", "/api/drops", map[string]any{"label": "Factures", "ttl": "7d", "maxMB": 1, "password": "secret-drop"})
	if code != 201 {
		t.Fatalf("création boîte : %d %v", code, out)
	}
	tok := out["drop"].(map[string]any)["token"].(string)

	// Page publique /d/{tok}.
	res, err := http.Get(srv.URL + "/d/" + tok)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(body), "Factures") {
		t.Fatalf("page /d/ : %d", res.StatusCode)
	}
	// Sans mot de passe -> 403.
	anon := newClient(t, srv)
	if code, _ := anon.do("POST", "/d/"+tok+"/text", map[string]any{"text": "coucou"}); code != 403 {
		t.Fatalf("dépôt sans mdp : attendu 403, reçu %d", code)
	}
	// Élément personnel d'alice (ne doit PAS pouvoir être supprimé via la boîte de dépôt).
	_, own := c.do("POST", "/api/texts", map[string]any{"text": "privé alice", "ttl": "1d"})
	ownID := own["id"].(string)

	// Avec bon mot de passe -> 201 et l'élément arrive dans l'espace d'alice avec pseudo & commentaire.
	code, dropped := anon.do("POST", "/d/"+tok+"/text", map[string]any{
		"text": "facture janvier", "author": "Paul", "note": "Pour compta", "password": "secret-drop",
	})
	if code != 201 {
		t.Fatalf("dépôt texte : %d", code)
	}
	dropID := dropped["id"].(string)
	list := items(c)
	if len(list) != 2 {
		t.Fatalf("l'élément déposé devrait apparaître chez alice : %v", list)
	}
	var gotDrop map[string]any
	for _, raw := range list {
		if m := raw.(map[string]any); m["id"] == dropID {
			gotDrop = m
			break
		}
	}
	if gotDrop == nil || gotDrop["dropToken"] != tok || gotDrop["dropLabel"] != "Factures" || gotDrop["dropAuthor"] != "Paul" || gotDrop["dropNote"] != "Pour compta" {
		t.Fatalf("métadonnées de dépôt inattendues : %v", gotDrop)
	}
	// Le déposant ne peut pas supprimer l'élément privé d'alice.
	delReq := func(id string) int {
		r, _ := http.NewRequest(http.MethodDelete, srv.URL+"/d/"+tok+"/items/"+id, nil)
		r.Header.Set("X-Drop-Pass", "secret-drop")
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if code := delReq(ownID); code != 404 {
		t.Fatalf("suppression élément tiers via drop : attendu 404, reçu %d", code)
	}
	// Le déposant peut supprimer son propre dépôt.
	if code := delReq(dropID); code != 200 {
		t.Fatalf("suppression propre dépôt : attendu 200, reçu %d", code)
	}
	if len(items(c)) != 1 {
		t.Fatalf("il ne doit rester que l'élément d'alice : %v", items(c))
	}
}

func TestReversePairing(t *testing.T) {
	_, srv := newTestServer(t, nil)
	phone := newClient(t, srv)
	phone.signup("alice")

	pc := newClient(t, srv)
	code, req := pc.do("POST", "/api/pair/request", nil)
	if code != 201 {
		t.Fatalf("pair/request : %d %v", code, req)
	}
	id, secret := req["id"].(string), req["secret"].(string)

	// Avant validation : pending.
	if code, cl := pc.do("POST", "/api/pair/claim", map[string]string{"id": id, "secret": secret}); code != 200 || cl["pending"] != true {
		t.Fatalf("claim avant approbation : %d %v", code, cl)
	}
	// Le téléphone connecté approuve.
	if code, out := phone.do("POST", "/api/pair/approve", map[string]string{"id": id}); code != 200 {
		t.Fatalf("pair/approve : %d %v", code, out)
	}
	// Le PC récupère sa session et accède à l'espace.
	if code, cl := pc.do("POST", "/api/pair/claim", map[string]string{"id": id, "secret": secret}); code != 200 || cl["ok"] != true {
		t.Fatalf("claim après approbation : %d %v", code, cl)
	}
	if code, me := pc.do("GET", "/api/me", nil); code != 200 || me["space"] != "alice" {
		t.Fatalf("session PC après appairage inversé : %d %v", code, me)
	}
	// Réutilisation refusée (410).
	if code, _ := pc.do("POST", "/api/pair/claim", map[string]string{"id": id, "secret": secret}); code != 410 {
		t.Fatalf("réutilisation claim : attendu 410, reçu %d", code)
	}
}

func TestShareUpdate(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")

	id := upload(c, "doc.pdf", []byte("%PDF-1.7"), 0)
	tok, _ := createShare(c, id, map[string]any{"ttl": "7d", "maxDownloads": 0})

	// Modifier les réglages (ajout mot de passe + usage unique) en conservant le même jeton.
	code, out := c.do("PATCH", "/api/shares/"+tok, map[string]any{"ttl": "1d", "maxDownloads": 1, "password": "secret-patch"})
	if code != 200 {
		t.Fatalf("patch share : %d %v", code, out)
	}
	sh := out["share"].(map[string]any)
	if sh["token"] != tok || sh["protected"] != true || sh["maxDownloads"].(float64) != 1 {
		t.Fatalf("réglages non appliqués : %v", sh)
	}
	// Retirer le mot de passe.
	code, out = c.do("PATCH", "/api/shares/"+tok, map[string]any{"ttl": "7d", "maxDownloads": 0, "clearPassword": true})
	if code != 200 || out["share"].(map[string]any)["protected"] != false {
		t.Fatalf("retrait mdp : %d %v", code, out)
	}
}

func TestAdminSpaces(t *testing.T) {
	_, srv := newTestServer(t, func(cfg *Config) { cfg.Admins = map[string]bool{"alice": true} })
	admin := newClient(t, srv)
	admin.signup("alice")
	guest := newClient(t, srv)
	guest.signup("copain")
	upload(guest, "a.bin", make([]byte, 2048), 0)

	// Un non-admin est refusé (403).
	if code, _ := guest.do("GET", "/api/admin/spaces", nil); code != 403 {
		t.Fatalf("non-admin sur /api/admin/spaces : attendu 403, reçu %d", code)
	}
	// L'admin voit les 2 espaces et le stockage.
	code, out := admin.do("GET", "/api/admin/spaces", nil)
	if code != 200 {
		t.Fatalf("admin spaces : %d %v", code, out)
	}
	spaces := out["spaces"].([]any)
	if len(spaces) != 2 || out["totalUsage"].(float64) != 2048 {
		t.Fatalf("liste admin inattendue : %v", out)
	}
	var guestID, adminID string
	for _, raw := range spaces {
		sp := raw.(map[string]any)
		if sp["slug"] == "copain" {
			guestID = sp["id"].(string)
		} else {
			adminID = sp["id"].(string)
		}
	}
	// Modifier le quota de copain à 512 Mo.
	if code, _ := admin.do("PATCH", "/api/admin/spaces/"+guestID, map[string]any{"quotaMB": 512}); code != 200 {
		t.Fatalf("patch quota : %d", code)
	}
	if _, me := guest.do("GET", "/api/me", nil); me["quota"].(float64) != float64(512<<20) {
		t.Fatalf("nouveau quota non reflété : %v", me)
	}
	// Impossible de supprimer son propre espace admin.
	if code, _ := admin.do("DELETE", "/api/admin/spaces/"+adminID, nil); code != 400 {
		t.Fatalf("auto-suppression admin : attendu 400, reçu %d", code)
	}
	// Suppression de l'espace copain.
	if code, _ := admin.do("DELETE", "/api/admin/spaces/"+guestID, nil); code != 200 {
		t.Fatalf("suppression copain : %d", code)
	}
	if code, _ := guest.do("GET", "/api/me", nil); code != 401 {
		t.Fatalf("session copain devait être invalidée : %d", code)
	}
}

func TestAPIDropsAndFilePutShareAndDocs(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")
	tok := newAPIToken(c)

	// PUT /api/files/{name}?share=1 crée le fichier + son lien court en 1 appel.
	code, out := apiReq(t, srv, tok, "PUT", "/api/files/build.zip?ttl=7d&share=1", strings.NewReader("zipdata"))
	if code != 201 || out["share"] == nil {
		t.Fatalf("file put ?share=1 : %d %v", code, out)
	}
	// Boîte de dépôt pilotable par jeton d'API.
	code, dr := apiReq(t, srv, tok, "POST", "/api/drops", strings.NewReader(`{"label":"CI","ttl":"7d","maxMB":50}`))
	if code != 201 || dr["drop"] == nil {
		t.Fatalf("api drop create : %d %v", code, dr)
	}
	dtok := dr["drop"].(map[string]any)["token"].(string)
	if code, _ := apiReq(t, srv, tok, "DELETE", "/api/drops/"+dtok, nil); code != 200 {
		t.Fatalf("api drop delete : %d", code)
	}
	// Page /api-docs servie en 200.
	res, err := http.Get(srv.URL + "/api-docs")
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("/api-docs : %v %v", res, err)
	}
	res.Body.Close()
}

func TestAccountPasswordAndDelete(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c1 := newClient(t, srv)
	c1.signup("alice")
	c2 := newClient(t, srv)
	if code, _ := c2.do("POST", "/api/login", map[string]string{"space": "alice", "password": "motdepasse-solide"}); code != 200 {
		t.Fatalf("login c2 : %d", code)
	}
	// Mauvais mot de passe actuel -> 403.
	if code, _ := c1.do("POST", "/api/account/password", map[string]string{"current": "faux-motdepasse", "next": "nouveau-motdepasse"}); code != 403 {
		t.Fatalf("mauvais mdp actuel : attendu 403, reçu %d", code)
	}
	// Changement OK -> révoque c2.
	if code, _ := c1.do("POST", "/api/account/password", map[string]string{"current": "motdepasse-solide", "next": "nouveau-motdepasse"}); code != 200 {
		t.Fatalf("changement mdp : %d", code)
	}
	if code, _ := c2.do("GET", "/api/me", nil); code != 401 {
		t.Fatalf("c2 devait être révoqué : %d", code)
	}
	// Suppression de son propre compte.
	if code, _ := c1.do("DELETE", "/api/account", map[string]string{"password": "nouveau-motdepasse"}); code != 200 {
		t.Fatalf("suppression compte : %d", code)
	}
	if code, _ := c1.do("GET", "/api/me", nil); code != 401 {
		t.Fatalf("session devait être fermée : %d", code)
	}
}

func TestDemoMode(t *testing.T) {
	_, srv := newTestServer(t, func(c *Config) {
		c.InviteCode = ""
		c.DemoMode = true
		c.SpaceQuota = 50 << 20
	})
	c := newClient(t, srv)
	if code, _ := c.do("POST", "/api/spaces", map[string]string{"space": "visiteur", "password": "motdepasse-solide"}); code != 201 {
		t.Fatalf("inscription libre en mode démo : %d", code)
	}
	if code, _ := c.do("POST", "/api/texts", map[string]any{"text": "hello demo", "ttl": "never"}); code != 201 {
		t.Fatalf("add text demo : %d", code)
	}
	_, list := c.do("GET", "/api/items", nil)
	it := list["items"].([]any)[0].(map[string]any)
	if it["expiresAt"] == nil {
		t.Fatalf("en mode démo, ttl=never doit être plafonné à 24 h : %v", it)
	}
}

func TestDropPublicItemsAndPurge(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")
	code, dr := c.do("POST", "/api/drops", map[string]any{"label": "Collab", "ttl": "7d", "maxMB": 50})
	if code != 201 {
		t.Fatalf("create drop : %d", code)
	}
	dtok := dr["drop"].(map[string]any)["token"].(string)
	pub := newClient(t, srv)
	if code, _ := pub.do("POST", "/d/"+dtok+"/text", map[string]any{"text": "Salut", "author": "Paul", "note": "Mon texte"}); code != 201 {
		t.Fatalf("drop text : %d", code)
	}
	// GET /d/{token}/items doit renvoyer l'élément en 200 (et plus 500).
	code, list := pub.do("GET", "/d/"+dtok+"/items", nil)
	if code != 200 {
		t.Fatalf("GET /d/{token}/items : attendu 200, reçu %d %v", code, list)
	}
	items := list["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["author"] != "Paul" {
		t.Fatalf("items inattendus : %v", items)
	}
	// Supprimer la boîte purge aussi ses éléments (zéro orphelin).
	if code, _ := c.do("DELETE", "/api/drops/"+dtok, nil); code != 200 {
		t.Fatalf("delete drop : %d", code)
	}
	_, mine := c.do("GET", "/api/items", nil)
	if len(mine["items"].([]any)) != 0 {
		t.Fatalf("les éléments du dépôt supprimé devaient être purgés : %v", mine["items"])
	}
}

func TestProfileSignupEmailAndAvatar(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	// Inscription sans pseudo : Prénom NOM + email (l'adresse postale a été retirée).
	code, _ := c.do("POST", "/api/spaces", map[string]string{
		"firstName": "jean-luc",
		"lastName":  "picard",
		"email":     "JL@Example.FR",
		"password":  "motdepasse-solide",
		"invite":    testInvite,
	})
	if code != 201 {
		t.Fatalf("inscription profil : attendu 201, reçu %d", code)
	}
	_, me := c.do("GET", "/api/me", nil)
	if me["firstName"] != "Jean-Luc" || me["lastName"] != "PICARD" || me["displayName"] != "Jean-Luc PICARD" || me["email"] != "jl@example.fr" {
		t.Fatalf("casse / profil inattendu : %v", me)
	}
	// Connexion par email sur un second appareil.
	c2 := newClient(t, srv)
	if code, _ := c2.do("POST", "/api/login", map[string]string{"space": "jl@example.fr", "password": "motdepasse-solide"}); code != 200 {
		t.Fatalf("login par email : attendu 200, reçu %d", code)
	}
	// Modification du profil.
	if code, out := c.do("PATCH", "/api/account/profile", map[string]string{
		"firstName": "camille", "lastName": "durand", "email": "camille@example.fr",
	}); code != 200 || out["displayName"] != "Camille DURAND" {
		t.Fatalf("update profile : %d %v", code, out)
	}
	// Upload avatar PNG minimal + lecture + suppression.
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0}
	req, _ := http.NewRequest("POST", srv.URL+"/api/account/avatar", bytes.NewReader(pngBytes))
	req.Header.Set("X-FC", "1")
	req.Header.Set("Content-Type", "image/png")
	res, err := c.http.Do(req)
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("upload avatar : %v %v", res, err)
	}
	res.Body.Close()
	res, err = c.http.Get(srv.URL + "/api/account/avatar")
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("get avatar : %v %v", res, err)
	}
	res.Body.Close()
	if code, _ := c.do("DELETE", "/api/account/avatar", nil); code != 200 {
		t.Fatalf("delete avatar : %d", code)
	}
}

func TestConcurrentDropQuota(t *testing.T) {
	_, srv := newTestServer(t, func(c *Config) {
		c.SpaceQuota = 100 << 20
		c.MaxFile = 50 << 20
	})
	c := newClient(t, srv)
	c.signup("alice")
	code, dr := c.do("POST", "/api/drops", map[string]any{"label": "Limite", "ttl": "7d", "maxMB": 50})
	if code != 201 {
		t.Fatalf("create drop : %d", code)
	}
	dtok := dr["drop"].(map[string]any)["token"].(string)

	const workers = 5
	codes := make(chan int, workers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			pub := newClient(t, srv)
			<-start
			sc, _ := pub.do("POST", "/d/"+dtok+"/uploads", map[string]any{
				"name": fmt.Sprintf("f%d.bin", idx),
				"size": 30 << 20,
			})
			codes <- sc
		}(i)
	}
	close(start)
	wg.Wait()
	close(codes)

	okCount, fullCount := 0, 0
	for sc := range codes {
		switch sc {
		case 201:
			okCount++
		case 413:
			fullCount++
		default:
			t.Fatalf("statut inattendu : %d", sc)
		}
	}
	if okCount != 1 || fullCount != workers-1 {
		t.Fatalf("quota concurrent non respecté : ok=%d full=%d", okCount, fullCount)
	}
}

func TestImageThumbnail(t *testing.T) {
	app, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")

	// PNG 400x200 à motif pseudo-aléatoire (> 32 Ko même après compression PNG).
	img := image.NewRGBA(image.Rect(0, 0, 400, 200))
	var state uint32 = 0x12345678
	for y := range 200 {
		for x := range 400 {
			state ^= state << 13
			state ^= state >> 17
			state ^= state << 5
			img.SetRGBA(x, y, color.RGBA{uint8(state), uint8(state >> 8), uint8(state >> 16), 255})
		}
	}
	var rawPNG bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.NoCompression}).Encode(&rawPNG, img); err != nil {
		t.Fatal(err)
	}
	if rawPNG.Len() <= thumbMinBytes {
		t.Fatalf("PNG de test trop petit (%d o)", rawPNG.Len())
	}

	req, _ := http.NewRequest("PUT", srv.URL+"/api/files/photo.png", bytes.NewReader(rawPNG.Bytes()))
	req.Header.Set("X-FC", "1")
	req.Header.Set("Authorization", "Bearer "+func() string {
		_, tok := c.do("POST", "/api/tokens", nil)
		return tok["token"].(string)
	}())
	req.ContentLength = int64(rawPNG.Len())
	res, err := c.http.Do(req)
	if err != nil || res.StatusCode != 201 {
		t.Fatalf("upload image : %v %v", res, err)
	}
	var created struct{ ID string `json:"id"` }
	json.NewDecoder(res.Body).Decode(&created)
	res.Body.Close()

	res, err = c.http.Get(srv.URL + "/api/items/" + created.ID + "/raw?thumb=1")
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("GET thumb : %v %v", res, err)
	}
	defer res.Body.Close()
	if ct := res.Header.Get("Content-Type"); ct != "image/jpeg" {
		t.Fatalf("Content-Type thumb attendu image/jpeg, reçu %q", ct)
	}
	dec, err := jpeg.Decode(res.Body)
	if err != nil {
		t.Fatalf("decode thumb jpeg : %v", err)
	}
	if dec.Bounds().Dx() != thumbSize || dec.Bounds().Dy() != thumbSize {
		t.Fatalf("dimensions thumb inattendues : %v", dec.Bounds())
	}

	var spaceID string
	_ = app.db.QueryRow(`SELECT id FROM spaces WHERE slug = 'alice'`).Scan(&spaceID)
	tp := filepath.Join(app.cfg.DataDir, "files", spaceID, created.ID+".thumb")
	if _, err := os.Stat(tp); err != nil {
		t.Fatalf("fichier .thumb attendu sur disque : %v", err)
	}

	if code, _ := c.do("DELETE", "/api/items/"+created.ID, nil); code != 200 {
		t.Fatalf("delete image : %d", code)
	}
	if _, err := os.Stat(tp); !os.IsNotExist(err) {
		t.Fatalf("fichier .thumb aurait dû être supprimé avec l'élément : %v", err)
	}
}

func TestBatchShareListAndUpdate(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")

	f1 := upload(c, "un.txt", []byte("111"), 0)
	f2 := upload(c, "deux.txt", []byte("2222"), 0)
	code, out := c.do("POST", "/api/items/"+f1+"/shares", map[string]any{"ttl": "7d"})
	if code != 201 {
		t.Fatalf("share simple : %d %v", code, out)
	}
	code, out = c.do("POST", "/api/shares", map[string]any{"itemIds": []string{f1, f2}, "ttl": "1d", "note": "Mon paquet"})
	if code != 201 {
		t.Fatalf("création lot : %d %v", code, out)
	}
	tok := out["share"].(map[string]any)["token"].(string)

	code, list := c.do("GET", "/api/shares", nil)
	if code != 200 {
		t.Fatalf("GET /api/shares : %d %v", code, list)
	}
	batches := list["batches"].([]any)
	links := list["links"].([]any)
	if len(batches) != 1 || len(links) != 1 {
		t.Fatalf("attendu 1 lot et 1 lien, reçu %d lots / %d liens", len(batches), len(links))
	}
	b := batches[0].(map[string]any)
	if b["note"] != "Mon paquet" || int(b["totalSize"].(float64)) != 7 || len(b["items"].([]any)) != 2 {
		t.Fatalf("métadonnées lot inattendues : %#v", b)
	}

	code, up := c.do("PATCH", "/api/shares/"+tok, map[string]any{"ttl": "7d", "maxDownloads": 3, "note": "Paquet renommé"})
	if code != 200 {
		t.Fatalf("PATCH lot : %d %v", code, up)
	}
	sh := up["share"].(map[string]any)
	if sh["token"] != tok || sh["note"] != "Paquet renommé" || int(sh["maxDownloads"].(float64)) != 3 {
		t.Fatalf("PATCH lot résultat inattendu : %#v", sh)
	}

	if code, _ := c.do("DELETE", "/api/shares/"+tok, nil); code != 200 {
		t.Fatalf("DELETE lot : %d", code)
	}
	code, items := c.do("GET", "/api/items", nil)
	if code != 200 || len(items["items"].([]any)) != 2 {
		t.Fatalf("les éléments doivent survivre à la suppression du lot : %d %v", code, items)
	}
}

func TestRenamePreservesExtension(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")

	f1 := upload(c, "rapport.pdf", []byte("pdfdata"), 0)
	if code, out := c.do("PATCH", "/api/items/"+f1, map[string]any{"name": "bilan"}); code != 200 {
		t.Fatalf("renommage sans extension : %d %v", code, out)
	}
	list := items(c)
	if list[0].(map[string]any)["name"] != "bilan.pdf" {
		t.Fatalf("attendu bilan.pdf, reçu %v", list[0].(map[string]any)["name"])
	}
	if code, out := c.do("PATCH", "/api/items/"+f1, map[string]any{"name": "final.pdf"}); code != 200 {
		t.Fatalf("renommage avec extension : %d %v", code, out)
	}
	list = items(c)
	if list[0].(map[string]any)["name"] != "final.pdf" {
		t.Fatalf("attendu final.pdf (sans doublon), reçu %v", list[0].(map[string]any)["name"])
	}
}

func TestShareDownloadHistoryAndPatchKeepExpiry(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")

	f1 := upload(c, "doc.txt", []byte("hello"), 0)
	code, out := c.do("POST", "/api/items/"+f1+"/shares", map[string]any{"ttl": "7d"})
	if code != 201 {
		t.Fatalf("share create : %d %v", code, out)
	}
	sh := out["share"].(map[string]any)
	tok := sh["token"].(string)
	origExp := sh["expiresAt"]

	res, err := http.Get(srv.URL + "/s/" + tok + "/dl")
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("GET /s/dl : %v %v", res, err)
	}
	res.Body.Close()

	code, hist := c.do("GET", "/api/shares/"+tok+"/downloads", nil)
	if code != 200 {
		t.Fatalf("GET /api/shares/downloads : %d %v", code, hist)
	}
	evs := hist["downloads"].([]any)
	if len(evs) != 1 {
		t.Fatalf("attendu 1 événement de téléchargement, reçu %d", len(evs))
	}
	ev := evs[0].(map[string]any)
	if ev["at"].(float64) <= 0 || ev["device"] == "" {
		t.Fatalf("événement incomplet : %#v", ev)
	}

	code, up := c.do("PATCH", "/api/shares/"+tok, map[string]any{"maxDownloads": 5})
	if code != 200 {
		t.Fatalf("PATCH sans ttl : %d %v", code, up)
	}
	patched := up["share"].(map[string]any)
	if patched["expiresAt"] != origExp || int(patched["maxDownloads"].(float64)) != 5 {
		t.Fatalf("expiration altérée ou maxDownloads non appliqué : %#v vs orig %v", patched, origExp)
	}
}

func TestShareRevokeAllByKind(t *testing.T) {
	_, srv := newTestServer(t, nil)
	c := newClient(t, srv)
	c.signup("alice")

	f1 := upload(c, "a.txt", []byte("aaa"), 0)
	f2 := upload(c, "b.txt", []byte("bbb"), 0)
	if code, out := c.do("POST", "/api/items/"+f1+"/shares", map[string]any{"ttl": "7d"}); code != 201 {
		t.Fatalf("share simple : %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/shares", map[string]any{"itemIds": []string{f1, f2}, "ttl": "7d"}); code != 201 {
		t.Fatalf("share lot : %d %v", code, out)
	}

	code, delLinks := c.do("DELETE", "/api/shares?kind=links", nil)
	if code != 200 || int(delLinks["deleted"].(float64)) != 1 {
		t.Fatalf("DELETE links : %d %v", code, delLinks)
	}
	code, list := c.do("GET", "/api/shares", nil)
	if code != 200 || len(list["links"].([]any)) != 0 || len(list["batches"].([]any)) != 1 {
		t.Fatalf("attendu 0 lien et 1 lot après suppression liens : %d %v", code, list)
	}

	code, delBatches := c.do("DELETE", "/api/shares?kind=batches", nil)
	if code != 200 || int(delBatches["deleted"].(float64)) != 1 {
		t.Fatalf("DELETE batches : %d %v", code, delBatches)
	}
	code, list = c.do("GET", "/api/shares", nil)
	if code != 200 || len(list["batches"].([]any)) != 0 {
		t.Fatalf("attendu 0 lot après suppression lots : %d %v", code, list)
	}
	code, it := c.do("GET", "/api/items", nil)
	if code != 200 || len(it["items"].([]any)) != 2 {
		t.Fatalf("les 2 fichiers doivent survivre : %d %v", code, it)
	}
}
