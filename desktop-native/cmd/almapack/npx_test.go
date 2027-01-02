package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A packaged app brings npx: npm beside the Node it is packed with, without
// its manuals, a script that runs it on that Node, and no `npm` command.
func TestStageNpx(t *testing.T) {
	dist := t.TempDir()
	node := filepath.Join(dist, "bin", "node")
	npm := filepath.Join(dist, "lib", "node_modules", "npm")
	for _, f := range []string{"bin/npx-cli.js", "docs/a.html", "man/man1/npx.1", "README.md", "LICENSE", "node_modules/x/index.js", "node_modules/x/index.d.ts", "node_modules/x/license.md"} {
		p := filepath.Join(npm, filepath.FromSlash(f))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("x"), 0o644)
	}
	for goos, names := range map[string][]string{"darwin": {"npx"}, "linux": {"npx"}, "windows": {"npx.cmd", "node.cmd"}} {
		dir := filepath.Join(t.TempDir(), "runtime")
		if err := (&packer{goos: goos}).stageNpx(dir, node); err != nil {
			t.Fatal(goos, err)
		}
		have := func(rel string) bool { return exists(filepath.Join(dir, "own-npx", filepath.FromSlash(rel))) }
		for _, f := range append(names, "own-codex.mjs", "node_modules/npm/bin/npx-cli.js", "node_modules/npm/LICENSE", "node_modules/npm/node_modules/x/index.js", "node_modules/npm/node_modules/x/license.md") {
			if !have(f) {
				t.Errorf("%s: no %s", goos, f)
			}
		}
		for _, f := range []string{"npm", "npm.cmd", "node_modules/npm/docs", "node_modules/npm/man", "node_modules/npm/README.md", "node_modules/npm/node_modules/x/index.d.ts"} {
			if have(f) {
				t.Errorf("%s: %s is packed", goos, f)
			}
		}
		for _, n := range names {
			b, _ := os.ReadFile(filepath.Join(dir, "own-npx", n))
			if goos == "windows" && !strings.Contains(string(b), `"%dp0%..\alma-server.exe"`) {
				t.Errorf("%s runs %q", n, b)
			}
			if fi, _ := os.Stat(filepath.Join(dir, "own-npx", n)); runtime.GOOS != "windows" && fi.Mode()&0o111 == 0 {
				t.Errorf("%s can't be run", n)
			}
		}
	}
}

// The staged npx answers on a PATH that has nothing but the system's folders.
func TestStagedNpxRuns(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	if node, err = filepath.EvalSymlinks(node); err != nil || npmDir(node) == "" {
		t.Skip("no npm beside node")
	}
	srv := filepath.Join(t.TempDir(), "with a space")
	dir := filepath.Join(srv, "runtime")
	p := &packer{goos: runtime.GOOS}
	name, script := "node", "npx"
	if p.goos == "windows" {
		name, script = z1ServerName+".exe", "npx.cmd"
	}
	if err := copyFile(node, filepath.Join(dir, name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := p.stageNpx(dir, node); err != nil {
		t.Fatal(err)
	}
	c := exec.Command(filepath.Join(dir, "own-npx", script), "--version")
	c.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir()}
	if p.goos == "windows" {
		c.Env = append(os.Environ(), `PATH=C:\Windows\System32`)
	}
	out, err := c.CombinedOutput()
	if err != nil || !strings.Contains(string(out), ".") {
		t.Fatalf("npx --version: %s %v", out, err)
	}
	if p.goos != "windows" {
		return
	}
	// Found on PATH under its bare name, called from another folder.
	for _, name := range []string{"npx", "node"} {
		f := filepath.Join(t.TempDir(), "call.cmd")
		if err := os.WriteFile(f, []byte("@\""+name+"\" --version\r\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		c := exec.Command("cmd.exe", "/d", "/c", f)
		c.Dir = t.TempDir()
		c.Env = append(os.Environ(), `PATH=C:\Windows\System32;`+filepath.Join(dir, "own-npx"))
		if out, err := c.CombinedOutput(); err != nil {
			t.Errorf("%s by its name: %s %v", name, out, err)
		}
	}
}
