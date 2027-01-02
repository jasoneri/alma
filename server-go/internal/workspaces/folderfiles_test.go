package workspaces

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/remotehosts"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

// A tree that stops early says which folders it did not read (#1862): they
// were sent like empty ones, and the explorer showed them so.
func TestTreeMarksUnreadFolders(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"a/deep", "b", "empty"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 6 {
		for _, d := range []string{"a", "a/deep", "b"} {
			if err := os.WriteFile(filepath.Join(root, d, fmt.Sprintf("f%d.txt", i)), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	marks := func(opts treeOptions) string {
		t.Helper()
		opts.ctx = context.Background()
		res, err := buildTreeWithOpts(root, "", opts)
		if err != nil {
			t.Fatal(err)
		}
		var nodes []map[string]any
		if err := json.Unmarshal([]byte(jsonx.MarshalString(res.nodes)), &nodes); err != nil {
			t.Fatal(err)
		}
		var out []string
		var walk func([]map[string]any)
		walk = func(ns []map[string]any) {
			for _, n := range ns {
				if n["partial"] == true {
					out = append(out, n["path"].(string))
				}
				kids, _ := n["children"].([]any)
				var next []map[string]any
				for _, k := range kids {
					next = append(next, k.(map[string]any))
				}
				walk(next)
			}
		}
		walk(nodes)
		return strings.Join(out, " ")
	}
	for _, c := range []struct {
		name  string
		opts  treeOptions
		want  string
		maybe string // whether it was reached is up to the order on disk
	}{
		{"whole", treeOptions{maxEntries: 1000, maxDepth: -1}, "", ""},
		{"one level", treeOptions{maxEntries: 1000, maxDepth: 1}, "a b empty", ""},
		{"two levels", treeOptions{maxEntries: 1000, maxDepth: 2}, "a/deep", ""},
		// The top level (3), then four of the seven entries of a.
		{"in the middle of a folder", treeOptions{maxEntries: 7, maxDepth: -1}, "a b empty", "a/deep"},
		// The top level (3), a (7) and b (6): a/deep is left.
		{"before the last folder", treeOptions{maxEntries: 16, maxDepth: -1}, "a/deep", "empty"},
	} {
		got := map[string]bool{}
		for _, p := range strings.Fields(marks(c.opts)) {
			got[p] = true
		}
		for _, p := range strings.Fields(c.want) {
			if !got[p] {
				t.Errorf("%s: %s is not marked (%v)", c.name, p, got)
			}
			delete(got, p)
		}
		delete(got, c.maybe)
		if len(got) > 0 {
			t.Errorf("%s: %v marked too, want %q", c.name, got, c.want)
		}
	}
}

// ?dir= reads one folder, its paths still the workspace's.
func TestFilesEndpointDir(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src", "nested", "more"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"src/a.go", "src/.env", "src/nested/deep.go", "top.txt"} {
		if err := os.WriteFile(filepath.Join(root, f), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	db := turnProjectDB(t)
	if _, err := db.Exec(`INSERT INTO workspaces (id, path, name, is_temporary, show_in_list, is_session, is_worktree, auto_worktree, created_at, updated_at) VALUES ('w1', ?, 'proj', 0, 1, 0, 0, 0, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, root); err != nil {
		t.Fatal(err)
	}
	reg := router.New("")
	(&Service{DB: func() *sql.DB { return db }}).Register(reg)
	get := func(dir, more string, status int) (string, string) {
		t.Helper()
		o := routetest.Obj(t, reg, http.MethodGet, "/api/workspaces/w1/files?dir="+url.QueryEscape(dir)+more, "", status)
		var out struct {
			Dir   string
			Files []struct {
				Path    string
				Partial bool
			}
		}
		if err := json.Unmarshal([]byte(jsonx.MarshalString(o)), &out); err != nil {
			t.Fatal(err)
		}
		var ps []string
		for _, f := range out.Files {
			if f.Partial {
				f.Path += "*"
			}
			ps = append(ps, f.Path)
		}
		return strings.Join(ps, " "), out.Dir
	}
	for dir, want := range map[string]string{
		"src":          "src/nested* src/a.go",
		"/src/":        "src/nested* src/a.go",
		"src/nested":   "src/nested/more* src/nested/deep.go",
		"src/./nested": "src/nested/more* src/nested/deep.go",
	} {
		if got, at := get(dir, "", 200); got != want || at == "" || strings.Contains(at, "./") {
			t.Errorf("%q: %q in %q, want %q", dir, got, at, want)
		}
	}
	if got, _ := get("src", "&showHiddenFiles=true", 200); got != "src/nested* src/.env src/a.go" {
		t.Errorf("with hidden files: %q", got)
	}
	get("../other", "", 403)
	get("src/../../other", "", 403)
	get("src/gone", "", 404)
	get("src/a.go", "", 404)
	if runtime.GOOS != "windows" {
		if err := os.Symlink(t.TempDir(), filepath.Join(root, "out")); err != nil {
			t.Fatal(err)
		}
		get("out", "", 403)
	}
	// Without dir it is the whole tree, as before.
	o := routetest.Obj(t, reg, http.MethodGet, "/api/workspaces/w1/files?refresh=true", "", 200)
	if s := jsonx.MarshalString(o); strings.Contains(s, `"dir"`) || strings.Contains(s, `"partial"`) || !strings.Contains(s, "src/nested/deep.go") {
		t.Errorf("whole tree: %s", s)
	}
}

// On another computer the same answer comes from that host's daemon.
func TestFilesEndpointDirRemote(t *testing.T) {
	t.Setenv("ALMA_NODE_REMOTE_TREE", "")
	db := prCheckoutDB(t)
	if _, err := db.Exec(`INSERT INTO workspaces (id, path, name, remote_host_id, show_in_list, is_worktree, created_at, updated_at) VALUES ('r', '/srv/proj', 'p', 'h1', 1, 0, 'c', 'u')`); err != nil {
		t.Fatal(err)
	}
	var asked []string
	s := &Service{DB: func() *sql.DB { return db }}
	s.RemoteTree = func(context.Context, string, string, bool) (any, error) {
		t.Error("read the whole tree")
		return nil, errors.New("no")
	}
	s.RemoteCall = func(_ context.Context, host, method string, params map[string]any, _ time.Duration) (json.RawMessage, error) {
		asked = append(asked, host+" "+method+" "+jsonx.MarshalString(params))
		if strings.HasSuffix(params["path"].(string), "gone") {
			return nil, &remotehosts.DaemonError{Code: "ENOENT", Message: "ENOENT: no such file or directory, scandir '/srv/proj/gone'"}
		}
		return json.RawMessage(`[{"name":"lib","path":"lib","type":"directory","children":[]},{"name":"a.go","path":"a.go","type":"file"}]`), nil
	}
	reg := router.New("")
	s.Register(reg)
	// An older daemon doesn't mark the folders: one level was asked for, so
	// every folder in the answer is unread.
	if got := jsonx.MarshalString(routetest.Obj(t, reg, http.MethodGet, "/api/workspaces/r/files?dir=src", "", 200)); got != `{"files":[{"name":"lib","path":"src/lib","type":"directory","children":[],"partial":true},{"name":"a.go","path":"src/a.go","type":"file"}],"workspacePath":"/srv/proj","dir":"src"}` {
		t.Errorf("answer %s", got)
	}
	routetest.Obj(t, reg, http.MethodGet, "/api/workspaces/r/files?dir=gone", "", 404)
	routetest.Obj(t, reg, http.MethodGet, "/api/workspaces/r/files?dir=..%2Fx", "", 403)
	if len(asked) != 2 || !strings.Contains(asked[0], `"/srv/proj/src"`) || !strings.Contains(asked[0], `"maxDepth":1`) {
		t.Errorf("asked %v", asked)
	}
}
