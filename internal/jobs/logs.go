package jobs

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"zet/internal/runner"
	"zet/internal/store"
)

type collector struct {
	ch   chan runner.Event
	done chan error
}

func newCollector(db *store.Store, id string, cancel context.CancelFunc) *collector {
	c := &collector{make(chan runner.Event, 64), make(chan error, 1)}
	go func() {
		ticker := time.NewTicker(120 * time.Millisecond)
		defer ticker.Stop()
		var batch []store.Log
		var size int
		var failed error
		flush := func() {
			if failed == nil && len(batch) > 0 {
				ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
				failed = db.AppendLogs(ctx, id, batch)
				stop()
				if failed != nil {
					cancel()
				}
			}
			batch = nil
			size = 0
		}
		for {
			select {
			case e, ok := <-c.ch:
				if !ok {
					flush()
					c.done <- failed
					return
				}
				if failed != nil {
					continue
				}
				str := strings.ToValidUTF8(e.Text, "�")
				for len(str) > 0 {
					n := min(len(str), store.MaxEventText)
					for n < len(str) && !utf8.RuneStart(str[n]) {
						n--
					}
					part := str[:n]
					str = str[n:]
					if len(batch) > 0 && batch[len(batch)-1].Stream == e.Stream && len(batch[len(batch)-1].Text)+n <= store.MaxEventText {
						batch[len(batch)-1].Text += part
					} else {
						batch = append(batch, store.Log{Stream: e.Stream, Text: part})
					}
					size += n
					if size >= 65536 || len(batch) >= 32 {
						flush()
					}
				}
			case <-ticker.C:
				flush()
			}
		}
	}()
	return c
}
func (c *collector) emit(e runner.Event) { c.ch <- e }
func (c *collector) close() error        { close(c.ch); return <-c.done }
