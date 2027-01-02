package acpsession

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// packagedHost is a computer with the packaged app on it, and nothing else:
// no Node, no npx, no Codex.
func packagedHost(t *testing.T, env map[string]string) (h Host, rt string) {
	t.Helper()
	ClearAcpProbeCaches()
	t.Cleanup(ClearAcpProbeCaches)
	e := map[string]string{"PATH": filepath.Join(t.TempDir(), "empty")}
	for k, v := range env {
		e[k] = v
	}
	h = fakeHost(t, e)
	srv := filepath.Join(t.TempDir(), "Alma App", "alma-server")
	h.ResourcesPath, rt = filepath.Join(srv, "resources"), filepath.Join(srv, "runtime")
	npx, node := "npx", "alma-server"
	if h.win() {
		npx, node = "npx.cmd", "alma-server.exe"
	}
	writeExe(t, filepath.Join(rt, node), []byte("node"))
	writeExe(t, filepath.Join(rt, ownNpxDir, npx), []byte("#!/bin/sh\n"))
	writeExe(t, filepath.Join(rt, ownNpxDir, ownCodexScript), []byte("//"))
	return h, rt
}

// firstDir is the folder looked in before every other, /usr/local/bin
// included, where a CI machine has an npx of its own.
func firstDir(h Host) string { return filepath.Join(h.Home, ".local", "bin") }

func skipWithSystemNpx(t *testing.T, h Host) {
	t.Helper()
	_, p := h.AugmentedAcpPath()
	for _, name := range []string{"npx", "codex", "codex-acp"} {
		if c := h.commandCandidatesIn(name, p); len(c) > 0 {
			t.Skip("this computer has", c[0], "where agents are always looked for")
		}
	}
}

// Without npx on the computer an agent starts through Alma's (GitHub: #1292).
func TestOwnNpxWhereThereIsNone(t *testing.T) {
	h, _ := packagedHost(t, nil)
	skipWithSystemNpx(t, h)
	for _, name := range []string{"codex-acp", "claude-code-acp"} {
		l := h.ResolveAcpLaunch(name, nil)
		if l.Launcher != "npx" || h.npxOf(l.SpawnableCommand) != h.OwnNpx() {
			t.Errorf("%s: %+v", name, l)
		}
		if runsOwnCodex(l.Args) {
			t.Errorf("%s: there is no Codex to run it on: %v", name, l.Args)
		}
		if f := h.AcpFallbacks(name, nil, l); len(f) != 0 {
			t.Errorf("%s: nothing else to try, got %+v", name, f)
		}
	}
	// A run from source has no npx of its own.
	h.ResourcesPath = ""
	if h.OwnNpx() != "" || h.npxExecutable() != "npx" {
		t.Error(h.OwnNpx(), h.npxExecutable())
	}
}

// The npx found is taken first; one that turned out not to work is left
// alone from then on, and Alma's is used, not another one nobody has tried.
func TestBrokenNpxGivesWayToAlmas(t *testing.T) {
	second := t.TempDir()
	h, _ := packagedHost(t, map[string]string{"PATH": second, "PATHEXT": ".COM;.EXE;.BAT;.CMD"})
	name := "npx"
	if h.win() {
		name += ".cmd"
	}
	shim := filepath.Join(firstDir(h), name)
	writeExe(t, filepath.Join(second, name), []byte("#!/bin/sh\nexit 1\n"))
	writeExe(t, shim, []byte("#!/bin/sh\necho 'Node.js runtime not found'; exit 1\n"))
	l := h.ResolveAcpLaunch("claude-code-acp", []string{"--x"})
	if !h.sameDir(h.npxOf(l.SpawnableCommand), shim) && h.npxOf(l.SpawnableCommand) != "npx" {
		t.Fatalf("the computer's own npx comes first: %+v", l)
	}
	f := h.AcpFallbacks("claude-code-acp", []string{"--x"}, l)
	if len(f) != 1 || h.npxOf(f[0].SpawnableCommand) != h.OwnNpx() || !slices.Contains(f[0].Args, "--x") || !slices.Contains(f[0].Args, "-y") {
		t.Fatalf("fallback: %+v", f)
	}
	f[0].Worked()
	l = h.ResolveAcpLaunch("claude-code-acp", nil)
	if h.npxOf(l.SpawnableCommand) != h.OwnNpx() {
		t.Errorf("the broken one again: %+v", l)
	}
}

// A folder on PATH that is called npx is not the program. Alma's own was in
// runtime/npx at first, with runtime/ in front of PATH: every first start
// tried to run the folder.
func TestFolderCalledNpxIsNotNpx(t *testing.T) {
	first, bin := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(first, "npx"), 0o755); err != nil {
		t.Fatal(err)
	}
	h, _ := packagedHost(t, map[string]string{"PATHEXT": ".COM;.EXE;.BAT;.CMD"})
	npx := filepath.Join(bin, "npx")
	if h.win() {
		npx += ".cmd"
	}
	writeExe(t, npx, []byte("#!/bin/sh\n"))
	if c := h.commandCandidatesIn("npx", first+h.delim()+bin); len(c) != 1 || !h.sameDir(c[0], npx) {
		t.Errorf("npx = %v, want %s alone", c, npx)
	}
}

// Codex is on the computer: the adapter alone is fetched and runs on it; its
// whole install is the other way, and the one taken once it is there.
func TestCodexAdapterRunsOnTheCodexHere(t *testing.T) {
	h, rt := packagedHost(t, map[string]string{"PATHEXT": ".COM;.EXE;.BAT;.CMD"})
	codex := filepath.Join(firstDir(h), "codex")
	if h.win() {
		codex += ".exe"
	}
	writeExe(t, codex, []byte("codex"))
	l := h.ResolveAcpLaunch("codex-acp", []string{"--y"})
	if l.Launcher == "local" {
		t.Skip("this computer has the adapter itself:", l.Command)
	}
	script := filepath.Join(rt, ownNpxDir, ownCodexScript)
	if !runsOwnCodex(l.Args) || !slices.Contains(l.Args, script) || !slices.Contains(l.Args, "--omit=optional") || l.Args[len(l.Args)-1] != "--y" {
		t.Fatalf("launch: %+v", l)
	}
	if CodexAcpFlavor(l.Command, l.Args, nil) != "current" {
		t.Error("not seen as the current adapter")
	}
	env := h.BuildAcpEnv(l.Command, nil, l.Args)
	if !strings.EqualFold(env["CODEX_PATH"], codex) || env["npm_config_cache"] != h.ownCodexCacheDir() {
		t.Errorf("env: %q %q", env["CODEX_PATH"], env["npm_config_cache"])
	}
	// What npx starts has to get past a shell, in a folder with a space too.
	if h.win() {
		if own := filepath.Join(rt, ownNpxDir) + h.delim(); !slices.Contains(l.Args, "node") || !strings.HasPrefix(env[h.pathEnvKey()], own) {
			t.Errorf("its node: %v, PATH %q", l.Args, env[h.pathEnvKey()])
		}
	} else if !slices.Contains(l.Args, "'"+filepath.Join(rt, "alma-server")+"'") {
		t.Errorf("its node: %v", l.Args)
	}
	if want := h.AcpNpmCacheDir(); !h.win() && env["ALMA_NPX_CACHE"] != want {
		t.Errorf("a whole install goes to %q, want %q", env["ALMA_NPX_CACHE"], want)
	}
	f := h.AcpFallbacks("codex-acp", []string{"--y"}, l)
	if len(f) == 0 || runsOwnCodex(f[0].Args) || !strings.Contains(strings.Join(f[0].Args, " "), CodexAcpPackage) || slices.Contains(f[0].Args, "--omit=optional") {
		t.Fatalf("fallbacks: %+v", f)
	}
	if env := h.BuildAcpEnv(f[0].Command, nil, f[0].Args); env["CODEX_PATH"] != "" || env["npm_config_cache"] == h.ownCodexCacheDir() {
		t.Errorf("the whole install's env: %q %q", env["CODEX_PATH"], env["npm_config_cache"])
	}

	// An install that was stopped halfway is not one.
	mods := filepath.Join(h.AcpNpmCacheDir(), "_npx", "0123", "node_modules")
	writeExe(t, filepath.Join(mods, "@openai", "codex-darwin-arm64", "package.json"), []byte("{}"))
	if l := h.ResolveAcpLaunch("codex-acp", nil); !runsOwnCodex(l.Args) {
		t.Errorf("half an install: %+v", l)
	}
	writeExe(t, filepath.Join(mods, ".package-lock.json"), []byte("{}"))
	if l := h.ResolveAcpLaunch("codex-acp", nil); runsOwnCodex(l.Args) {
		t.Errorf("the whole one is there: %+v", l)
	}
}

// On Windows the app's Codex is found where OpenAI keeps it, the newest.
func TestOwnCodexOnWindows(t *testing.T) {
	local := t.TempDir()
	h := fakeHost(t, map[string]string{"LOCALAPPDATA": local, "PATH": filepath.Join(local, "none"), "PATHEXT": ".EXE;.CMD"})
	h.GOOS = "windows"
	if runtime.GOOS == "windows" {
		if _, p := h.AugmentedAcpPath(); len(h.commandCandidatesIn("codex", p)) > 0 {
			t.Skip("Codex is on this computer's own paths")
		}
	}
	if got := h.ownCodex(); got != "" {
		t.Fatal(got)
	}
	old, now := filepath.Join(local, "OpenAI", "Codex", "bin", "aaa", "codex.exe"), filepath.Join(local, "OpenAI", "Codex", "bin", "bbb", "codex.exe")
	writeExe(t, old, nil)
	writeExe(t, now, nil)
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	if got := h.ownCodex(); got != now {
		t.Errorf("got %q, want %q", got, now)
	}
	installed := filepath.Join(local, "Programs", "OpenAI", "Codex", "bin", "codex.exe")
	writeExe(t, installed, nil)
	if got := h.ownCodex(); got != installed {
		t.Errorf("got %q, want %q", got, installed)
	}
}

// A start isn't given up while npx is still downloading.
func TestNpxDownloadKeepsTheStartAlive(t *testing.T) {
	h := fakeHost(t, nil)
	tmp := filepath.Join(h.AcpNpmCacheDir(), "_cacache", "tmp")
	writeExe(t, filepath.Join(tmp, "left"), make([]byte, 5000))
	d := h.NpxDownload()
	const limit = 200 * time.Millisecond

	ctx, stop, ran := d.Wait(context.Background(), limit, nil)
	<-ctx.Done()
	if !ran() || d.Bytes() != 0 {
		t.Fatalf("silent: ran out %v, %d bytes", ran(), d.Bytes())
	}
	stop()

	heard := make(chan int64, 1000)
	began := time.Now()
	ctx, stop, ran = d.Wait(context.Background(), limit, func(n int64) { heard <- n })
	f := filepath.Join(tmp, "part")
	for i := 1; i <= 8; i++ {
		writeExe(t, f, make([]byte, i*1000))
		time.Sleep(limit / 2)
	}
	if ctx.Err() != nil {
		t.Fatal("given up while it was downloading")
	}
	<-ctx.Done()
	stop()
	if !ran() || d.Bytes() != 8000 {
		t.Errorf("ran out %v, %d bytes", ran(), d.Bytes())
	}
	if took := time.Since(began); took < 7*limit {
		t.Errorf("unpacking had no time: %v", took)
	}
	close(heard)
	last := int64(0)
	for n := range heard {
		if n < last {
			t.Errorf("%d after %d", n, last)
		}
		last = n
	}
	if last != 8000 {
		t.Errorf("heard %d at the end", last)
	}
}
