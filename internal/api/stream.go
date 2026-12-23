package api

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"zet/internal/auth"
	"zet/internal/store"
)

type streamMessage struct {
	Type  string       `json:"type"`
	Run   *store.Run   `json:"run,omitempty"`
	Event *store.Event `json:"event,omitempty"`
}

func (s *Server) runStream(w http.ResponseWriter, r *http.Request) {
	if !s.requireOrigin(w, r) {
		return
	}
	session, ok := s.currentSession(w, r)
	if !ok {
		return
	}
	token := s.readCookie(r, "session")
	id := r.PathValue("id")
	run, err := s.store.GetRun(r.Context(), id)
	if err != nil {
		s.jobError(w, r, err)
		return
	}
	after, ok := queryInt(r, "after", 0, 0, run.LastSeq)
	if !ok {
		problem(w, 400, "invalid_cursor", "Invalid event cursor")
		return
	}
	select {
	case s.streamSlots <- struct{}{}:
		defer func() { <-s.streamSlots }()
	default:
		problem(w, 429, "stream_limit", "Too many live streams")
		return
	}
	origin, _ := url.Parse(s.cfg.PublicOrigin)
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: []string{origin.Host}})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	ctx, cancel := context.WithDeadline(s.streamCtx, session.ExpiresAt)
	defer cancel()
	conn.SetReadLimit(1024)
	handshake, stop := context.WithTimeout(ctx, 5*time.Second)
	var hello struct {
		CSRF string `json:"csrf_token"`
	}
	err = wsjson.Read(handshake, conn, &hello)
	stop()
	current, sessionErr := s.auth.Session(ctx, token)
	if err != nil || sessionErr != nil || !auth.ValidCSRF(current.CSRFToken, hello.CSRF) {
		_ = conn.Close(websocket.StatusPolicyViolation, "Authentication required")
		return
	}
	ctx = conn.CloseRead(ctx)
	write := func(v streamMessage) bool {
		wctx, stop := context.WithTimeout(ctx, 5*time.Second)
		defer stop()
		return wsjson.Write(wctx, conn, v) == nil
	}
	if !write(streamMessage{Type: "run", Run: &run}) {
		return
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	lastCheck := time.Now()
	lastPing := time.Now()
	for {
		if ctx.Err() != nil {
			return
		}
		if time.Since(lastCheck) >= 5*time.Second {
			if _, err := s.auth.Session(ctx, token); err != nil {
				_ = conn.Close(websocket.StatusPolicyViolation, "Session ended")
				return
			}
			lastCheck = time.Now()
		}
		events, err := s.store.Events(ctx, id, after, 100)
		if err != nil {
			return
		}
		for _, event := range events {
			if time.Since(lastCheck) >= 5*time.Second {
				if _, err := s.auth.Session(ctx, token); err != nil {
					_ = conn.Close(websocket.StatusPolicyViolation, "Session ended")
					return
				}
				lastCheck = time.Now()
			}
			if !write(streamMessage{Type: "event", Event: &event}) {
				return
			}
			after = event.Seq
		}
		run, err = s.store.GetRun(ctx, id)
		if err != nil {
			return
		}
		if after < run.LastSeq {
			continue
		}
		if store.Terminal(run.Status) {
			if write(streamMessage{Type: "run", Run: &run}) {
				_ = conn.Close(websocket.StatusNormalClosure, "Run ended")
			}
			return
		}
		if time.Since(lastPing) >= 15*time.Second {
			ping, stop := context.WithTimeout(ctx, 5*time.Second)
			err = conn.Ping(ping)
			stop()
			if err != nil {
				return
			}
			lastPing = time.Now()
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
