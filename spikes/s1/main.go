// Spike S1: parse and print every corpus file with alloy/syntax and compare
// the result with `alloy fmt` output for the same file.
package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/grafana/alloy/syntax/parser"
	"github.com/grafana/alloy/syntax/printer"
)

func main() {
	root := "../testdata"
	if len(os.Args) > 1 {
		root = os.Args[1]
	}
	var pass, fail, skip int
	_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(path, ".alloy") {
			return err
		}
		src, _ := os.ReadFile(path)
		want, fmtErr := exec.Command("alloy", "fmt", path).Output()

		f, perr := parser.ParseFile(path, src)
		if perr != nil {
			if fmtErr != nil {
				skip++
				fmt.Printf("SKIP %s (both parser and alloy fmt reject it)\n", path)
			} else {
				fail++
				fmt.Printf("FAIL %s: parse error but alloy fmt accepts: %v\n", path, perr)
			}
			return nil
		}
		var got bytes.Buffer
		if err := printer.Fprint(&got, f); err != nil {
			fail++
			fmt.Printf("FAIL %s: print: %v\n", path, err)
			return nil
		}
		// alloy fmt ends output with a newline; the printer may not.
		g := strings.TrimRight(got.String(), "\n") + "\n"
		w := strings.TrimRight(string(want), "\n") + "\n"
		if g != w {
			fail++
			fmt.Printf("FAIL %s: differs from alloy fmt\n", path)
			showDiff(w, g)
			return nil
		}
		pass++
		changed := ""
		if g != string(src) {
			changed = " (source itself was not fmt-clean)"
		}
		fmt.Printf("PASS %s%s\n", path, changed)
		return nil
	})
	fmt.Printf("\npass=%d fail=%d skip=%d\n", pass, fail, skip)
	if fail > 0 {
		os.Exit(1)
	}
}

func showDiff(want, got string) {
	wl, gl := strings.Split(want, "\n"), strings.Split(got, "\n")
	for i := 0; i < len(wl) || i < len(gl); i++ {
		var a, b string
		if i < len(wl) {
			a = wl[i]
		}
		if i < len(gl) {
			b = gl[i]
		}
		if a != b {
			fmt.Printf("  line %d\n    fmt:     %q\n    printer: %q\n", i+1, a, b)
			return
		}
	}
}
