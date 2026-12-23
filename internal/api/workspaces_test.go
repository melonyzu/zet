package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"zet/internal/store"
)

func TestWorkspaceHTTP(t *testing.T) {
	s, _ := testServer(t, true)
	path := "/api/v1/sources"
	requireStatus(t, request(s, http.MethodGet, path, "", "", ""), 401)
	cookie, session := doLogin(t, s)
	csrf := session.CSRFToken
	req := `{"name":"Scratch","kind":"blank"}`
	requireStatus(t, request(s, http.MethodPost, path, req, origin, "", cookie), 403)
	requireStatus(t, request(s, http.MethodPost, path, `{"name":"Private","kind":"folder","location":"/etc"}`, origin, csrf, cookie), 403)
	w := request(s, http.MethodPost, path, req, origin, csrf, cookie)
	requireStatus(t, w, 201)
	var source struct {
		Data store.Source `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &source); err != nil || source.Data.ID == "" {
		t.Fatalf("%v %s", err, w.Body)
	}
	id := source.Data.ID
	requireStatus(t, request(s, http.MethodGet, path, "", "", "", cookie), 200)
	requireStatus(t, request(s, http.MethodGet, path+"/"+id+"/branches", "", "", "", cookie), 400)
	w = request(s, http.MethodPost, path+"/"+id+"/workspaces", "{}", origin, csrf, cookie)
	requireStatus(t, w, 201)
	var prepared struct {
		Data store.Workspace `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &prepared); err != nil || prepared.Data.ID == "" {
		t.Fatalf("%v %s", err, w.Body)
	}
	workID := prepared.Data.ID
	tree, err := s.workspaces.Path(t.Context(), workID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tree, "hello.txt"), []byte("hello\n"), 0600); err != nil {
		t.Fatal(err)
	}
	runPath := "/api/v1/workspaces/" + workID
	for _, suffix := range []string{"", "/changes", "/files", "/file?path=hello.txt", "/diff?path=hello.txt"} {
		requireStatus(t, request(s, http.MethodGet, runPath+suffix, "", "", "", cookie), 200)
	}
	requireStatus(t, request(s, http.MethodGet, runPath+"/file?path=../../zet.db", "", "", "", cookie), 422)
	requireStatus(t, request(s, http.MethodPost, runPath+"/cleanup", `{"confirm":false}`, origin, csrf, cookie), 400)
	requireStatus(t, request(s, http.MethodPost, runPath+"/cleanup", `{"confirm":true}`, origin, csrf, cookie), 200)
	requireStatus(t, request(s, http.MethodGet, runPath+"/changes", "", "", "", cookie), 409)
	requireStatus(t, request(s, http.MethodGet, runPath, "", "", "", cookie), 200)
}
