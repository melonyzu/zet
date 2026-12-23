// Package agent translates a configured CLI profile into an argv and stdin
// specification. It neither executes commands nor stores credentials.
package agent

import (
	"errors"
	"fmt"
	"strings"
)

type Provider struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Command     string   `json:"command,omitempty"`
	Model       bool     `json:"model_selection"`
	Credentials []string `json:"credential_variables,omitempty"`
	Docs        string   `json:"docs"`
}

var providers = []Provider{
	{"codex", "OpenAI Codex", "codex", true, []string{"CODEX_API_KEY", "OPENAI_API_KEY"}, "https://developers.openai.com/codex/noninteractive"},
	{"claude", "Claude Code", "claude", true, []string{"ANTHROPIC_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN"}, "https://code.claude.com/docs/en/headless"},
	{"gemini", "Gemini CLI", "gemini", true, []string{"GEMINI_API_KEY", "GOOGLE_API_KEY"}, "https://geminicli.com/docs/cli/headless/"},
	{"opencode", "OpenCode", "opencode", true, nil, "https://opencode.ai/docs/cli/"},
	{"aider", "Aider", "aider", true, nil, "https://aider.chat/docs/scripting.html"},
	{"copilot", "GitHub Copilot CLI", "copilot", true, []string{"COPILOT_GITHUB_TOKEN", "GH_TOKEN", "GITHUB_TOKEN"}, "https://docs.github.com/en/copilot/reference/copilot-cli-reference/cli-programmatic-reference"},
	{"qwen", "Qwen Code", "qwen", true, nil, "https://qwenlm.github.io/qwen-code-docs/en/users/features/headless/"},
	{"amp", "Amp", "amp", false, []string{"AMP_API_KEY"}, "https://ampcode.com/docs/cli/execute-mode"},
	{"kiro", "Kiro CLI", "kiro-cli", false, []string{"KIRO_API_KEY"}, "https://kiro.dev/docs/cli/headless/"},
	{"grok", "Grok CLI", "grok", true, []string{"XAI_API_KEY"}, "https://docs.grok.com/build/cli/headless-scripting"},
	{"droid", "Factory Droid", "droid", true, []string{"FACTORY_API_KEY"}, "https://docs.factory.com/droid-exec/overview"},
	{"kimi", "Kimi Code CLI", "kimi", true, nil, "https://www.kimi.com/code/docs/en/kimi-code-cli/reference/kimi-command"},
	{"cline", "Cline CLI", "cline", false, nil, "https://github.com/cline/cline/blob/main/docs/usage/cli-overview.mdx"},
	{"goose", "Goose", "goose", true, nil, "https://goose-docs.ai/docs/guides/running-tasks/"},
	{"custom", "Custom CLI", "", true, nil, ""},
}

func Catalog() []Provider {
	out := append([]Provider(nil), providers...)
	for i := range out {
		out[i].Credentials = append([]string(nil), out[i].Credentials...)
	}
	return out
}

func Lookup(id string) (Provider, bool) {
	for _, p := range Catalog() {
		if p.ID == id {
			return p, true
		}
	}
	return Provider{}, false
}

type Spec struct {
	Executable string
	Args       []string
	Stdin      string
	Env        map[string]string // Fixed non-secret provider settings.
}

const MaxPrompt = 16 << 10

var ErrPrompt = errors.New("prompt must be nonempty, at most 16 KiB, and contain no NUL")

// Adapter is intentionally small: stdio and lifecycle belong to the runner.
type Adapter interface {
	Build(Profile, string) (Spec, error)
}

type adapter struct{ provider Provider }

func AdapterFor(id string) (Adapter, error) {
	p, ok := Lookup(id)
	if !ok {
		return nil, fmt.Errorf("unknown provider %q", id)
	}
	return adapter{p}, nil
}

func Build(p Profile, prompt string) (Spec, error) {
	a, err := AdapterFor(p.Provider)
	if err != nil {
		return Spec{}, err
	}
	return a.Build(p, prompt)
}

func (a adapter) Build(p Profile, prompt string) (Spec, error) {
	if err := p.Validate(); err != nil {
		return Spec{}, err
	}
	if len(prompt) > MaxPrompt || strings.TrimSpace(prompt) == "" || strings.ContainsRune(prompt, 0) {
		return Spec{}, ErrPrompt
	}
	// Prompt strings passed in argv are kept single arguments, never shell
	// syntax. Prefix a leading dash to avoid CLI option reinterpretation.
	argPrompt := prompt
	if strings.HasPrefix(argPrompt, "-") {
		argPrompt = " " + argPrompt
	}
	s := Spec{Executable: a.provider.Command, Env: map[string]string{}}
	if p.Executable != "" {
		s.Executable = p.Executable
	}
	model := func(args []string) []string {
		if p.Model != "" {
			return append(args, "--model", p.Model)
		}
		return args
	}
	switch a.provider.ID {
	case "codex":
		s.Args = append(model([]string{"-a", "never", "exec", "--sandbox", "workspace-write", "--skip-git-repo-check", "--json"}), "-")
		s.Stdin = prompt
	case "claude":
		s.Args = model([]string{"-p", "--output-format", "stream-json", "--verbose", "--permission-mode", "acceptEdits"})
		s.Stdin = prompt
	case "gemini":
		s.Args = append(model([]string{"--approval-mode", "auto_edit", "--output-format", "stream-json"}), "-p", argPrompt)
	case "opencode":
		// OpenCode's programmatic run accepts a positional prompt and model.
		s.Args = append(model([]string{"run", "--standalone"}), argPrompt)
	case "aider":
		s.Args = append(model([]string{"--yes-always", "--no-git", "--no-auto-commits", "--no-auto-lint", "--no-auto-test", "--no-analytics"}), "--message", argPrompt)
	case "copilot":
		s.Args = append(model([]string{"--assisted-approval"}), "-p", argPrompt)
		s.Env["COPILOT_AUTO_UPDATE"] = "false"
	case "qwen":
		s.Args = append(model([]string{"--approval-mode", "auto-edit", "--output-format", "stream-json"}), "-p", argPrompt)
	case "amp":
		s.Args = []string{"-x"}
		s.Stdin = prompt
	case "kiro":
		s.Args = []string{"chat", "--v3", "--no-interactive"}
		s.Stdin = prompt
	case "grok":
		s.Args = append(model([]string{"--no-auto-update", "--output-format", "streaming-json"}), "-p", argPrompt)
	case "droid":
		s.Args = append(model([]string{"exec", "--auto", "low", "--output-format", "stream-json"}), argPrompt)
	case "kimi":
		s.Args = append(model([]string{}), "-p", argPrompt)
	case "cline":
		s.Args = []string{"--json", argPrompt}
	case "goose":
		s.Args = []string{"run", "-t", argPrompt}
		if p.Model != "" {
			s.Env["GOOSE_MODEL"] = p.Model
		}
	case "custom":
		for _, v := range p.Args {
			switch v {
			case "{prompt}":
				s.Args = append(s.Args, argPrompt)
			case "{model}":
				s.Args = append(s.Args, p.Model)
			default:
				s.Args = append(s.Args, v)
			}
		}
		if p.PromptMode == "stdin" {
			s.Stdin = prompt
		}
	default:
		return Spec{}, errors.New("adapter unavailable")
	}
	return s, nil
}
