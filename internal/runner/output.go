package runner

import (
	"bytes"
	"io"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

const maxOutputBytes = 16 << 20

type output struct {
	mu             sync.Mutex
	emit           func(Event)
	bytes          int
	truncated      bool
	tail           string
	stdout, stderr *redactingWriter
}

func newOutput(values map[string]string, sink func(Event)) *output {
	o := &output{emit: sink}
	var secrets [][]byte
	for _, v := range values {
		secrets = append(secrets, []byte(v))
	}
	sort.Slice(secrets, func(i, j int) bool { return len(secrets[i]) > len(secrets[j]) })
	o.stdout = &redactingWriter{secrets: secrets, forward: func(b []byte) { o.publish("stdout", b) }}
	o.stderr = &redactingWriter{secrets: secrets, forward: func(b []byte) { o.publish("stderr", b) }}
	return o
}

func (o *output) publish(stream string, b []byte) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(b) == 0 {
		return
	}
	// Do not pass terminal escape/control bytes to the terminal or browser.
	b = bytes.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, b)
	o.tail += strings.ToLower(string(b))
	if len(o.tail) > 8192 {
		o.tail = o.tail[len(o.tail)-8192:]
	}
	if o.truncated {
		return
	}
	remaining := maxOutputBytes - o.bytes
	if len(b) > remaining {
		b = b[:remaining]
		for len(b) > 0 && !utf8.Valid(b) {
			b = b[:len(b)-1]
		}
		o.truncated = true
	}
	o.bytes += len(b)
	if o.emit != nil {
		if len(b) != 0 {
			o.emit(Event{stream, string(b)})
		}
		if o.truncated {
			o.emit(Event{"system", "Output limit reached; further output discarded.\n"})
		}
	}
}
func (o *output) close() { o.stdout.flush(); o.stderr.flush() }
func (o *output) failureReason() string {
	// CLI exit codes remain authoritative. These are best-effort labels
	// for common error messages, not fabricated provider status codes.
	o.mu.Lock()
	defer o.mu.Unlock()
	switch {
	case strings.Contains(o.tail, "rate limit") || strings.Contains(o.tail, "too many requests") || strings.Contains(o.tail, "status 429"):
		return "rate_limited"
	case strings.Contains(o.tail, "unauthorized") || strings.Contains(o.tail, "authentication failed") || strings.Contains(o.tail, "invalid api key") || strings.Contains(o.tail, "status 401") || strings.Contains(o.tail, "not authenticated"):
		return "auth_failed"
	default:
		return "process_failed"
	}
}

type redactingWriter struct {
	secrets  [][]byte
	pending  []byte
	utf8Tail []byte
	forward  func([]byte)
}

var _ io.Writer = (*redactingWriter)(nil)

func (w *redactingWriter) Write(data []byte) (int, error) {
	w.pending = append(w.pending, data...)
	w.drain(false)
	return len(data), nil
}
func (w *redactingWriter) flush() { w.drain(true) }

func (w *redactingWriter) drain(final bool) {
	// Keep only a suffix that might be the beginning of a secret. Replace
	// complete matches even when the child split them across writes.
	var out bytes.Buffer
	i := 0
	for i < len(w.pending) {
		left := w.pending[i:]
		matched, wait := false, false
		for _, secret := range w.secrets {
			if bytes.HasPrefix(left, secret) {
				if wait {
					break
				}
				out.WriteString("[REDACTED]")
				i += len(secret)
				matched = true
				break
			}
			if !final && len(left) < len(secret) && bytes.HasPrefix(secret, left) {
				wait = true
			}
		}
		if matched {
			continue
		}
		if wait {
			break
		}
		out.WriteByte(left[0])
		i++
	}
	w.pending = append(w.pending[:0], w.pending[i:]...)
	data := append(w.utf8Tail, out.Bytes()...)
	end := len(data)
	if !final {
		for n := 1; n <= min(3, len(data)); n++ {
			start := len(data) - n
			if utf8.RuneStart(data[start]) && !utf8.FullRune(data[start:]) {
				end = start
				break
			}
		}
	}
	w.forward(data[:end])
	w.utf8Tail = append(w.utf8Tail[:0], data[end:]...)
}
