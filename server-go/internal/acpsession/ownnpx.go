package acpsession

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// The agents that run through npx, started on a computer without it or with
// one that doesn't work, and Codex without the 180 MB copy its adapter would
// bring along (GitHub: #1292).

// ownRuntime is where the app keeps its Node: runtime/ beside resources/.
func (h Host) ownRuntime() string {
	if h.ResourcesPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(h.ResourcesPath), "runtime")
}

// ownNpxDir is not called "npx": runtime/ itself is on PATH, and a folder of
// that name there was taken for the program.
const ownNpxDir = "own-npx"

// OwnNpx is the npx that comes with Alma (almapack's npx.go), "" in a run
// from source or a bundle older than it.
func (h Host) OwnNpx() string {
	dir := h.ownRuntime()
	if dir == "" {
		return ""
	}
	name := "npx"
	if h.win() {
		name = "npx.cmd"
	}
	if f := filepath.Join(dir, ownNpxDir, name); fileExists(f) {
		return f
	}
	return ""
}

// ownNode is Alma's Node, "" when it isn't there.
func (h Host) ownNode() string {
	dir := h.ownRuntime()
	if dir == "" {
		return ""
	}
	names := []string{"node", "alma-server"}
	if h.win() {
		names = []string{"alma-server.exe", "node.exe"}
	}
	for _, n := range names {
		if f := filepath.Join(dir, n); fileExists(f) {
			return f
		}
	}
	return ""
}

// brokenNpxFile holds the path of an npx that can't start anything: another
// program's stand-in, one whose Node is gone. Alma's own runs in its place.
func (h Host) brokenNpxFile() string { return filepath.Join(h.AcpNpmCacheDir(), "broken-npx") }

func (h Host) npxIsBroken(npx string) bool {
	if npx == "" || h.OwnNpx() == "" {
		return false
	}
	b, err := os.ReadFile(h.brokenNpxFile())
	return err == nil && h.sameDir(strings.TrimSpace(string(b)), npx)
}

// npxOf is the npx a launch runs, seen through cmd.exe on Windows.
func (h Host) npxOf(l SpawnableCommand) string {
	if IsNpxCommand(l.Command) {
		return l.Command
	}
	for i, a := range l.Args {
		if i < 5 && IsNpxCommand(a) {
			return a
		}
	}
	return ""
}

// npxArgs is what a launch hands npx.
func (h Host) npxArgs(l SpawnableCommand) []string {
	if IsNpxCommand(l.Command) {
		return l.Args
	}
	if i := slices.IndexFunc(l.Args, IsNpxCommand); i >= 0 && i < 5 {
		return l.Args[i+1:]
	}
	return nil
}

const ownCodexScript = "own-codex.mjs"

// ownCodexLaunch runs the Codex adapter on the Codex this computer already
// has: npx fetches the adapter alone, 34 MB, and its script (own-codex.mjs)
// checks the version, going on with a whole install when it is too old. ok is
// false without a Codex here, without Alma's npx, and where a whole install is
// in the cache already.
func (h Host) ownCodexLaunch(args []string) (SpawnableCommand, bool) {
	npx, node := h.OwnNpx(), h.ownNode()
	if npx == "" || node == "" || h.ownCodex() == "" || h.hasWholeCodexAcp() {
		return SpawnableCommand{}, false
	}
	script := filepath.Join(filepath.Dir(npx), ownCodexScript)
	if !fileExists(script) {
		return SpawnableCommand{}, false
	}
	// npx hands the program it starts to a shell as it is, so a path with a
	// space in it ends there. cmd.exe would need quotes inside the quotes of
	// two more command lines: on Windows it is the `node` beside Alma's npx,
	// which BuildAcpEnv puts first on PATH.
	if h.win() {
		node = "node"
	} else {
		node = "'" + strings.ReplaceAll(node, "'", `'\''`) + "'"
	}
	a := BuiltinAcpAgents["codex-acp"]
	return h.ResolveSpawnable(npx, append([]string{
		"-y", "--omit=optional", "--package=" + a.PackageName + "@" + a.NpxVersion, node, script,
	}, args...)), true
}

// runsOwnCodex reports whether args are ownCodexLaunch's.
func runsOwnCodex(args []string) bool {
	return slices.ContainsFunc(args, func(a string) bool {
		return lastPathSegment(a) == ownCodexScript
	})
}

// ownCodex is the Codex on this computer: CODEX_PATH, the one on PATH (the
// Mac app's included), on Windows also where OpenAI's apps keep theirs.
func (h Host) ownCodex() string {
	if p := h.getenv("CODEX_PATH"); p != "" {
		if fileExists(p) {
			return p
		}
		return ""
	}
	_, path := h.AugmentedAcpPath()
	found := h.commandCandidatesIn("codex", path)
	if !h.win() {
		if len(found) > 0 {
			return found[0]
		}
		return ""
	}
	for _, ext := range []string{".exe", ".cmd"} {
		for _, f := range found {
			if strings.EqualFold(filepath.Ext(f), ext) {
				return f
			}
		}
	}
	local := h.getenv("LOCALAPPDATA")
	if local == "" {
		return ""
	}
	if f := filepath.Join(local, "Programs", "OpenAI", "Codex", "bin", "codex.exe"); fileExists(f) {
		return f
	}
	// The desktop app keeps each version in a folder of its own.
	apps, _ := filepath.Glob(filepath.Join(local, "OpenAI", "Codex", "bin", "*", "codex.exe"))
	newest, at := "", time.Time{}
	for _, f := range apps {
		if st, err := os.Stat(f); err == nil && st.ModTime().After(at) {
			newest, at = f, st.ModTime()
		}
	}
	return newest
}

// ownCodexCacheDir is the npx cache of ownCodexLaunch. Its own: npx names an
// install after the package alone, so one without Codex inside would be found
// and run as the whole one.
func (h Host) ownCodexCacheDir() string { return filepath.Join(h.AcpNpmCacheDir(), "own-codex") }

// npxCaches are the npm caches npx may fill for an agent: Alma's, and on
// Windows npm's default one, which its npx.cmd uses there (BuildAcpEnv).
func (h Host) npxCaches() []string {
	out := []string{h.AcpNpmCacheDir()}
	if h.win() {
		if c := h.getenv("npm_config_cache"); c != "" {
			out = append(out, c)
		} else if local := h.getenv("LOCALAPPDATA"); local != "" {
			out = append(out, filepath.Join(local, "npm-cache"))
		}
	}
	return out
}

// hasWholeCodexAcp reports whether the adapter with its own Codex is
// installed already. npm writes .package-lock.json when an install is done;
// one that was stopped halfway has none.
func (h Host) hasWholeCodexAcp() bool {
	for _, c := range h.npxCaches() {
		dirs, _ := filepath.Glob(filepath.Join(c, "_npx", "*", "node_modules", "@openai", "codex-*"))
		for _, d := range dirs {
			if fileExists(filepath.Join(d, "..", "..", ".package-lock.json")) {
				return true
			}
		}
	}
	return false
}

// AcpFallback is another way to start an agent that runs through npx, for
// when the first one ends without an answer.
type AcpFallback struct {
	SpawnableCommand
	// Worked is called when this one does start the agent (nil: nothing to
	// remember).
	Worked func()
}

// AcpFallbacks are the other ways to start command, best first: the whole
// adapter instead of the one on this computer's Codex, then Alma's npx
// instead of the one found.
func (h Host) AcpFallbacks(command string, args []string, l ResolvedAcpLaunch) []AcpFallback {
	if l.Launcher != "npx" {
		return nil
	}
	var out []AcpFallback
	whole := l.SpawnableCommand
	if runsOwnCodex(l.Args) {
		whole = h.npxLaunch(command, args).SpawnableCommand
		out = append(out, AcpFallback{SpawnableCommand: whole})
	}
	own, found := h.OwnNpx(), h.npxOf(whole)
	if own == "" || h.sameDir(own, found) {
		return out
	}
	rest := h.npxArgs(whole)
	if rest == nil {
		rest = whole.Args // a bare "npx" that isn't there
	}
	return append(out, AcpFallback{
		SpawnableCommand: h.ResolveSpawnable(own, rest),
		Worked: func() {
			if found != "" && h.isAbsPath(found) {
				_ = os.MkdirAll(h.AcpNpmCacheDir(), 0o755)
				_ = os.WriteFile(h.brokenNpxFile(), []byte(found), 0o644)
			}
		},
	})
}

// NpxDownload follows what npx is downloading. npm writes each package into
// its cache's tmp folder first, so the sizes there are the bytes that came in.
type NpxDownload struct {
	dirs []string
	size map[string]int64
	last time.Time
	n    atomic.Int64
}

// NpxDownload starts following the agents' npm caches; files already there
// (left by an install that was stopped) don't count.
func (h Host) NpxDownload() *NpxDownload {
	d := &NpxDownload{size: map[string]int64{}, last: time.Now()}
	for _, c := range append(h.npxCaches(), h.ownCodexCacheDir()) {
		d.dirs = append(d.dirs, filepath.Join(c, "_cacache", "tmp"))
	}
	d.each(func(f string, n int64) { d.size[f] = n })
	return d
}

func (d *NpxDownload) each(f func(file string, size int64)) {
	for _, dir := range d.dirs {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			// Not e.Info(): on Windows a folder lists a file that is still
			// being written at its size when it was opened, 0.
			name := filepath.Join(dir, e.Name())
			if fi, err := os.Stat(name); err == nil && !fi.IsDir() {
				f(name, fi.Size())
			}
		}
	}
}

// Look reads the folders again.
func (d *NpxDownload) Look() {
	d.each(func(f string, n int64) {
		if more := n - d.size[f]; more > 0 {
			d.size[f] = n
			d.n.Add(more)
			d.last = time.Now()
		}
	})
}

// Bytes is how much came in since the start.
func (d *NpxDownload) Bytes() int64 { return d.n.Load() }

// Wait returns a context for one start of an agent: it ends after limit
// without an answer, but not while npx is still downloading. After the last
// byte it may take four times that: 400 MB to unpack on a slow disk, each
// file looked at by the virus scanner. ran says that it ended that way;
// progress hears how much came in.
func (d *NpxDownload) Wait(ctx context.Context, limit time.Duration, progress func(int64)) (next context.Context, stop func(), ran func() bool) {
	next, cancel := context.WithCancel(ctx)
	var out atomic.Bool
	began := time.Now()
	before := d.Bytes()
	d.last = began
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(min(500*time.Millisecond, max(limit/10, time.Millisecond)))
		defer t.Stop()
		for {
			select {
			case <-next.Done():
				return
			case now := <-t.C:
				d.Look()
				if progress != nil {
					progress(d.Bytes())
				}
				quiet := limit
				if d.Bytes() > before {
					quiet = 4 * limit
				}
				if now.Sub(d.last) >= quiet || now.Sub(began) >= 20*limit {
					out.Store(true)
					cancel()
					return
				}
			}
		}
	}()
	return next, func() { cancel(); <-done }, out.Load
}
