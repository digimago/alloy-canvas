package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/digimago/alloy-canvas/server/core"
)

func post(t *testing.T, method, url string, body any) (*http.Response, map[string]json.RawMessage) {
	t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, url, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]json.RawMessage
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res, out
}

func TestEditFlow(t *testing.T) {
	dir := t.TempDir()
	src := "loki.write \"default\" {\n\tendpoint {\n\t\turl = \"http://loki\"\n\t}\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "a.alloy"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := core.NewProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	ws := wsFor(t, p)
	srv := httptest.NewServer(Handler(ws, fstest.MapFS{}))
	defer srv.Close()
	hash := core.Hash([]byte(src))

	// Add a component.
	res, out := post(t, "POST", srv.URL+"/api/apply", map[string]any{
		"open": "a.alloy",
		"ops":  []core.Op{{Op: "addBlock", File: "a.alloy", Component: "loki.relabel"}},
		"base": map[string]string{"a.alloy": hash},
	})
	if res.StatusCode != 200 {
		t.Fatalf("apply: %d %s", res.StatusCode, out["error"])
	}
	var changes []core.Change
	_ = json.Unmarshal(out["changes"], &changes)
	if len(changes) != 1 || changes[0].Before != src || !strings.Contains(changes[0].After, `loki.relabel "default"`) {
		t.Fatalf("changes: %+v", changes)
	}
	disk, _ := os.ReadFile(filepath.Join(dir, "a.alloy"))
	if string(disk) != changes[0].After {
		t.Fatal("file on disk differs from the reported change")
	}
	if st, _ := os.Stat(filepath.Join(dir, "a.alloy")); st.Mode().Perm() != 0o600 {
		t.Errorf("file mode changed to %v", st.Mode().Perm())
	}

	// The same base again is a conflict now.
	res, _ = post(t, "POST", srv.URL+"/api/apply", map[string]any{
		"open": "a.alloy",
		"ops":  []core.Op{{Op: "addBlock", File: "a.alloy", Component: "loki.relabel"}},
		"base": map[string]string{"a.alloy": hash},
	})
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("stale base: %d, want 409", res.StatusCode)
	}

	// Undo by writing the old text back.
	res, _ = post(t, "PUT", srv.URL+"/api/files", map[string]any{
		"open":  "a.alloy",
		"files": []core.FileWrite{{Path: "a.alloy", Text: src, Base: core.Hash(disk)}},
	})
	if res.StatusCode != 200 {
		t.Fatalf("write: %d", res.StatusCode)
	}
	if disk, _ = os.ReadFile(filepath.Join(dir, "a.alloy")); string(disk) != src {
		t.Fatal("undo did not restore the file")
	}

	// Bad op: 400, file untouched.
	res, _ = post(t, "POST", srv.URL+"/api/apply", map[string]any{
		"open": "a.alloy",
		"ops":  []core.Op{{Op: "setAttr", Node: "file:a.alloy/loki.write.default", Name: "x", Value: `"open`}},
		"base": map[string]string{"a.alloy": core.Hash([]byte(src))},
	})
	if res.StatusCode != 400 {
		t.Fatalf("bad op: %d", res.StatusCode)
	}

	// Writes outside .alloy files are refused.
	res, _ = post(t, "PUT", srv.URL+"/api/files", map[string]any{"open": "a.alloy", "files": []core.FileWrite{{Path: "x.sh", Text: "x"}}})
	if res.StatusCode != 400 {
		t.Fatalf("non-alloy write: %d", res.StatusCode)
	}

	// Layout sidecar round trip.
	res, _ = post(t, "PUT", srv.URL+"/api/layout", map[string]any{"file": "a.alloy", "layout": core.Layout{Nodes: map[string]core.Pos{"file:a.alloy/loki.write.default": {X: 10, Y: 20}}}})
	if res.StatusCode != 204 {
		t.Fatalf("layout: %d", res.StatusCode)
	}
	m, _ := p.Open("a.alloy")
	if m.Layouts["a.alloy"].Nodes["file:a.alloy/loki.write.default"].X != 10 {
		t.Fatalf("layout not read back: %+v", m.Layouts)
	}

	// Read-only projects refuse writes.
	served, _ := ws.Project("")
	served.ReadOnly = true
	res, _ = post(t, "PUT", srv.URL+"/api/files", map[string]any{"open": "a.alloy", "files": []core.FileWrite{{Path: "a.alloy", Text: src, Base: core.Hash([]byte(src))}}})
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("read-only write: %d", res.StatusCode)
	}

	// Form posts (no JSON content type) are refused.
	r2, _ := http.Post(srv.URL+"/api/apply", "application/x-www-form-urlencoded", strings.NewReader("a=b"))
	if r2.StatusCode != 400 {
		t.Fatalf("form post: %d", r2.StatusCode)
	}
}
