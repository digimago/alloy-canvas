package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/digimago/alloy-canvas/server/core"
)

// Other sites must get nothing: not by pointing their own name at
// 127.0.0.1 (DNS rebinding), nor by posting from their pages.
func TestGuard(t *testing.T) {
	p, err := core.NewProject("../../testdata")
	if err != nil {
		t.Fatal(err)
	}
	p.ReadOnly = true
	ui := fstest.MapFS{"index.html": {Data: []byte("<html>app</html>")}}
	srv := httptest.NewServer(Handler(wsFor(t, p), ui, "canvas.internal"))
	defer srv.Close()

	do := func(method, host, origin, site string) int {
		t.Helper()
		var body *strings.Reader
		if method == "POST" {
			body = strings.NewReader(`{"pattern":"a","mode":"first","lines":["a"]}`)
		} else {
			body = strings.NewReader("")
		}
		req, _ := http.NewRequest(method, srv.URL+map[string]string{"GET": "/api/project", "POST": "/api/regex"}[method], body)
		req.Header.Set("Content-Type", "application/json")
		if host != "" {
			req.Host = host
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode == 200 && res.Header.Get("Content-Security-Policy") == "" {
			t.Errorf("%s %s: no Content-Security-Policy", method, host)
		}
		return res.StatusCode
	}
	cases := []struct {
		name                       string
		method, host, origin, site string
		want                       int
	}{
		{"own address", "GET", "", "", "", 200},
		{"localhost", "GET", "localhost:8080", "", "", 200},
		{"ipv6", "GET", "[::1]:8080", "", "", 200},
		{"extra host", "GET", "Canvas.Internal:8080", "", "", 200},
		{"rebound name", "GET", "attacker.example:8080", "", "", http.StatusMisdirectedRequest},
		{"rebound post", "POST", "attacker.example:8080", "http://attacker.example:8080", "same-origin", http.StatusMisdirectedRequest},
		{"same-origin post", "POST", "127.0.0.1:8080", "http://127.0.0.1:8080", "same-origin", 200},
		{"cross-site post", "POST", "127.0.0.1:8080", "http://evil.example", "cross-site", http.StatusForbidden},
		{"cross-site post, old browser", "POST", "127.0.0.1:8080", "http://evil.example", "", http.StatusForbidden},
		{"no browser headers (curl)", "POST", "", "", "", 200},
	}
	for _, c := range cases {
		if got := do(c.method, c.host, c.origin, c.site); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
}
