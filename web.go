package main

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"html/template"
	"io/fs"
	"mime"
	"net/http"
	"strings"
)

//go:embed web
var webFS embed.FS

// webAssets sert l'interface embarquée dans le binaire. Sa version est l'empreinte de tous
// les fichiers : elle remplace __V__ dans index.html et sw.js, si bien qu'un déploiement
// invalide d'office le cache du navigateur et celui du service worker, sans rien à penser.
type webAssets struct {
	root     fs.FS
	version  string
	index    []byte
	sw       []byte
	apiDocs  []byte
	shareTpl *template.Template // page publique d'un lien (share.go)
	dropTpl  *template.Template // page publique d'une boîte de dépôt (drop.go)
}

func loadWeb(publicURL string) (webAssets, error) {
	mime.AddExtensionType(".webmanifest", "application/manifest+json")
	mime.AddExtensionType(".woff2", "font/woff2")
	root, err := fs.Sub(webFS, "web")
	if err != nil {
		return webAssets{}, err
	}
	h := sha256.New()
	err = fs.WalkDir(root, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(root, p)
		h.Write([]byte(p))
		h.Write(b)
		return err
	})
	if err != nil {
		return webAssets{}, err
	}
	v := []byte(hex.EncodeToString(h.Sum(nil))[:12])
	index, err := fs.ReadFile(root, "index.html")
	if err != nil {
		return webAssets{}, err
	}
	sw, err := fs.ReadFile(root, "sw.js")
	if err != nil {
		return webAssets{}, err
	}
	apiDocs, err := fs.ReadFile(root, "api.html")
	if err != nil {
		return webAssets{}, err
	}
	tpl, err := template.ParseFS(root, "share.html")
	if err != nil {
		return webAssets{}, err
	}
	dtpl, err := template.ParseFS(root, "drop.html")
	if err != nil {
		return webAssets{}, err
	}
	pub := []byte(strings.TrimRight(publicURL, "/"))
	if len(pub) == 0 {
		pub = []byte("https://hop.example.com")
	}
	apiDocs = bytes.ReplaceAll(apiDocs, []byte("__V__"), v)
	apiDocs = bytes.ReplaceAll(apiDocs, []byte("__PUBLIC_URL__"), pub)
	return webAssets{
		root: root, version: string(v),
		index:    bytes.ReplaceAll(index, []byte("__V__"), v),
		sw:       bytes.ReplaceAll(sw, []byte("__V__"), v),
		apiDocs:  apiDocs,
		shareTpl: tpl,
		dropTpl:  dtpl,
	}, nil
}

func (wa webAssets) handler() http.Handler {
	files := http.FileServerFS(wa.root)
	serve := func(w http.ResponseWriter, ctype string, body []byte) {
		w.Header().Set("Content-Type", ctype)
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(body)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch p := r.URL.Path; {
		case p == "/" || p == "/index.html":
			serve(w, "text/html; charset=utf-8", wa.index)
		case p == "/sw.js":
			serve(w, "text/javascript; charset=utf-8", wa.sw)
		case p == "/api-docs":
			serve(w, "text/html; charset=utf-8", wa.apiDocs)
		case strings.HasSuffix(p, "/") || strings.HasPrefix(p, "/api/") || p == "/share.html" || p == "/drop.html" || p == "/api.html":
			http.NotFound(w, r) // pas de listing de dossier, pas d'API inconnue servie comme page
		default:
			if r.URL.Query().Get("v") != "" {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "no-cache")
			}
			w.Header().Set("ETag", `"`+wa.version+`"`) // l'embed n'a pas de date : sans ETag, tout serait re-téléchargé
			files.ServeHTTP(w, r)
		}
	})
}
