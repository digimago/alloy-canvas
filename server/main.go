// Command alloy-canvas serves the editor for one project directory.
package main

import (
	"flag"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/digimago/alloy-canvas/catalog"
	"github.com/digimago/alloy-canvas/server/api"
	"github.com/digimago/alloy-canvas/server/core"
	"github.com/digimago/alloy-canvas/server/ui"
)

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// healthcheck asks the local server for /healthz; the image has no curl.
func healthcheck(addr string) int {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return 1
	}
	c := http.Client{Timeout: 2 * time.Second}
	res, err := c.Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil {
		return 1
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

func main() {
	root := flag.String("root", env("ALLOY_CANVAS_ROOT", "."), "folder with .alloy files, or with git repositories that hold them (each is a project)")
	addr := flag.String("addr", env("ALLOY_CANVAS_ADDR", "127.0.0.1:8080"), "listen address")
	name := flag.String("name", env("ALLOY_CANVAS_NAME", ""), "project name shown in the UI (default: the root directory name)")
	readonly := flag.Bool("readonly", os.Getenv("ALLOY_CANVAS_READONLY") == "true", "never write to the project")
	home, _ := os.UserHomeDir()
	defLayouts := ""
	if home != "" {
		defLayouts = filepath.Join(home, ".alloy-canvas", "layouts")
	}
	layouts := flag.String("layouts", env("ALLOY_CANVAS_LAYOUTS", defLayouts), "folder for canvas positions, kept out of the repositories (empty: next to the .alloy files)")
	alloy := flag.String("alloy", env("ALLOY_CANVAS_ALLOY", "alloy"), "alloy binary for validation")
	hosts := flag.String("hosts", env("ALLOY_CANVAS_HOSTS", ""), "extra host names the editor answers on, comma-separated (always: localhost, 127.0.0.1, ::1)")
	health := flag.Bool("healthcheck", false, "check that a running server answers, then exit (for Docker)")
	flag.Parse()

	if *health {
		os.Exit(healthcheck(*addr))
	}

	ws, err := core.NewWorkspace(*root)
	if err != nil {
		slog.Error("open workspace", "err", err)
		os.Exit(1)
	}
	if *name != "" {
		ws.Name = *name
	}
	ws.Alloy = *alloy
	ws.ReadOnly = *readonly
	ws.LayoutDir = *layouts
	projects, err := ws.Projects()
	if err != nil {
		slog.Error("list projects", "err", err)
		os.Exit(1)
	}
	slog.Info("alloy-canvas", "root", ws.Root, "projects", len(projects), "layouts", ws.LayoutDir, "addr", *addr, "alloy", catalog.AlloyVersion, "readonly", ws.ReadOnly)
	srv := &http.Server{
		Addr:              *addr,
		Handler:           api.Handler(ws, ui.FS(), strings.Split(*hosts, ",")...),
		ReadHeaderTimeout: 10 * time.Second,
	}
	if err := srv.ListenAndServe(); err != nil {
		slog.Error("serve", "err", err)
		os.Exit(1)
	}
}
