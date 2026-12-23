package agent

import (
	"slices"
	"strings"
	"testing"
)

func profile(id string) Profile {
	return Profile{ID: id, Name: id, Provider: id, Image: "sha256:" + strings.Repeat("a", 64)}
}

func TestCatalogBuildsRealCommands(t *testing.T) {
	expected := map[string]string{
		"codex": "codex", "claude": "claude", "gemini": "gemini", "opencode": "opencode", "aider": "aider",
		"copilot": "copilot", "qwen": "qwen", "amp": "amp", "kiro": "kiro-cli", "grok": "grok",
		"droid": "droid", "kimi": "kimi", "cline": "cline", "goose": "goose",
	}
	for _, provider := range Catalog() {
		if provider.ID == "custom" {
			continue
		}
		t.Run(provider.ID, func(t *testing.T) {
			p := profile(provider.ID)
			if provider.Model {
				p.Model = "test-model"
			}
			prompt := "Review files; $(touch /tmp/no)\nthen edit."
			s, err := Build(p, prompt)
			if err != nil {
				t.Fatal(err)
			}
			if s.Executable != expected[provider.ID] || provider.Docs == "" {
				t.Fatalf("unexpected provider %+v", s)
			}
			if s.Stdin != prompt && !slices.Contains(s.Args, prompt) {
				t.Fatal("prompt was not delivered as a single argument or stdin")
			}
			if provider.Model && !slices.Contains(s.Args, p.Model) && s.Env["GOOSE_MODEL"] != p.Model {
				t.Fatal("model not selected")
			}
			if provider.ID == "codex" && !slices.Contains(s.Args, "--skip-git-repo-check") {
				t.Fatal("Codex must support plain folders")
			}
			if provider.ID == "aider" && !slices.Contains(s.Args, "--no-git") {
				t.Fatal("Aider must not initialize Git")
			}
			if provider.ID == "opencode" && !slices.Contains(s.Args, "--standalone") {
				t.Fatal("OpenCode must use an independent backend")
			}
		})
	}
	if len(Catalog()) != len(expected)+1 {
		t.Fatal("catalog mismatch")
	}
}

func TestCustomAndValidation(t *testing.T) {
	p := profile("custom")
	p.Executable = "my-cli"
	p.Args = []string{"run", "--model", "{model}", "--prompt", "{prompt}"}
	p.PromptMode = "arg"
	p.Model = "local-model"
	spec, err := Build(p, "--dangerous-option")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(spec.Args, " --dangerous-option") || spec.Stdin != "" {
		t.Fatalf("%+v", spec)
	}
	for _, bad := range []Profile{
		{ID: "bad", Provider: "custom", Name: "bad", Execution: "local", Executable: "bash", PromptMode: "stdin"},
		{ID: "bad", Provider: "codex", Name: "bad", Image: "latest"},
		{ID: "bad", Provider: "amp", Name: "bad", Image: p.Image, Model: "not-supported"},
		{ID: "bad", Provider: "codex", Name: "bad", Image: p.Image, Credentials: map[string]string{"PATH": "SECRET"}},
		{ID: "bad", Provider: "codex", Name: "bad", Image: p.Image, Args: []string{"--danger"}},
		{ID: "bad", Provider: "custom", Name: "bad", Image: p.Image, Executable: "tool", PromptMode: "arg", Args: []string{"prefix{prompt}"}},
		{ID: "bad", Provider: "custom", Name: "bad", Image: p.Image, Executable: "tool", PromptMode: "arg", Args: []string{"{prompt}", "{prompt}"}},
	} {
		if err := bad.Validate(); err == nil {
			t.Fatalf("invalid profile accepted: %+v", bad)
		}
	}
	p = profile("codex")
	p.Execution = "local"
	p.Image = ""
	if err := (Settings{Profiles: []Profile{p}}).Validate(); err == nil {
		t.Fatal("host execution allowed by default")
	}
	p = profile("codex")
	p.Network = "bridge"
	if err := (Settings{Profiles: []Profile{p}}).Validate(); err == nil {
		t.Fatal("egress allowed by default")
	}
	if err := (Settings{DockerHost: "tcp://example.org:2375"}).Validate(); err == nil {
		t.Fatal("remote daemon allowed")
	}
	if _, err := Build(p, strings.Repeat("x", MaxPrompt+1)); err != ErrPrompt {
		t.Fatalf("unexpected error %v", err)
	}
}
