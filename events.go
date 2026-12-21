package main

// Temps réel par Server-Sent Events : chaque appareil connecté à un espace garde un flux
// ouvert et reçoit « changed » dès qu'un élément y est ajouté ou retiré, puis relit la liste.
// SSE plutôt que WebSocket : le trafic ne va que du serveur vers le navigateur, EventSource
// se reconnecte tout seul, et Nginx le relaie sans configuration particulière.

import (
	"fmt"
	"net/http"
	"sync"
	"time"
)

type hub struct {
	mu   sync.Mutex
	subs map[string]map[chan struct{}]struct{}
}

func newHub() *hub { return &hub{subs: map[string]map[chan struct{}]struct{}{}} }

func (h *hub) subscribe(spaceID string) (chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	h.mu.Lock()
	if h.subs[spaceID] == nil {
		h.subs[spaceID] = map[chan struct{}]struct{}{}
	}
	h.subs[spaceID][ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.subs[spaceID], ch)
		if len(h.subs[spaceID]) == 0 {
			delete(h.subs, spaceID)
		}
		h.mu.Unlock()
	}
}

// publish ne bloque jamais : un abonné qui a déjà une notification en attente n'en a pas besoin d'une deuxième.
func (h *hub) publish(spaceID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs[spaceID] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (a *App) handleEvents(w http.ResponseWriter, r *http.Request, s *session) {
	fl, ok := w.(http.Flusher)
	if !ok {
		jsonErr(w, http.StatusInternalServerError, "server", "Flux non pris en charge.")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // Nginx relaie chaque événement tout de suite
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, "retry: 3000\n\n")
	fl.Flush()

	ch, cancel := a.events.subscribe(s.SpaceID)
	defer cancel()
	// 25 s : sous les 60 s de proxy_read_timeout par défaut, et l'occasion de vérifier que
	// l'appareil n'a pas été retiré entre-temps.
	tick := time.NewTicker(25 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ch:
			fmt.Fprint(w, "event: changed\ndata: {}\n\n")
		case <-tick.C:
			var one int
			err := a.db.QueryRow(`SELECT 1 FROM sessions WHERE id = ? AND expires_at > ?`, s.ID, time.Now().Unix()).Scan(&one)
			if err != nil {
				fmt.Fprint(w, "event: revoked\ndata: {}\n\n")
				fl.Flush()
				return
			}
			fmt.Fprint(w, ": ping\n\n")
		}
		fl.Flush()
	}
}
