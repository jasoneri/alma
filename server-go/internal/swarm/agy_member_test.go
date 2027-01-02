package swarm

import (
	"reflect"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// An agy is a member like the others, on its model, and so is the helper it
// adds. Its first message keeps it off its own /swarm and `swarm` skill, which
// know nothing of this board (X: @yichuxue, #954).
func TestAddAgyMember(t *testing.T) {
	r := newRig(t)
	last := func(agent, title string) string {
		t.Helper()
		all := r.herdr.startsCopy()
		s := all[len(all)-1]
		if s.Val("agent") != agent || s.Val("title") != title {
			t.Fatal(jsonx.MarshalString(s))
		}
		if agent == "agy" && !reflect.DeepEqual(s.Val("args"), []any{"--model", "gemini-3-pro"}) {
			t.Fatal(jsonx.MarshalString(s))
		}
		return str(s.Val("text"))
	}
	const skill, own = "the `swarm` skill has the details", "not your own /swarm or its skill"
	r.add("pane", "w1:p1", "name", "seed", "brief", "b")
	if text := last("claude", "seed"); !strings.Contains(text, skill) || strings.Contains(text, own) {
		t.Errorf("Claude Code is told:\n%s", text)
	}
	res := r.add("pane", "w1:p1", "name", "scout", "brief", "Look around.", "agent", "agy", "model", "gemini-3-pro")
	if text := last("agy", "scout"); strings.Contains(text, skill) || !strings.Contains(text, own) || !strings.Contains(text, "Look around.") {
		t.Errorf("agy is told:\n%s", text)
	}
	r.add("pane", res.Added[0].Pane, "name", "helper", "brief", "Help scout.")
	last("agy", "helper")
}
