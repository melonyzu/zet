package workspace

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestApprovedPublicGitRemote(t *testing.T) {
	remote := os.Getenv("ZET_TEST_REMOTE")
	if remote == "" {
		t.Skip("set ZET_TEST_REMOTE to an authorized public HTTPS Git URL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	m, _ := setupManager(t, nil)
	m.cfg.RemoteGitURLs = []string{remote}
	s, err := m.Create(ctx, CreateRequest{Name: "Public repository", Kind: "git", Location: remote})
	if err != nil {
		t.Fatal(err)
	}
	branches, err := m.Branches(ctx, s.ID)
	if err != nil || len(branches) == 0 {
		t.Fatalf("%+v %v", branches, err)
	}
	if _, err := m.Prepare(ctx, s.ID, PrepareRequest{Branch: branches[0].Name}); err != nil {
		t.Fatal(err)
	}
	if err := m.Fetch(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
}
