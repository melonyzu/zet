package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"zet/internal/agent"
)

const runLabel = "io.zet.run"

var containerID = regexp.MustCompile(`^[a-f0-9]{64}$`)

type dockerClient struct {
	exe, host, config string
}

func (d dockerClient) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, d.exe, append([]string{"--host", d.host, "--config", d.config}, args...)...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + d.config, "LANG=C"}
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

type cappedBuffer struct {
	buf      bytes.Buffer
	overflow bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	n := min(len(p), 65536-b.buf.Len())
	b.buf.Write(p[:n])
	b.overflow = b.overflow || n < len(p)
	return len(p), nil
}
func (d dockerClient) control(ctx context.Context, args ...string) (string, error) {
	cmd := d.command(ctx, args...)
	var out cappedBuffer
	cmd.Stdout = &out
	cmd.Stderr = io.Discard
	err := cmd.Run()
	if err != nil || out.overflow {
		return "", errors.New("Docker control operation failed")
	}
	return strings.TrimSpace(out.buf.String()), nil
}

// Docker may silently ignore resource flags on hosts without the required
// cgroup controllers. Check capabilities before creating any container.
type daemonInfo struct {
	OSType, CgroupDriver, CgroupVersion            string
	MemoryLimit, SwapLimit, CpuCfsQuota, PidsLimit bool
	SecurityOptions                                []string
}

func (i daemonInfo) executionUser(uid, gid int, socketOwner uint32) (int, int, error) {
	if i.OSType != "linux" || !i.MemoryLimit || !i.SwapLimit || !i.CpuCfsQuota || !i.PidsLimit {
		return 0, 0, errors.New("Docker daemon lacks required resource controls")
	}
	var rootless, remapped, seccomp bool
	for _, opt := range i.SecurityOptions {
		switch {
		case strings.HasPrefix(opt, "name=rootless"):
			rootless = true
		case strings.HasPrefix(opt, "name=userns"):
			remapped = true
		case strings.HasPrefix(opt, "name=seccomp") && !strings.Contains(opt, "unconfined"):
			seccomp = true
		}
	}
	if !seccomp {
		return 0, 0, errors.New("Docker daemon lacks default seccomp")
	}
	if rootless {
		if socketOwner != uint32(uid) || i.CgroupDriver != "systemd" || i.CgroupVersion != "2" {
			return 0, 0, errors.New("rootless Docker requires a same-user socket and systemd cgroup v2")
		}
		// Rootless container UID 0 maps to the unprivileged daemon user.
		// A mapped subordinate UID cannot write the private bind mount.
		return 0, 0, nil
	}
	if remapped {
		return 0, 0, errors.New("userns-remap is not supported for private bind mounts")
	}
	return uid, gid, nil
}

func createArgs(p agent.Profile, s agent.Spec, dir, id string, uid, gid int, values map[string]string) []string {
	cpu, mem, pids := p.Limits()
	network := p.Network
	if network == "" {
		network = "none"
	}
	memory := strconv.Itoa(mem) + "m"
	user := fmt.Sprintf("%d:%d", uid, gid)
	tmpHome := fmt.Sprintf("/home/zet:rw,nosuid,nodev,size=256m,uid=%d,gid=%d,mode=0700", uid, gid)
	args := []string{"container", "create", "--name", "zet-" + id, "--label", runLabel + "=" + id,
		"--pull", "never", "--restart", "no", "--init", "--interactive", "--user", user,
		"--read-only", "--cap-drop", "ALL", "--security-opt", "no-new-privileges=true",
		"--cpus", strconv.Itoa(cpu), "--memory", memory, "--memory-swap", memory,
		"--pids-limit", strconv.Itoa(pids), "--ulimit", "core=0:0", "--log-driver", "none",
		"--network", network, "--mount", "type=bind,src=" + dir + ",dst=/workspace,bind-recursive=disabled",
		"--tmpfs", "/tmp:rw,nosuid,nodev,size=256m,mode=1777", "--tmpfs", tmpHome,
		"--workdir", "/workspace", "--env", "HOME=/home/zet", "--env", "TMPDIR=/tmp",
		"--env", "TERM=dumb", "--entrypoint", s.Executable}
	for _, kv := range envList(s.Env) {
		args = append(args, "--env", kv)
	}
	// Docker obtains secret values from the client environment; argv only
	// contains variable names. The trusted Docker daemon can inspect them.
	for _, kv := range envList(values) {
		k, _, _ := strings.Cut(kv, "=")
		args = append(args, "--env", k)
	}
	return append(append(args, p.Image), s.Args...)
}

type containerState struct {
	Status    string
	Running   bool
	ExitCode  int
	OOMKilled bool
}

func (r *Runner) docker(ctx context.Context, p agent.Profile, s agent.Spec, dir string, values map[string]string, o *output, result *Result) {
	exe, err := exec.LookPath("docker")
	if err != nil {
		result.Reason = "docker_unavailable"
		return
	}
	if os.Getuid() == 0 || os.Getgid() == 0 {
		result.Reason = "unsafe_controller_user"
		return
	}
	cfg, err := os.MkdirTemp("", "zet-docker-")
	if err != nil {
		result.Reason = "runner_error"
		return
	}
	defer os.RemoveAll(cfg)
	d := dockerClient{exe, r.settings.Host(), cfg}
	socket, err := os.Stat(strings.TrimPrefix(d.host, "unix://"))
	if err != nil || socket.Mode()&os.ModeSocket == 0 {
		result.Reason = "docker_unavailable"
		return
	}
	stat, ok := socket.Sys().(*syscall.Stat_t)
	if !ok {
		result.Reason = "docker_policy_unavailable"
		return
	}
	probeInfo, cancelInfo := context.WithTimeout(ctx, 15*time.Second)
	infoJSON, err := d.control(probeInfo, "info", "--format", "{{json .}}")
	cancelInfo()
	var info daemonInfo
	if err != nil || json.Unmarshal([]byte(infoJSON), &info) != nil {
		result.Reason = "docker_policy_unavailable"
		if ctx.Err() != nil {
			result.Reason = contextReason(ctx)
		}
		return
	}
	uid, gid, err := info.executionUser(os.Getuid(), os.Getgid(), stat.Uid)
	if err != nil {
		result.Reason = "docker_policy_unavailable"
		return
	}

	// Reject images with implicit anonymous mounts. Build images locally
	// from trusted packages; the runner never pulls or builds on demand.
	probe, stop := context.WithTimeout(ctx, 15*time.Second)
	volumes, err := d.control(probe, "image", "inspect", "--format", "{{json .Config.Volumes}}", p.Image)
	stop()
	if err != nil {
		if ctx.Err() != nil {
			result.Reason = contextReason(ctx)
		} else {
			result.Reason = "docker_or_image_unavailable"
		}
		return
	}
	var v map[string]any
	if json.Unmarshal([]byte(volumes), &v) != nil || len(v) != 0 {
		result.Reason = "unsupported_image"
		return
	}

	args := createArgs(p, s, dir, result.RunID, uid, gid, values)
	createCtx, cancelCreate := context.WithTimeout(ctx, 30*time.Second)
	cmd := d.command(createCtx, args...)
	cmd.Env = append(cmd.Env, envList(values)...)
	var created cappedBuffer
	cmd.Stdout = &created
	cmd.Stderr = io.Discard
	// The create request can succeed remotely just before a client timeout.
	// Treat cleanup as unconfirmed until the actual container is removed.
	result.Stopped = false
	err = cmd.Run()
	cancelCreate()
	id := strings.TrimSpace(created.buf.String())
	if err != nil || created.overflow || !containerID.MatchString(id) {
		result.Reason = "create_failed"
		if ctx.Err() != nil {
			result.Reason = contextReason(ctx)
		}
		result.Stopped = d.cleanupName(result.RunID)
		if !result.Stopped {
			result.Reason = "cleanup_unconfirmed"
		}
		return
	}
	defer func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, e := d.control(cleanCtx, "container", "rm", "--force", "--volumes", id)
		result.Stopped = e == nil
		if e != nil {
			result.Reason = "cleanup_unconfirmed"
		}
	}()
	attach := d.command(ctx, "container", "start", "--attach", "--interactive", id)
	attach.Stdin = strings.NewReader(s.Stdin)
	attach.Stdout = o.stdout
	attach.Stderr = o.stderr
	startErr := attach.Run()
	if ctx.Err() != nil {
		result.Reason = contextReason(ctx)
		// The deferred force removal stops the container, not merely the CLI.
		return
	}
	checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	stateJSON, err := d.control(checkCtx, "container", "inspect", "--format", "{{json .State}}", id)
	var state containerState
	if err != nil || json.Unmarshal([]byte(stateJSON), &state) != nil || state.Running ||
		(state.Status != "exited" && state.Status != "dead") {
		result.Reason = "runner_error"
		return
	}
	classify(result, ctx, state.ExitCode)
	if state.OOMKilled {
		result.Reason = "resource_limit"
	}
	if startErr != nil && state.ExitCode == 0 {
		result.Reason = "runner_error"
	}
}

// Only remove a container bearing this exact randomly generated attempt
// label. A failed lookup is not proof that a daemon has no such container.
func (d dockerClient) cleanupName(id string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	found, err := d.control(ctx, "container", "ls", "--all", "--quiet", "--no-trunc", "--filter", "label="+runLabel+"="+id)
	if err != nil {
		return false
	}
	if found == "" {
		// A timed-out create may still complete after this listing.
		return false
	}
	if !containerID.MatchString(found) {
		return false
	}
	name, err := d.control(ctx, "container", "inspect", "--format", "{{.Name}}", found)
	if err != nil || name != "/zet-"+id {
		return false
	}
	_, err = d.control(ctx, "container", "rm", "--force", "--volumes", found)
	return err == nil
}

// RecoverDocker removes only a named, uniquely labelled attempt on the
// same configured daemon. Absence alone cannot rule out a pending create.
func (r *Runner) RecoverDocker(id, host string) bool {
	parsed, err := uuid.Parse(id)
	if err != nil || parsed.String() != id || parsed.Version() != 4 || host != r.settings.Host() {
		return false
	}
	exe, err := exec.LookPath("docker")
	if err != nil {
		return false
	}
	cfg, err := os.MkdirTemp("", "zet-docker-recovery-")
	if err != nil {
		return false
	}
	defer os.RemoveAll(cfg)
	return (dockerClient{exe, host, cfg}).cleanupName(id)
}
