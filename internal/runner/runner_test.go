package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"zet/internal/agent"
)

func fixture(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fixture")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\n"+body+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}
func localProfile(t *testing.T, body string) agent.Profile {
	return agent.Profile{ID: "test", Name: "Test fixture", Provider: "custom", Execution: "local", Executable: fixture(t, body), PromptMode: "stdin", Timeout: "5s"}
}
func localRunner(t *testing.T, p agent.Profile, limit int) *Runner {
	t.Helper()
	r, err := New(agent.Settings{Profiles: []agent.Profile{p}, AllowTrustedLocal: true, MaxConcurrent: limit})
	if err != nil {
		t.Fatal(err)
	}
	return r
}
func TestLocalProcessOutputExitAndReview(t *testing.T) {
	t.Setenv("ZET_TEST_TOKEN", "secret-value-123")
	t.Setenv("ZET_NOT_PASSED", "unrelated")
	p := localProfile(t, `cat > result.txt
printf 'secret-value-'
sleep 0.02
printf '123\n'
printf '%s\n' "${MOCK_API_KEY:?}" >&2
test -z "${ZET_NOT_PASSED:-}"
printf '\033[31mDone\n'
exit 7`)
	p.Credentials = map[string]string{"MOCK_API_KEY": "ZET_TEST_TOKEN"}
	r := localRunner(t, p, 1)
	dir := t.TempDir()
	var stdout, stderr strings.Builder
	res := r.Run(t.Context(), uuid.NewString(), p.ID, dir, "hello $(not executed)", func(e Event) {
		if e.Stream == "stdout" {
			stdout.WriteString(e.Text)
		} else {
			stderr.WriteString(e.Text)
		}
	})
	if res.Reason != "process_failed" || res.ExitCode == nil || *res.ExitCode != 7 || !res.Stopped {
		t.Fatalf("%+v", res)
	}
	got, err := os.ReadFile(filepath.Join(dir, "result.txt"))
	if err != nil || string(got) != "hello $(not executed)" {
		t.Fatalf("%q %v", got, err)
	}
	if strings.Contains(stdout.String()+stderr.String(), "secret-value") || !strings.Contains(stdout.String(), "[REDACTED]") || !strings.Contains(stderr.String(), "[REDACTED]") || strings.Contains(stdout.String(), "\x1b") {
		t.Fatalf("%q %q", stdout.String(), stderr.String())
	}
}

func TestTimeoutAndCancellation(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		t.Run(map[bool]string{false: "timeout", true: "cancellation"}[cancelled], func(t *testing.T) {
			p := localProfile(t, "sleep 60 &\nwait")
			p.Timeout = "1s"
			r := localRunner(t, p, 1)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if cancelled {
				time.AfterFunc(80*time.Millisecond, cancel)
			}
			start := time.Now()
			res := r.Run(ctx, uuid.NewString(), p.ID, t.TempDir(), "test", nil)
			want := "timeout"
			if cancelled {
				want = "cancelled"
			}
			if res.Reason != want || !res.Stopped || time.Since(start) > 4*time.Second {
				t.Fatalf("%+v", res)
			}
		})
	}
}

func TestConcurrencyLimit(t *testing.T) {
	p := localProfile(t, "printf 'started\n'\nsleep 0.25\nprintf 'finished\n'")
	for _, limit := range []int{1, 2} {
		r := localRunner(t, p, limit)
		var wg sync.WaitGroup
		var mu sync.Mutex
		active, maxActive := 0, 0
		dirs := []string{t.TempDir(), t.TempDir(), t.TempDir()}
		for _, dir := range dirs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				res := r.Run(t.Context(), uuid.NewString(), p.ID, dir, "test", func(e Event) {
					mu.Lock()
					defer mu.Unlock()
					if strings.Contains(e.Text, "started") {
						active++
						maxActive = max(maxActive, active)
					}
					if strings.Contains(e.Text, "finished") {
						active--
					}
				})
				if res.Reason != "succeeded" {
					t.Errorf("%+v", res)
				}
			}()
		}
		wg.Wait()
		if maxActive != limit || active != 0 {
			t.Fatalf("limit %d, observed %d active %d", limit, maxActive, active)
		}
	}
}

func TestRedactionBoundariesAndOutputCap(t *testing.T) {
	var text strings.Builder
	o := newOutput(map[string]string{"a": "abc", "b": "abcdef"}, func(e Event) { text.WriteString(e.Text) })
	o.stdout.Write([]byte("ab"))
	o.stdout.Write([]byte("c"))
	o.stdout.Write([]byte("def\n"))
	o.stdout.Write([]byte{0xe2})
	o.stdout.Write([]byte{0x82, 0xac})
	o.close()
	if text.String() != "[REDACTED]\n€" {
		t.Fatalf("%q", text.String())
	}
	n := 0
	o = newOutput(nil, func(e Event) {
		if e.Stream != "system" {
			n += len(e.Text)
		}
	})
	for i := 0; i < 17; i++ {
		o.stderr.Write([]byte(strings.Repeat("x", 1<<20)))
	}
	o.close()
	if n != maxOutputBytes || !o.truncated {
		t.Fatalf("n=%d truncated=%v", n, o.truncated)
	}
}
func TestDockerArgumentsAndFailClosed(t *testing.T) {
	p := agent.Profile{ID: "test", Name: "Test", Provider: "codex", Image: "sha256:" + strings.Repeat("a", 64)}
	spec, err := agent.Build(p, "test")
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(createArgs(p, spec, "/tmp/zet/tree", "run", 1000, 1000, map[string]string{"CODEX_API_KEY": "sensitive"}), " ")
	for _, want := range []string{"--network none", "--cap-drop ALL", "--read-only", "--user 1000:1000", "--pull never", "--memory 2048m", "--pids-limit 256", "--log-driver none", "--env CODEX_API_KEY", "dst=/workspace", "--security-opt no-new-privileges=true"} {
		if !strings.Contains(args, want) {
			t.Fatalf("missing %s", want)
		}
	}
	for _, not := range []string{"sensitive", "--privileged", "docker.sock", "--network host"} {
		if strings.Contains(args, not) {
			t.Fatalf("unexpected %s", not)
		}
	}
	r, err := New(agent.Settings{Profiles: []agent.Profile{p}})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	res := r.Run(t.Context(), uuid.NewString(), p.ID, t.TempDir(), "test", nil)
	if res.Reason != "docker_unavailable" || !res.Stopped {
		t.Fatalf("%+v", res)
	}
}

func TestDockerLive(t *testing.T) {
	image := os.Getenv("ZET_TEST_IMAGE")
	if image == "" {
		t.Skip("set ZET_TEST_IMAGE to a locally available pinned image with touch")
	}
	if _, err := exec.LookPath("docker"); err != nil {
		t.Fatal(err)
	}
	p := agent.Profile{ID: "offline", Name: "Offline smoke", Provider: "custom", Image: image, Executable: "touch", Args: []string{"result.txt"}, PromptMode: "stdin", Timeout: "15s"}
	settings := agent.Settings{Profiles: []agent.Profile{p}, DockerHost: os.Getenv("ZET_TEST_DOCKER_HOST")}
	r, err := New(settings)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	res := r.Run(t.Context(), uuid.NewString(), p.ID, dir, "test", nil)
	if res.Reason != "succeeded" || !res.Stopped {
		t.Fatalf("%+v", res)
	}
	if _, err := os.Stat(filepath.Join(dir, "result.txt")); err != nil {
		t.Fatal(err)
	}
}
