package agent

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type Profile struct {
	TestOnly    bool              `json:"test_only,omitempty"`
	ID          string            `json:"id"`
	Provider    string            `json:"provider"`
	Name        string            `json:"name"`
	Execution   string            `json:"execution,omitempty"`
	Executable  string            `json:"executable,omitempty"`
	Image       string            `json:"image,omitempty"`
	Model       string            `json:"model,omitempty"`
	Args        []string          `json:"args,omitempty"`
	PromptMode  string            `json:"prompt_mode,omitempty"`
	Credentials map[string]string `json:"credentials,omitempty"` // container name -> host variable name
	HostHome    bool              `json:"use_host_home,omitempty"`
	Network     string            `json:"network,omitempty"`
	Timeout     string            `json:"timeout,omitempty"`
	CPUs        int               `json:"cpus,omitempty"`
	MemoryMiB   int               `json:"memory_mib,omitempty"`
	PIDs        int               `json:"pids,omitempty"`
}

type Settings struct {
	Profiles             []Profile `json:"profiles,omitempty"`
	AllowTrustedLocal    bool      `json:"allow_trusted_local,omitempty"`
	AllowContainerEgress bool      `json:"allow_container_egress,omitempty"`
	DockerHost           string    `json:"docker_host,omitempty"`
	MaxConcurrent        int       `json:"max_concurrent,omitempty"`
}

var (
	idRE    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	exeRE   = regexp.MustCompile(`^[a-zA-Z0-9_./+:-]+$`)
	imageRE = regexp.MustCompile(`^(sha256:[a-f0-9]{64}|[a-z0-9][a-z0-9./:_-]*@sha256:[a-f0-9]{64})$`)
	envRE   = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)
)

func safeText(s string, limit int) bool {
	if len(s) > limit || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func validExecutable(s string) bool {
	return len(s) <= 512 && exeRE.MatchString(s) && !strings.HasPrefix(s, "-") &&
		(filepath.IsAbs(s) && filepath.Clean(s) == s || !strings.Contains(s, "/"))
}

func (p Profile) Mode() string {
	if p.Execution == "" {
		return "docker"
	}
	return p.Execution
}

func (p Profile) Duration() time.Duration {
	if p.Timeout == "" {
		return 30 * time.Minute
	}
	d, _ := time.ParseDuration(p.Timeout)
	return d
}
func (p Profile) Limits() (cpus, memory, pids int) {
	cpus, memory, pids = p.CPUs, p.MemoryMiB, p.PIDs
	if cpus == 0 {
		cpus = 2
	}
	if memory == 0 {
		memory = 2048
	}
	if pids == 0 {
		pids = 256
	}
	return
}

func (p Profile) Validate() error {
	provider, ok := Lookup(p.Provider)
	if !ok || !idRE.MatchString(p.ID) || strings.TrimSpace(p.Name) == "" || !safeText(p.Name, 100) {
		return errors.New("invalid profile id, name or provider")
	}
	if !safeText(p.Model, 200) || strings.HasPrefix(p.Model, "-") || (p.Model != "" && !provider.Model) {
		return errors.New("invalid or unsupported model")
	}
	if p.Executable != "" && !validExecutable(p.Executable) {
		return errors.New("invalid executable (use a command name or absolute path)")
	}
	switch p.Mode() {
	case "docker":
		if !imageRE.MatchString(p.Image) || p.HostHome || (p.Network != "" && p.Network != "none" && p.Network != "bridge") {
			return errors.New("Docker needs a pinned image, no host home, and network none or bridge")
		}
	case "local":
		if p.Image != "" || p.Network != "" || p.CPUs != 0 || p.MemoryMiB != 0 || p.PIDs != 0 {
			return errors.New("trusted local mode has no Docker image, network or resource controls")
		}
	default:
		return errors.New("execution must be docker or local")
	}
	d := p.Duration()
	cpu, mem, pids := p.Limits()
	if d < time.Second || d > 4*time.Hour || cpu < 1 || cpu > 16 ||
		mem < 128 || mem > 32768 || pids < 16 || pids > 2048 {
		return errors.New("profile timeout or resource limits out of bounds")
	}
	if len(p.Credentials) > 12 {
		return errors.New("at most 12 credential environment mappings")
	}
	for key, val := range p.Credentials {
		// Only credential-like names may be passed in; never loader, PATH,
		// shell, Docker, Git configuration or provider endpoint variables.
		if !credentialName(key) || !envRE.MatchString(val) {
			return errors.New("invalid credential environment mapping")
		}
		if len(provider.Credentials) != 0 {
			allowed := false
			for _, name := range provider.Credentials {
				allowed = allowed || key == name
			}
			if !allowed {
				return errors.New("credential variable not supported by provider")
			}
		}
	}
	if p.TestOnly && (p.Provider != "custom" || p.PromptMode != "stdin" || p.Model != "" || len(p.Credentials) != 0 || p.HostHome || p.Network == "bridge") {
		return errors.New("test profiles must use custom fixed argv, stdin, no model, credentials, host home or bridge network")
	}
	if p.Provider != "custom" {
		if len(p.Args) != 0 || p.PromptMode != "" {
			return errors.New("custom argv and prompt_mode require custom provider")
		}
		return nil
	}
	if p.Executable == "" || len(p.Args) > 64 {
		return errors.New("custom provider needs an executable and at most 64 arguments")
	}
	prompts, models := 0, 0
	for _, arg := range p.Args {
		if !safeText(arg, 2048) {
			return errors.New("invalid custom argument")
		}
		switch arg {
		case "{prompt}":
			prompts++
		case "{model}":
			models++
		default:
			if strings.Contains(arg, "{prompt}") || strings.Contains(arg, "{model}") {
				return errors.New("placeholders must be entire arguments")
			}
		}
	}
	if (p.PromptMode != "stdin" || prompts != 0) && (p.PromptMode != "arg" || prompts != 1) {
		return errors.New("custom requires stdin mode or exactly one {prompt} argument")
	}
	if models > 1 || (models == 1) != (p.Model != "") {
		return errors.New("custom model requires exactly one {model} argument")
	}
	// Do not substitute prompts into a command interpreter. A trusted custom
	// binary can still interpret its input; review the program separately.
	base := strings.ToLower(filepath.Base(p.Executable))
	switch base {
	case "sh", "bash", "zsh", "dash", "fish", "cmd", "cmd.exe", "powershell", "pwsh", "env":
		return errors.New("custom shell interpreters are not supported")
	}
	return nil
}

func credentialName(s string) bool {
	if !envRE.MatchString(s) {
		return false
	}
	for _, suffix := range []string{"_API_KEY", "_TOKEN", "_ACCESS_KEY", "_SECRET_KEY"} {
		if strings.HasSuffix(s, suffix) {
			return true
		}
	}
	return false
}

func (s Settings) Concurrency() int {
	if s.MaxConcurrent == 0 {
		return 2
	}
	return s.MaxConcurrent
}
func (s Settings) Host() string {
	if s.DockerHost == "" {
		return "unix:///var/run/docker.sock"
	}
	return s.DockerHost
}

func (s Settings) Validate() error {
	if len(s.Profiles) > 48 || s.Concurrency() < 1 || s.Concurrency() > 16 {
		return errors.New("invalid agent profile count or concurrency")
	}
	host := s.Host()
	path := strings.TrimPrefix(host, "unix://")
	if !strings.HasPrefix(host, "unix://") || !filepath.IsAbs(path) || filepath.Clean(path) != path || !safeText(path, 512) {
		return errors.New("docker_host must be an absolute local Unix socket URI")
	}
	seen := map[string]bool{}
	for _, p := range s.Profiles {
		if err := p.Validate(); err != nil {
			return fmt.Errorf("agent profile %q: %w", p.ID, err)
		}
		if seen[p.ID] {
			return errors.New("duplicate agent profile")
		}
		seen[p.ID] = true
		if p.Mode() == "local" && !s.AllowTrustedLocal {
			return errors.New("local execution requires allow_trusted_local")
		}
		if p.Network == "bridge" && !s.AllowContainerEgress {
			return errors.New("bridge egress requires allow_container_egress")
		}
	}
	return nil
}
func (s Settings) Find(id string) (Profile, bool) {
	for _, p := range s.Profiles {
		if p.ID == id {
			return p, true
		}
	}
	return Profile{}, false
}
