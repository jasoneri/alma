package herdr

import (
	"slices"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/routetest"
)

// agyTask opens a new agy chat with a task, its pane showing screens one
// after another (the last again and again): what was done, and the answer.
func agyTask(t *testing.T, agent string, screens ...string) (seen []string, answer string) {
	t.Helper()
	f := newHub()
	f.snap = testSnap()
	f.calls["tab.create"] = func(*jsonx.Object) (any, *jsonx.Object) {
		v, _ := jsonx.Parse([]byte(strings.Replace(js(testSnap()), `"agent_status":"working","cwd":"/u/alma"}`,
			`"agent_status":"working","cwd":"/u/alma"},{"pane_id":"p9","tab_id":"t9","workspace_id":"w1","cwd":"/u/alma"}`, 1)))
		f.snap = v
		return map[string]any{"tab": map[string]any{"tab_id": "t9"}, "root_pane": map[string]any{"pane_id": "p9"}}, nil
	}
	reads := 0
	f.calls["pane.read"] = func(*jsonx.Object) (any, *jsonx.Object) {
		text := screens[min(reads, len(screens)-1)]
		reads++
		seen = append(seen, "read")
		return map[string]any{"read": map[string]any{"text": text}}, nil
	}
	note := func(m string, r any) {
		f.calls[m] = func(*jsonx.Object) (any, *jsonx.Object) { seen = append(seen, m); return r, nil }
	}
	ok := map[string]any{"ok": true}
	note("agent.start", ok)
	note("agent.prompt", map[string]any{"started": true})
	for _, m := range []string{"tab.close", "pane.send_keys", "pane.send_text"} {
		note(m, ok)
	}
	f.calls["tab.rename"] = func(*jsonx.Object) (any, *jsonx.Object) { return ok, nil }
	reg, _ := hubReg(f)
	return seen, js(routetest.Obj(t, reg, "POST", "/api/herdr/task", `{"workspace":"Alma","text":"go","agent":"`+agent+`"}`, 200))
}

// A new agy's task (a swarm member's brief) waits for its input box: agy drops
// what is typed before it (X: @yichuxue, #954).
func TestTaskWaitsForAgysInputBox(t *testing.T) {
	shell, box := agyStartScreen(t, "startup-shell.txt"), agyStartScreen(t, "startup-box.txt")
	// The read after the box is prompt's own look for a trust screen.
	seen, answer := agyTask(t, "agy", shell, shell, box)
	if want := []string{"agent.start", "read", "read", "read", "read", "agent.prompt"}; !slices.Equal(seen, want) {
		t.Errorf("did %v, want %v\n%s", seen, want, answer)
	}
	if seen, _ := agyTask(t, "codex", shell, shell, box); !slices.Equal(seen, []string{"agent.start", "read", "agent.prompt"}) {
		t.Errorf("Codex: did %v", seen)
	}
}

// A question in the box's place holds the task, and the chat stays open for
// the user; the error names it, so that a swarm keeps the member.
func TestTaskHeldByAgysTrustQuestion(t *testing.T) {
	seen, answer := agyTask(t, "agy", agyStartScreen(t, "trust-folder.txt"))
	if !strings.Contains(answer, "agent_blocked") || !strings.Contains(answer, "--pane p9") {
		t.Errorf("answered %s", answer)
	}
	for _, m := range []string{"agent.prompt", "pane.send_text", "pane.send_keys", "tab.close"} {
		if slices.Contains(seen, m) {
			t.Errorf("did %v", seen)
		}
	}
}
