package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// bigProject serves a workspace whose tree stops at src and docs (#1862).
type bigProject struct {
	mu    sync.Mutex
	dirs  map[string][]*api.ArtFileNode
	asked []string
	fail  bool
	hold  chan struct{}
}

func (b *bigProject) serve(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/workspaces/w1/files" {
			http.NotFound(w, r)
			return
		}
		dir := r.URL.Query().Get("dir")
		b.mu.Lock()
		files, ok := b.dirs[dir]
		b.asked = append(b.asked, dir)
		fail, hold := b.fail, b.hold
		b.mu.Unlock()
		if hold != nil && dir != "" {
			<-hold
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case fail && dir != "":
			w.WriteHeader(500)
			w.Write([]byte(`{"error":"the disk is asleep"}`))
		case !ok:
			w.WriteHeader(404)
			w.Write([]byte(`{"error":"Folder not found"}`))
		default:
			json.NewEncoder(w).Encode(map[string]any{"files": files, "dir": dir})
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (b *bigProject) set(dir string, files ...*api.ArtFileNode) {
	b.mu.Lock()
	b.dirs[dir] = files
	b.mu.Unlock()
}

// asks is the folders asked for, without the whole tree.
func (b *bigProject) asks() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(b.asked), func(d string) bool { return d == "" })
}

func artF(p string) *api.ArtFileNode {
	return &api.ArtFileNode{Name: p[strings.LastIndexByte(p, '/')+1:], Path: p, Type: "file"}
}

func artD(p string, kids ...*api.ArtFileNode) *api.ArtFileNode {
	return &api.ArtFileNode{Name: p[strings.LastIndexByte(p, '/')+1:], Path: p, Type: "directory", Children: kids}
}

func artCutD(p string, kids ...*api.ArtFileNode) *api.ArtFileNode {
	n := artD(p, kids...)
	n.Partial = true
	return n
}

// A folder the server left unread is read when it opens, never shown as an
// empty one; the folders in it are read the same way.
func TestExplorerReadsAnUnreadFolderWhenItOpens(t *testing.T) {
	b := &bigProject{dirs: map[string][]*api.ArtFileNode{}}
	top := func() []*api.ArtFileNode {
		return []*api.ArtFileNode{artCutD("docs"), artD("empty"), artCutD("src"), artF("readme.md")}
	}
	b.set("", top()...)
	b.set("src", artCutD("src/nested"), artF("src/main.go"))
	b.set("src/nested", artF("src/nested/deep.go"))
	b.set("docs", artF("docs/guide.md"))
	a, _ := liveApp()
	a.client = api.NewClient(b.serve(t).URL)
	tt, s, frames := fileTreeFixture(t, a)
	st := &s.files
	has := func(name string) bool { _, ok := tt.Find(name); return ok }
	wait := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); !ok(); {
			if time.Now().After(end) {
				t.Fatalf("timed out waiting for %s (asked %v)", what, b.asks())
			}
			time.Sleep(5 * time.Millisecond)
			frames()
		}
	}
	click := func(name string) {
		t.Helper()
		if err := tt.Click(name); err != nil {
			t.Fatal(err)
		}
		frames()
	}
	a.artSetTree(s, top())
	frames()

	click("empty")
	click("src")
	wait("src's entries", func() bool { return has("main.go") && has("nested") })
	click("nested")
	wait("the nested folder's entries", func() bool { return has("deep.go") })
	if got := b.asks(); !slices.Equal(got, []string{"src", "src/nested"}) {
		t.Fatalf("asked for %q, want src and src/nested once each", got)
	}

	// The watcher's next tree ends at src again: what was read stays, and
	// is read again behind it.
	b.set("src", artCutD("src/nested"), artF("src/main.go"), artF("src/new.go"))
	a.artSetTree(s, top())
	frames()
	if !has("main.go") || !has("deep.go") {
		t.Fatal("a new tree emptied the folders that were open")
	}
	wait("the file made meanwhile", func() bool { return has("new.go") && has("deep.go") })

	// A file made or removed in it doesn't change the server's tree.
	b.set("src/nested", artF("src/nested/deep.go"), artF("src/nested/other.go"))
	a.artFileChanged("src/nested/other.go", "add")
	wait("the file the watcher named", func() bool { return has("other.go") })
	b.set("src/nested", artF("src/nested/other.go"))
	a.artFileChanged("", "change")
	wait("the file gone after many changes", func() bool { return has("other.go") && !has("deep.go") })
	before := len(b.asks())
	a.artFileChanged("src/main.go", "change")
	frames()
	if got := b.asks(); len(got) != before {
		t.Errorf("a saved file read folders again: %q", got[before:])
	}

	// Closed and opened again, it is there at once.
	click("src")
	wait("src closed", func() bool { return !has("main.go") })
	click("src")
	if !has("main.go") {
		t.Error("src was read again from nothing")
	}

	// Expand All opens what is here, not the whole project folder by folder.
	st.expanded = map[string]bool{}
	a.w1ExpandAll(s)
	frames()
	if st.expanded["docs"] || !st.expanded["src"] || !st.expanded["empty"] {
		t.Errorf("Expand All opened %v", st.expanded)
	}

	// A project the server reads whole by now is its own tree again.
	a.artSetTree(s, []*api.ArtFileNode{artD("src", artF("src/only.go"))})
	frames()
	if !has("only.go") || has("main.go") {
		t.Error("an old reading covers the server's whole tree")
	}
}

// While a folder is being read the tree says so after a moment; a folder
// that can't be read says that, and a click tries again.
func TestExplorerUnreadFolderWaitsAndFails(t *testing.T) {
	hold := make(chan struct{})
	b := &bigProject{dirs: map[string][]*api.ArtFileNode{}, fail: true, hold: hold}
	b.set("src", artF("src/main.go"))
	a, _ := liveApp()
	a.client = api.NewClient(b.serve(t).URL)
	tt, s, frames := fileTreeFixture(t, a)
	wait := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); !ok(); {
			if time.Now().After(end) {
				t.Fatalf("timed out waiting for %s", what)
			}
			time.Sleep(5 * time.Millisecond)
			frames()
		}
	}
	a.artSetTree(s, []*api.ArtFileNode{artCutD("src"), artF("readme.md")})
	frames()
	if err := tt.Click("src"); err != nil {
		t.Fatal(err)
	}
	wait("the loading row", func() bool { return tt.HasText("Loading…") })
	close(hold)
	wait("the failed row", func() bool { return tt.HasText("Couldn't load workspace files.") })
	if got := b.asks(); len(got) != 1 {
		t.Fatalf("asked %d times by itself, want once", len(got))
	}
	b.mu.Lock()
	b.fail = false
	b.mu.Unlock()
	if err := tt.Click("Retry"); err != nil {
		t.Fatal(err)
	}
	wait("its entries", func() bool { _, ok := tt.Find("main.go"); return ok && !tt.HasText("Couldn't load workspace files.") })

	// A filter says what it can't see.
	s.files.base, s.files.cut = nil, true
	s.files.query = "main"
	frames()
	if !tt.HasText("This project is very large. Folders you haven't opened aren't searched.") {
		t.Error("the filter doesn't say it skips unread folders")
	}
}

func TestArtJoinFolders(t *testing.T) {
	tree := []*api.ArtFileNode{artD("a", artCutD("a/b")), artCutD("c")}
	out := artJoinFolders(tree, map[string][]*api.ArtFileNode{"a/b": {artCutD("a/b/d")}, "a/b/d": {artF("a/b/d/x")}, "gone": {artF("gone/y")}}, nil)
	if n := artFindNode(out, "a/b/d/x"); n == nil {
		t.Fatal("a folder read inside a folder read is not in place")
	}
	if artFindNode(tree, "a/b/d") != nil || !tree[0].Children[0].Partial {
		t.Error("the server's tree was changed")
	}
	if c1ArtSameNodes(tree, out) {
		t.Error("the joined tree passes for the old one")
	}
	if !artTreeCut(out) || artTreeCut([]*api.ArtFileNode{artD("a", artF("a/x"))}) {
		t.Error("artTreeCut")
	}
}
