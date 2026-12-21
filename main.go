// hop — transferts rapides de textes et fichiers entre appareils, liens publics et boîtes de dépôt.
// Un seul binaire Go (interface embarquée), SQLite + fichiers dans HOP_DATA_DIR.
package main

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"golang.org/x/crypto/bcrypt"
)

type App struct {
	cfg       Config
	db        *sql.DB
	events    *hub
	limiter   *limiter
	reveals   *revealCache
	web       webAssets
	dummyHash string
	startedAt time.Time
	quotaMu   sync.Mutex
	signupMu  sync.Mutex
	mailMu    sync.Mutex
}

func newApp(cfg Config) (*App, error) {
	if err := os.MkdirAll(filepath.Join(cfg.DataDir, "files"), 0o700); err != nil {
		return nil, err
	}
	db, err := openDB(filepath.Join(cfg.DataDir, "flashycopy.sqlite"))
	if err != nil {
		return nil, err
	}
	web, err := loadWeb(cfg.PublicURL)
	if err != nil {
		return nil, err
	}
	dummy, _ := bcrypt.GenerateFromPassword([]byte(newToken(16)), bcryptCost)
	return &App{cfg: cfg, db: db, events: newHub(), limiter: newLimiter(15 * time.Minute), reveals: newRevealCache(), web: web, dummyHash: string(dummy), startedAt: time.Now()}, nil
}

func (a *App) routes() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	m.HandleFunc("GET /api/public", a.handlePublic)
	m.HandleFunc("POST /api/login", a.handleLogin)
	m.HandleFunc("POST /api/spaces", a.handleCreateSpace)
	m.HandleFunc("POST /api/logout", a.handleLogout)
	// apiOrSession : ouvert aussi aux jetons d'API (contenu de l'espace) ; authed : appareil seulement.
	m.HandleFunc("GET /api/me", a.apiOrSession(a.handleMe))
	m.HandleFunc("PATCH /api/account/profile", a.authed(a.handleUpdateProfile))
	m.HandleFunc("GET /api/account/avatar", a.authed(a.handleGetAvatar))
	m.HandleFunc("POST /api/account/avatar", a.authed(a.handleUploadAvatar))
	m.HandleFunc("DELETE /api/account/avatar", a.authed(a.handleDeleteAvatar))
	m.HandleFunc("POST /api/account/password", a.authed(a.handleChangePassword))
	m.HandleFunc("DELETE /api/account", a.authed(a.handleDeleteAccount))
	m.HandleFunc("GET /api/items", a.apiOrSession(a.handleList))
	m.HandleFunc("DELETE /api/items", a.authed(a.handleClear))
	m.HandleFunc("GET /api/zip", a.apiOrSession(a.handleZip))
	m.HandleFunc("POST /api/texts", a.apiOrSession(a.handleAddText))
	m.HandleFunc("PATCH /api/items/{id}", a.apiOrSession(a.handlePatchItem))
	m.HandleFunc("POST /api/items/delete", a.apiOrSession(a.handleDeleteBatch))
	m.HandleFunc("DELETE /api/items/{id}", a.apiOrSession(a.handleDelete))
	m.HandleFunc("GET /api/items/{id}/raw", a.apiOrSession(a.handleRaw))
	m.HandleFunc("POST /api/items/{id}/reveal", a.apiOrSession(a.handleReveal))
	m.HandleFunc("POST /api/uploads", a.apiOrSession(a.handleUploadCreate))
	m.HandleFunc("GET /api/uploads/{id}", a.apiOrSession(a.handleUploadStatus))
	m.HandleFunc("PUT /api/uploads/{id}/{idx}", a.apiOrSession(a.handleUploadChunk))
	m.HandleFunc("POST /api/uploads/{id}/complete", a.apiOrSession(a.handleUploadComplete))
	m.HandleFunc("PUT /api/files/{name}", a.apiOrSession(a.handleFilePut))
	m.HandleFunc("GET /api/events", a.authed(a.handleEvents))
	m.HandleFunc("POST /api/pair", a.authed(a.handlePairCreate))
	m.HandleFunc("POST /api/pair/request", a.handlePairRequest)
	m.HandleFunc("POST /api/pair/approve", a.authed(a.handlePairApprove))
	m.HandleFunc("POST /api/pair/claim", a.handlePairClaim)
	m.HandleFunc("GET /api/devices", a.authed(a.handleDevices))
	m.HandleFunc("DELETE /api/devices/{id}", a.authed(a.handleRevoke))
	m.HandleFunc("POST /api/items/{id}/shares", a.apiOrSession(a.handleShareCreate))
	m.HandleFunc("GET /api/items/{id}/shares", a.apiOrSession(a.handleShareList))
	m.HandleFunc("POST /api/shares", a.apiOrSession(a.handleBatchShareCreate))
	m.HandleFunc("GET /api/shares", a.apiOrSession(a.handleBatchShareList))
	m.HandleFunc("DELETE /api/shares", a.apiOrSession(a.handleShareRevokeAll))
	m.HandleFunc("GET /api/shares/{token}/qr", a.apiOrSession(a.handleShareQR))
	m.HandleFunc("GET /api/shares/{token}/downloads", a.apiOrSession(a.handleShareDownloads))
	m.HandleFunc("PATCH /api/shares/{token}", a.apiOrSession(a.handleShareUpdate))
	m.HandleFunc("DELETE /api/shares/{token}", a.apiOrSession(a.handleShareRevoke))
	// Jetons d'API : session d'appareil seulement (un jeton ne crée pas d'autres jetons).
	m.HandleFunc("GET /api/tokens", a.authed(a.handleTokenList))
	m.HandleFunc("POST /api/tokens", a.authed(a.handleTokenCreate))
	m.HandleFunc("DELETE /api/tokens/{id}", a.authed(a.handleTokenRevoke))
	m.HandleFunc("POST /api/invites", a.adminOnly(a.handleInviteCreate))
	m.HandleFunc("GET /api/invites", a.adminOnly(a.handleInviteList))
	m.HandleFunc("DELETE /api/invites/{id}", a.adminOnly(a.handleInviteRevoke))
	m.HandleFunc("GET /api/admin/spaces", a.adminOnly(a.handleAdminSpaces))
	m.HandleFunc("PATCH /api/admin/spaces/{id}", a.adminOnly(a.handleAdminPatchSpace))
	m.HandleFunc("DELETE /api/admin/spaces/{id}", a.adminOnly(a.handleAdminDeleteSpace))
	m.HandleFunc("POST /api/drops", a.apiOrSession(a.handleDropCreate))
	m.HandleFunc("GET /api/drops", a.apiOrSession(a.handleDropList))
	m.HandleFunc("DELETE /api/drops/{token}", a.apiOrSession(a.handleDropRevoke))
	m.HandleFunc("GET /d/{token}", a.handleDropPage)
	m.HandleFunc("GET /d/{token}/items", a.handleDropItems)
	m.HandleFunc("GET /d/{token}/items/{id}/preview", a.handleDropItemPreview)
	m.HandleFunc("GET /d/{token}/items/{id}/raw", a.handleDropItemRaw)
	m.HandleFunc("POST /d/{token}/text", a.handleDropText)
	m.HandleFunc("POST /d/{token}/uploads", a.handleDropUploadCreate)
	m.HandleFunc("PUT /d/{token}/uploads/{id}/{idx}", a.handleDropUploadChunk)
	m.HandleFunc("POST /d/{token}/uploads/{id}/complete", a.handleDropUploadComplete)
	m.HandleFunc("DELETE /d/{token}/items/{id}", a.handleDropDelete)
	m.HandleFunc("GET /p/{token}", a.handlePairUse)
	m.HandleFunc("GET /s/{token}", a.handleSharePage)
	m.HandleFunc("GET /s/{token}/preview", a.handleSharePreview)
	m.HandleFunc("POST /s/{token}/reveal", a.handleShareReveal)
	m.HandleFunc("GET /s/{token}/dl", a.handleShareDownload)
	m.HandleFunc("POST /s/{token}/dl", a.handleShareDownload)
	m.Handle("GET /", a.web.handler())
	return a.secure(m)
}

func main() {
	cfg, err := loadConfig()
	if err != nil {
		log.Fatal(err)
	}
	app, err := newApp(cfg)
	if err != nil {
		log.Fatal(err)
	}
	defer app.db.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go app.janitor(ctx)

	srv := &http.Server{
		Addr:    cfg.Addr,
		Handler: app.routes(),
		// Pas de ReadTimeout ni de WriteTimeout : un morceau de 8 Mo sur une liaison mobile lente,
		// un gros téléchargement ou le flux SSE dépasseraient toute valeur raisonnable.
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		// Les requêtes héritent de ctx : à l'arrêt, les flux SSE se ferment au lieu de bloquer Shutdown.
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	go func() {
		<-ctx.Done()
		sh, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(sh)
	}()
	log.Printf("hop %s sur %s (préfixe public %q, données %s)", app.web.version, cfg.Addr, cfg.BasePath, cfg.DataDir)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
