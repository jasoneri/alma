package server

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/router"
)

// #1867: a thread whose turn ended, kept "running" by nothing but a command
// it left in the background, is as its turn ended once that has gone on for
// leadLeftShellAfter; anything else that keeps it busy still counts.
func TestLeadSeesAThreadDoneDespiteALeftShell(t *testing.T) {
	s := newG159Server(t)
	reg := router.New("")
	var busy string
	var asked []string
	reg.Handle(http.MethodGet, "/api/threads/:threadId/run-status", "", false, func(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
		asked = append(asked, r.URL.RawQuery)
		body := busy
		if r.URL.Query().Get("ignoreShells") == "1" {
			body = `{"state":"done","reasons":[],"reply":{"text":"Report: all 12 pages match."}}`
		}
		_, _ = w.Write([]byte(body))
		return nil
	})
	s.Registry = reg
	s.setEarlyReady()
	h := &leadHost{s: s}
	ended := func(ago time.Duration) string {
		return `"endedAt":"` + time.Now().Add(-ago).UTC().Format("2006-01-02T15:04:05.000Z") + `"`
	}
	for _, c := range []struct {
		name, answer, state string
		left, asks          int
	}{
		{"left for long", `{"state":"running","reasons":["background-shell"],"activity":{"backgroundShells":2},` + ended(6*time.Minute) + `}`, "done", 2, 2},
		{"just ended", `{"state":"running","reasons":["background-shell"],"activity":{"backgroundShells":1},` + ended(time.Minute) + `}`, "running", 0, 1},
		{"still generating", `{"state":"running","reasons":["generating","background-shell"],"activity":{"backgroundShells":1},` + ended(time.Hour) + `}`, "running", 0, 1},
		{"a subagent", `{"state":"running","reasons":["background-task"],"activity":{"backgroundShells":0},` + ended(time.Hour) + `}`, "running", 0, 1},
		{"no turn's end known", `{"state":"running","reasons":["background-shell"],"activity":{"backgroundShells":1}}`, "running", 0, 1},
	} {
		busy, asked = c.answer, nil
		st := h.AlmaStatusOpt(context.Background(), "t1", true)
		if st == nil || st.State != c.state || st.LeftRunning != c.left || len(asked) != c.asks {
			t.Errorf("%s: %+v, asked %q", c.name, st, asked)
			continue
		}
		if c.left > 0 && (st.Reply == nil || *st.Reply != "Report: all 12 pages match.") {
			t.Errorf("%s: no report %+v", c.name, st)
		}
	}
}
