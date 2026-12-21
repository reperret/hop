package main

import (
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	thumbSize      = 128
	thumbMinBytes  = 32 << 10   // en dessous de 32 Ko, inutile de réencoder
	thumbMaxPixels = 36_000_000 // garde-fou anti-bombe de décompression
	thumbMaxSide   = 8192
)

func (a *App) thumbPath(spaceID, id string) string {
	return filepath.Join(a.cfg.DataDir, "files", spaceID, id+".thumb")
}

// ensureThumb génère (une seule fois) une miniature JPEG carrée 128×128 pour un fichier image.
// Retourne ("", false) si le fichier est déjà petit, trop grand en pixels ou non décodable,
// afin que l'appelant bascule proprement sur l'original.
func (a *App) ensureThumb(spaceID, id string) (string, bool) {
	tp := a.thumbPath(spaceID, id)
	if _, err := os.Stat(tp); err == nil {
		return tp, true
	}
	f, err := os.Open(a.filePath(spaceID, id))
	if err != nil {
		return "", false
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil || info.Size() <= thumbMinBytes {
		return "", false
	}
	cfg, _, err := image.DecodeConfig(f)
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 ||
		cfg.Width > thumbMaxSide || cfg.Height > thumbMaxSide ||
		int64(cfg.Width)*int64(cfg.Height) > thumbMaxPixels {
		return "", false
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", false
	}
	src, _, err := image.Decode(f)
	if err != nil {
		return "", false
	}

	b := src.Bounds()
	side := min(b.Dx(), b.Dy())
	x0 := b.Min.X + (b.Dx()-side)/2
	y0 := b.Min.Y + (b.Dy()-side)/2
	crop := image.Rect(x0, y0, x0+side, y0+side)

	dst := image.NewRGBA(image.Rect(0, 0, thumbSize, thumbSize))
	draw.Draw(dst, dst.Bounds(), &image.Uniform{color.White}, image.Point{}, draw.Src)
	xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, crop, xdraw.Over, nil)

	tmp := tp + "." + newID()[:8] + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", false
	}
	err = jpeg.Encode(out, dst, &jpeg.Options{Quality: 80})
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return "", false
	}
	if err := os.Rename(tmp, tp); err != nil {
		_ = os.Remove(tmp)
		return "", false
	}
	return tp, true
}

func (a *App) serveThumb(w http.ResponseWriter, r *http.Request, spaceID, id string, created int64) bool {
	tp, ok := a.ensureThumb(spaceID, id)
	if !ok {
		return false
	}
	f, err := os.Open(tp)
	if err != nil {
		return false
	}
	defer f.Close()
	h := w.Header()
	h.Set("Content-Type", "image/jpeg")
	h.Set("Content-Disposition", "inline")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, "", time.Unix(created, 0), f)
	return true
}
