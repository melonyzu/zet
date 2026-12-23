package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestHostGuard(t *testing.T) {
	guard := hostGuard("http://127.0.0.1:8080", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	for _, entry := range []struct {
		host string
		want int
	}{{"127.0.0.1:8080", 204}, {"evil.example:8080", 403}, {"localhost:8080", 403}, {"127.0.0.1", 403}} {
		req := httptest.NewRequest("GET", "http://"+entry.host+"/", nil)
		w := httptest.NewRecorder()
		guard.ServeHTTP(w, req)
		if w.Code != entry.want {
			t.Fatalf("%s: %d", entry.host, w.Code)
		}
	}
}
func TestControllerLock(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	unlock, err := lockController(dir)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := lockController(dir); err == nil {
		second()
		unlock()
		t.Fatal("concurrent lock succeeded")
	}
	unlock()
	again, err := lockController(dir)
	if err != nil {
		t.Fatal(err)
	}
	again()
	if err = os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if again, err = lockController(dir); err == nil {
		again()
		t.Fatal("public data directory accepted")
	}
}
