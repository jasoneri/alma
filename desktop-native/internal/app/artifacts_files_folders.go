package app

// The folders of a big project, read as they open (#1862). The server walks
// a workspace up to 20,000 entries (or a few seconds), top level first, and
// marks each folder it did not read to its end `partial`. Such a folder was
// drawn like an empty one. Now it is read by itself when it is open in the
// tree, and what it holds is joined into the tree the explorer draws.

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// artFolderReads is what the explorer knows of the folders read by
// themselves, by path.
type artFolderReads struct {
	kids    map[string][]*api.ArtFileNode
	reading map[string]time.Time
	again   map[string]bool // changed while being read
	failed  map[string]string
}

const (
	// artFolderReadsMax is how many folders are read at once: many left open
	// in a project load a few at a time.
	artFolderReadsMax = 6
	// artFolderQuiet is how long a read goes on before the tree says so.
	artFolderQuiet = 300 * time.Millisecond
)

func (st *artFilesState) reads() *artFolderReads {
	if st.folders == nil {
		st.folders = &artFolderReads{kids: map[string][]*api.ArtFileNode{}, reading: map[string]time.Time{},
			again: map[string]bool{}, failed: map[string]string{}}
	}
	return st.folders
}

// artWantFolder reads an open folder whose entries are not here yet. It is
// called as the tree is drawn, so it asks once.
func (a *App) artWantFolder(s *artState, path string) {
	f := s.files.reads()
	if _, here := f.kids[path]; here || f.failed[path] != "" || !f.reading[path].IsZero() || len(f.reading) >= artFolderReadsMax {
		return
	}
	a.artReadFolder(s, path)
}

// artReadFolder asks the server for path's entries.
func (a *App) artReadFolder(s *artState, path string) {
	st := &s.files
	c, id, hidden := s.cl(a), s.wsID, s.wsHidden
	if c == nil || id == "" {
		return
	}
	f := st.reads()
	if !f.reading[path].IsZero() {
		f.again[path] = true
		return
	}
	f.reading[path] = time.Now()
	delete(f.failed, path)
	slow := time.AfterFunc(artFolderQuiet, func() { a.update(func() {}) }) // its "Loading…" row
	go func() {
		ctx, cancel := context.WithTimeout(artCtx(a), 30*time.Second)
		defer cancel()
		files, err := c.ArtFolder(ctx, id, path, hidden)
		slow.Stop()
		a.update(func() {
			if st.folders != f || s.wsID != id {
				return // another workspace, or hidden files shown or not since
			}
			delete(f.reading, path)
			_, had := f.kids[path]
			switch {
			case err == nil:
				f.kids[path] = files
			case artFolderGone(err):
				f.kids[path] = nil // gone: the next tree leaves it out
			case !had:
				f.failed[path] = err.Error()
			}
			st.tree = artJoinFolders(st.base, f.kids, nil)
			if f.again[path] {
				delete(f.again, path)
				a.artReadFolder(s, path)
			}
		})
	}()
}

func artFolderGone(err error) bool {
	var e *api.Error
	return errors.As(err, &e) && e.Status == 404
}

// artTreeCame joins the folders already read into a new tree, and reads the
// open ones again behind it; what was read of a closed one is dropped.
func (a *App) artTreeCame(s *artState, files []*api.ArtFileNode) []*api.ArtFileNode {
	st := &s.files
	st.base, st.cut = files, artTreeCut(files)
	f := st.folders
	if f == nil {
		return files
	}
	clear(f.failed)
	for p := range f.kids {
		if !st.expanded[p] && st.query == "" { // a filter has its own open folders
			delete(f.kids, p)
		}
	}
	used := map[string]bool{}
	tree := artJoinFolders(files, f.kids, used)
	for p := range f.kids {
		if used[p] {
			a.artReadFolder(s, p)
		} else {
			delete(f.kids, p) // gone, or read whole by the server now
		}
	}
	return tree
}

// artFolderChanged reads a folder again after something in it came or went:
// the watcher's next tree ends above it, so it says nothing of the change.
// An event with no path stands for many changes at once.
func (a *App) artFolderChanged(s *artState, path, event string) {
	st := &s.files
	f := st.folders
	if f == nil || event == "change" && path != "" {
		return
	}
	path = strings.TrimPrefix(strings.ReplaceAll(path, `\`, "/"), "./")
	dir := path[:max(strings.LastIndexByte(path, '/'), 0)]
	for p := range f.kids {
		switch {
		case path != "" && p != dir:
		case st.expanded[p] || st.query != "":
			a.artReadFolder(s, p)
		default: // closed: read when it opens again
			delete(f.kids, p)
			st.tree = artJoinFolders(st.base, f.kids, nil)
		}
	}
}

// artJoinFolders is tree with each folder read by itself in its place,
// copied along the paths that change. Its first node is a new one: the
// indexes made of a tree (tsTreeIndexOf, c1ArtSameNodes) tell trees apart by
// it. used, if given, gets the folders that had a place.
func artJoinFolders(tree []*api.ArtFileNode, kids map[string][]*api.ArtFileNode, used map[string]bool) []*api.ArtFileNode {
	if len(kids) == 0 || len(tree) == 0 {
		return tree
	}
	paths := make([]string, 0, len(kids))
	for p := range kids {
		paths = append(paths, p)
	}
	slices.Sort(paths) // a folder before what lies in it
	out := slices.Clone(tree)
	first := *out[0]
	out[0] = &first
	for _, p := range paths {
		if next, ok := artPutFolder(out, p, kids[p]); ok {
			out = next
			if used != nil {
				used[p] = true
			}
		}
	}
	return out
}

func artPutFolder(ns []*api.ArtFileNode, path string, kids []*api.ArtFileNode) ([]*api.ArtFileNode, bool) {
	for i, n := range ns {
		if n.Type != "directory" {
			continue
		}
		cp := *n
		switch {
		case n.Path == path:
			if !n.Partial {
				return ns, false
			}
			cp.Children, cp.Partial = kids, false
		case strings.HasPrefix(path, n.Path+"/"):
			in, ok := artPutFolder(n.Children, path, kids)
			if !ok {
				return ns, false
			}
			cp.Children = in
		default:
			continue
		}
		out := slices.Clone(ns)
		out[i] = &cp
		return out, true
	}
	return ns, false
}

// artTreeCut reports whether a tree has folders the server did not read.
func artTreeCut(ns []*api.ArtFileNode) bool {
	for _, n := range ns {
		if n.Partial || artTreeCut(n.Children) {
			return true
		}
	}
	return false
}

// artReadDirs lists the folders Expand All opens: those whose entries are
// here. Opening the others would read a project of any size folder by folder.
func artReadDirs(nodes []*api.ArtFileNode, out map[string]bool) {
	for _, n := range nodes {
		if n.Type == "directory" && !n.Partial {
			out[n.Path] = true
			artReadDirs(n.Children, out)
		}
	}
}

// What the row under an open folder says while its entries aren't here.
const (
	artNoteLoading = 1 + iota
	artNoteFailed
)

// artFolderNote is that row, 0 for none.
func (st *artFilesState) artFolderNote(path string) int {
	f := st.folders
	if f == nil {
		return 0
	}
	if f.failed[path] != "" {
		return artNoteFailed
	}
	if t := f.reading[path]; !t.IsZero() && time.Since(t) >= artFolderQuiet {
		return artNoteLoading
	}
	return 0
}

func (a *App) artTreeNote(c *ui.Context, p *theme.Palette, s *artState, r artTreeRow) {
	st := &s.files
	row := ui.Row(c.Key("note:" + r.n.Path)).FillWidth().Height(artTreeRowH).Shrink(0).
		PaddingStart(float32(r.level)*12 + 8 + 13 + 3.25).PaddingEnd(6.5).Gap(3.25).AlignItems(ui.Center)
	text := i18n.T("common.loading", "Loading…")
	if r.note == artNoteFailed {
		text = i18n.T("fileExplorer.loadFailed", "Couldn't load workspace files.")
		row.Cursor(ui.CursorPointer).Label(i18n.T("common.retry", "Retry"))
		row.Tooltip(st.folders.failed[r.n.Path])
		if row.Hovered() {
			row.Background(p.Muted.Alpha(0.6))
		}
		if row.Clicked() {
			a.artReadFolder(s, r.n.Path)
		}
	}
	row.Children(func() {
		if r.note == artNoteFailed {
			ui.Icon(c, artFIRefreshCw).Size(9.75, 9.75).Shrink(0).TextColor(p.MutedForeground)
		}
		ui.Text(c, text).Grow(1).Shrink(1).MinWidth(0).FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground).
			MaxLines(1).Ellipsis("…").TextAlign(ui.Start).Unselectable()
	})
}
