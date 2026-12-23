package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"zet/internal/agent"
	"zet/internal/auth"
	"zet/internal/config"
	"zet/internal/store"
)

func decodeData[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v struct {
		Data T `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v.Data
}

func TestTaskHTTPAndWebSocketReplay(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "data")
	script := filepath.Join(root, "fixture")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho hello\necho detail >&2\nsleep 1\nprintf 'content\\n' > result.txt\n"), 0700); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Listen: "127.0.0.1:8080", PublicOrigin: origin, DataDir: dir, SessionTTL: "1h", Agents: agent.Settings{AllowTrustedLocal: true, Profiles: []agent.Profile{{ID: "fixture", Name: "Fixture", Provider: "custom", Execution: "local", Executable: script, PromptMode: "stdin", Timeout: "5s"}}}}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	db, err := store.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := auth.New(db, cfg.TTL()).Setup(ctx, "admin", pass); err != nil {
		t.Fatal(err)
	}
	s, err := New(cfg, db, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cookie, session := doLogin(t, s)
	w := request(s, "POST", "/api/v1/sources", `{"name":"Scratch","kind":"blank"}`, origin, session.CSRFToken, cookie)
	requireStatus(t, w, 201)
	source := decodeData[store.Source](t, w)
	taskPath := "/api/v1/tasks"
	body := `{"source_id":"` + source.ID + `","title":"Fix","prompt":"Write content","profile_ids":["fixture"],"confirm_local":true}`
	requireStatus(t, request(s, "POST", taskPath, body, origin, "bad", cookie), 403)
	requireStatus(t, request(s, "POST", taskPath, `null`, origin, session.CSRFToken, cookie), 400)
	requireStatus(t, request(s, "POST", taskPath, strings.Replace(body, `"confirm_local":true`, `"confirm_local":false`, 1), origin, session.CSRFToken, cookie), 403)
	requireStatus(t, request(s, "POST", taskPath, strings.Replace(body, `"fixture"`, `"missing"`, 1), origin, session.CSRFToken, cookie), 400)
	requireStatus(t, request(s, "GET", taskPath, "", "", ""), 401)
	w = request(s, "POST", taskPath, body, origin, session.CSRFToken, cookie)
	requireStatus(t, w, 201)
	task := decodeData[store.TaskDetail](t, w)
	if len(task.Runs) != 1 || task.Runs[0].Status != store.Queued {
		t.Fatalf("%+v", task)
	}
	id := task.Runs[0].ID
	runPath := "/api/v1/runs/" + id
	requireStatus(t, request(s, "GET", taskPath+"/"+task.Task.ID, "", "", "", cookie), 200)
	requireStatus(t, request(s, "GET", runPath+"/events?after=99999", "", "", "", cookie), 400)
	requireStatus(t, request(s, "GET", runPath+"/events", "", "", ""), 401)
	srv := httptest.NewServer(s)
	defer srv.Close()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + runPath + "/stream"
	dial := func(originHeader string, authenticated bool, after string) (*websocket.Conn, *http.Response, error) {
		header := http.Header{"Origin": []string{originHeader}}
		if authenticated {
			header.Set("Cookie", cookie.Name+"="+cookie.Value)
		}
		return websocket.Dial(ctx, wsURL+"?after="+after, &websocket.DialOptions{HTTPHeader: header})
	}
	for _, v := range []struct {
		origin string
		auth   bool
		code   int
	}{{"https://evil.example", true, 403}, {origin, false, 401}} {
		c, resp, err := dial(v.origin, v.auth, "0")
		if c != nil {
			c.CloseNow()
		}
		if err == nil || resp == nil || resp.StatusCode != v.code {
			t.Fatalf("unexpected upgrade: %v %v", resp, err)
		}
		resp.Body.Close()
	}
	bad, _, err := dial(origin, true, "0")
	if err != nil {
		t.Fatal(err)
	}
	if err := wsjson.Write(ctx, bad, map[string]string{"csrf_token": "wrong"}); err != nil {
		t.Fatal(err)
	}
	var msg streamMessage
	if err := wsjson.Read(ctx, bad, &msg); websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Fatalf("bad csrf: %v", err)
	}
	bad.CloseNow()
	conn, _, err := dial(origin, true, "0")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if err := wsjson.Write(ctx, conn, map[string]string{"csrf_token": session.CSRFToken}); err != nil {
		t.Fatal(err)
	}
	if err := wsjson.Read(ctx, conn, &msg); err != nil || msg.Type != "run" {
		t.Fatalf("snapshot %v %v", msg, err)
	}
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	var after int64
	var stdout, stderr string
	for {
		var m streamMessage
		if err := wsjson.Read(ctx, conn, &m); err != nil {
			t.Fatal(err)
		}
		if m.Event != nil {
			if m.Event.Seq != after+1 {
				t.Fatalf("event gap: %+v", m.Event)
			}
			after = m.Event.Seq
			if m.Event.Stream == "stdout" {
				stdout += m.Event.Text
			}
			if m.Event.Stream == "stderr" {
				stderr += m.Event.Text
			}
		}
		if m.Run != nil && store.Terminal(m.Run.Status) {
			if m.Run.Status != store.Succeeded || m.Run.LastSeq != after {
				t.Fatalf("%+v", m.Run)
			}
			break
		}
	}
	if !strings.Contains(stdout, "hello") || !strings.Contains(stderr, "detail") {
		t.Fatalf("%q %q", stdout, stderr)
	}
	// Resume from the previous event, including terminal state.
	replay, _, err := dial(origin, true, "1")
	if err != nil {
		t.Fatal(err)
	}
	defer replay.CloseNow()
	if err := wsjson.Write(ctx, replay, map[string]string{"csrf_token": session.CSRFToken}); err != nil {
		t.Fatal(err)
	}
	var replaySeq int64 = 1
	for {
		var m streamMessage
		if err := wsjson.Read(ctx, replay, &m); err != nil {
			t.Fatal(err)
		}
		if m.Event != nil {
			if m.Event.Seq != replaySeq+1 {
				t.Fatal("replay gap")
			}
			replaySeq = m.Event.Seq
		}
		if m.Run != nil && store.Terminal(m.Run.Status) && replaySeq == m.Run.LastSeq {
			break
		}
	}
	if replaySeq != after {
		t.Fatal("replay incomplete")
	}
	w = request(s, "GET", "/api/v1/workspaces/"+id+"/diff?path=result.txt", "", "", "", cookie)
	requireStatus(t, w, 200)
	if !strings.Contains(w.Body.String(), "+content") {
		t.Fatal(w.Body.String())
	}
	requireStatus(t, request(s, "GET", runPath+"/events?after=1&limit=2", "", "", "", cookie), 200)
	requireStatus(t, request(s, "POST", runPath+"/cancel", "", origin, "invalid", cookie), 403)
	requireStatus(t, request(s, "POST", runPath+"/capture", "", origin, "bad", cookie), 403)
	requireStatus(t, request(s, "GET", runPath+"/export", "", "", "", cookie), 404)
	requireStatus(t, request(s, "POST", runPath+"/capture", "", origin, session.CSRFToken, cookie), 200)
	requireStatus(t, request(s, "GET", runPath+"/result", "", "", "", cookie), 200)
	requireStatus(t, request(s, "GET", runPath+"/export", "", "", ""), 401)
	export := request(s, "GET", runPath+"/export", "", "", "", cookie)
	requireStatus(t, export, 200)
	if export.Header().Get("Content-Type") != "application/zip" || !strings.HasPrefix(export.Body.String(), "PK") {
		t.Fatal("not a ZIP")
	}
	requireStatus(t, request(s, "POST", runPath+"/approve", `{"confirm":false}`, origin, session.CSRFToken, cookie), 400)

}
