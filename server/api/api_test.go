package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/digimago/alloy-canvas/server/core"
)

func TestAPI(t *testing.T) {
	p, err := core.NewProject("../../testdata")
	if err != nil {
		t.Fatal(err)
	}
	ui := fstest.MapFS{"index.html": {Data: []byte("<html>app</html>")}, "assets/a.js": {Data: []byte("x")}}
	srv := httptest.NewServer(Handler(wsFor(t, p), ui))
	defer srv.Close()

	cases := []struct {
		path string
		code int
	}{
		{"/api/project", 200},
		{"/api/open?path=loki-demo/scene-5-end/modules", 200},
		{"/api/open?path=../../README.md", 404}, // ".." is cleaned away: looked up inside the root
		{"/api/open?path=nope.alloy", 404},
		{"/api/open?path=alloy-examples/README.md", 400},
		{"/api/catalog", 200},
		{"/api/stdlib", 200},
		{"/api/relabel", 200},
		{"/assets/a.js", 200},
		{"/some/client/route", 200},
	}
	for _, c := range cases {
		res, err := http.Get(srv.URL + c.path)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != c.code {
			t.Errorf("%s: status %d, want %d", c.path, res.StatusCode, c.code)
		}
	}

	res, err := http.Get(srv.URL + "/api/open?path=edge")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var m core.Model
	if err := json.NewDecoder(res.Body).Decode(&m); err != nil {
		t.Fatal(err)
	}
	if len(m.Nodes) != 4 || len(m.Files) != 1 || m.Files[0].Text == "" {
		t.Errorf("model: %d nodes, %d files", len(m.Nodes), len(m.Files))
	}
}

// wsFor wraps a project in a workspace on the same folder.
func wsFor(t *testing.T, p *core.Project) *core.Workspace {
	t.Helper()
	ws, err := core.NewWorkspace(p.Root)
	if err != nil {
		t.Fatal(err)
	}
	ws.ReadOnly = p.ReadOnly
	return ws
}

func TestProjectsAPI(t *testing.T) {
	root := t.TempDir()
	for _, r := range []string{"one", "two"} {
		os.MkdirAll(filepath.Join(root, r, ".git"), 0o755)
		os.WriteFile(filepath.Join(root, r, r+".alloy"), []byte(""), 0o600)
	}
	ws, err := core.NewWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(Handler(ws, fstest.MapFS{}))
	defer srv.Close()

	var list struct{ Projects []core.ProjectInfo }
	res, _ := http.Get(srv.URL + "/api/projects")
	json.NewDecoder(res.Body).Decode(&list)
	res.Body.Close()
	if len(list.Projects) != 2 || list.Projects[1].ID != "two" {
		t.Fatalf("projects: %+v", list)
	}
	for path, code := range map[string]int{
		"/api/project":                         404, // which one?
		"/api/project?project=two":             200,
		"/api/project?project=three":           404,
		"/api/open?project=one&path=one.alloy": 200,
		"/api/open?project=one&path=two.alloy": 404, // each project sees only its own files
	} {
		res, _ := http.Get(srv.URL + path)
		res.Body.Close()
		if res.StatusCode != code {
			t.Errorf("%s: %d, want %d", path, res.StatusCode, code)
		}
	}
	res, out := post(t, "POST", srv.URL+"/api/create?project=two", map[string]any{"path": "sub/new", "kind": "file"})
	if res.StatusCode != 200 || string(out["path"]) != `"sub/new.alloy"` {
		t.Fatalf("create: %d %v", res.StatusCode, out)
	}
	if _, err := os.Stat(filepath.Join(root, "two", "sub", "new.alloy")); err != nil {
		t.Error(err)
	}
	if res, _ := post(t, "POST", srv.URL+"/api/create?project=two", map[string]any{"path": "sub/new", "kind": "file"}); res.StatusCode != 409 {
		t.Errorf("create again: %d", res.StatusCode)
	}
}
