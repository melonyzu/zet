package config

import "testing"

func TestGitURLPolicy(t *testing.T) {
	if err := ValidateGitURL("https://github.com/example/repo.git"); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"http://github.com/a/b.git", "ssh://github.com/a/b", "file:///tmp/repo", "ext::sh -c echo", "https://user:pass@github.com/a/b", "https://127.0.0.1/a", "https://github.com:443/a", "https://github.com/a/../b", "https://github.com/a?token=secret", "https://github.com/a#x", "https://github.com/%2e%2e/a"} {
		if ValidateGitURL(raw) == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
}
