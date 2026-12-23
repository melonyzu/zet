package api

import (
	"net"
	"net/http"
	"sync"
	"time"
)

// A controller is single-operator in v0.1. Use a bounded fixed window both
// globally and per TCP peer, deliberately ignoring untrusted proxy headers.
// The global cap also bounds the size of the peer map.
type loginLimiter struct {
	mu    sync.Mutex
	start time.Time
	total int
	peers map[string]int
}

func (l *loginLimiter) allow(r *http.Request, now time.Time) bool {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		peer = r.RemoteAddr
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.start.IsZero() || now.Sub(l.start) >= time.Minute {
		l.start, l.total, l.peers = now, 0, make(map[string]int)
	}
	if l.total >= 30 || l.peers[peer] >= 5 {
		return false
	}
	l.total++
	l.peers[peer]++
	return true
}
