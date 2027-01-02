package main

import (
	_ "embed"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// The agents Alma runs through npx (Codex, Claude Code) and the MCP servers
// set up as `npx -y …` need npm, and the app shipped Node without it: on a
// computer with no Node of its own, or whose npx is another program's broken
// one, "Use" on the Codex card failed at once (GitHub: #1292). npm comes
// along in runtime/own-npx, last on the server's PATH
// (internal/sidecar/sidecar_launch.go), so the person's own npx goes first.
//
// There is no `npm` command in it: `npm install -g` would write into the app.

//go:embed npx/own-codex.mjs
var ownCodexMJS []byte

// npxUnix and npxWindows run npm's npx on Alma's Node, whatever other Node is
// on PATH. On Windows that Node is alma-server.exe, so `node`, which npm's
// own .cmd shims start, comes along as nodeWindows.
//
// In a .cmd found on PATH under its bare name in quotes, as npm's shims call
// "node", %~dp0 is the current folder; only inside a CALLed label is it the
// script's own (npm/cmd-shim#10).
const (
	npxUnix = `#!/bin/sh
dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd) || exit 1
exec "$dir/../node" "$dir/node_modules/npm/bin/npx-cli.js" "$@"
`
	ownDirWindows = "@ECHO off\r\nGOTO start\r\n:find_dp0\r\nSET \"dp0=%~dp0\"\r\nEXIT /b\r\n:start\r\nSETLOCAL\r\nCALL :find_dp0\r\n"
	npxWindows    = ownDirWindows + "\"%dp0%..\\" + z1ServerName + ".exe\" \"%dp0%node_modules\\npm\\bin\\npx-cli.js\" %*\r\n"
	nodeWindows   = ownDirWindows + "\"%dp0%..\\" + z1ServerName + ".exe\" %*\r\n"
)

// npmDirs is where the npm of a Node distribution is, seen from its binary.
func npmDirs(node string) []string {
	dir := filepath.Dir(node)
	return []string{
		filepath.Join(dir, "..", "lib", "node_modules", "npm"),
		filepath.Join(dir, "node_modules", "npm"),
	}
}

// npmDir is the npm to bundle: the one that ships with node, else the one of
// the Node on PATH (npm is the same JavaScript everywhere).
func npmDir(node string) string {
	nodes := []string{node}
	if host, err := exec.LookPath("node"); err == nil {
		if real, err := filepath.EvalSymlinks(host); err == nil {
			host = real
		}
		nodes = append(nodes, host)
	}
	for _, n := range nodes {
		for _, d := range npmDirs(n) {
			if exists(filepath.Join(d, "bin", "npx-cli.js")) {
				return d
			}
		}
	}
	return ""
}

// stageNpx writes runtime/own-npx. The folder is not called "npx": runtime/
// is first on PATH, where a folder of that name was taken for the program.
func (p *packer) stageNpx(runtimeDir, node string) error {
	npm := npmDir(node)
	if npm == "" {
		return fmt.Errorf("no npm beside %s or the node on PATH: agents that run through npx need it", node)
	}
	dir := filepath.Join(runtimeDir, "own-npx")
	dst := filepath.Join(dir, "node_modules", "npm")
	if err := copyTree(npm, dst); err != nil {
		return err
	}
	for _, drop := range []string{"docs", "man"} {
		if err := os.RemoveAll(filepath.Join(dst, drop)); err != nil {
			return err
		}
	}
	if err := dropNpmExtras(dst); err != nil {
		return err
	}
	scripts := map[string]string{"npx": npxUnix}
	if p.goos == "windows" {
		scripts = map[string]string{"npx.cmd": npxWindows, "node.cmd": nodeWindows}
	}
	for name, script := range scripts {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(dir, "own-codex.mjs"), ownCodexMJS, 0o644)
}

// dropNpmExtras takes the readmes, source maps and type files out of npm's
// packages: nothing reads them when it runs.
func dropNpmExtras(dir string) error {
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		n := strings.ToLower(d.Name())
		if strings.HasSuffix(n, ".map") || strings.HasSuffix(n, ".d.ts") || strings.HasSuffix(n, ".md") && !strings.HasPrefix(n, "license") {
			return os.Remove(path)
		}
		return nil
	})
}
