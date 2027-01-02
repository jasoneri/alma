package app

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
)

// qsAgent is a server whose agent is downloaded first: its models come once
// answer is sent, {} for a list that works, else the failure.
type qsAgent struct {
	qsRelay
	answer chan map[string]any
	left   chan struct{} // the client gave up

	bmu   sync.Mutex
	bytes int64
}

func (s *qsAgent) got(n int64) { s.bmu.Lock(); s.bytes = n; s.bmu.Unlock() }

func (s *qsAgent) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasSuffix(r.URL.Path, "/models/fetch/progress"):
		s.bmu.Lock()
		defer s.bmu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"active": true, "bytes": s.bytes})
		return
	case strings.HasSuffix(r.URL.Path, "/models/fetch"):
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body) // or the server doesn't notice the client leaving
		select {
		case v := <-s.answer:
			if len(v) > 0 {
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(v)
				return
			}
		case <-r.Context().Done():
			close(s.left)
			return
		}
	}
	s.qsRelay.ServeHTTP(w, r)
}

func qsAgentCard(t *testing.T) (*qsAgent, *App, *ui.Tester, func(string, func() bool)) {
	t.Helper()
	was := frQsSlow
	frQsSlow = 50 * time.Millisecond
	t.Cleanup(func() { frQsSlow = was })
	s := &qsAgent{qsRelay: qsRelay{models: []string{"gpt-5.2-codex"}}, answer: make(chan map[string]any, 1), left: make(chan struct{})}
	a, tt, until := qsCard(t, s)
	a.cv.qs.found = []string{"codex-acp"}
	tt.Frame()
	return s, a, tt, until
}

func (s *qsAgent) count() int { s.mu.Lock(); defer s.mu.Unlock(); return len(s.provs) }

// The first start of an agent downloads what it talks through: the row says
// how far it is, and the agent is connected at the end of it.
func TestQuickSetupAgentDownloads(t *testing.T) {
	s, a, tt, until := qsAgentCard(t)
	if err := tt.Click("Use"); err != nil {
		t.Fatal(err)
	}
	until("the way out", func() bool { return tt.HasText("Cancel") })
	if tt.HasText("Downloading") {
		t.Fatalf("nothing came in yet: %v", tt.Texts())
	}
	s.got(45 << 20)
	until("the progress", func() bool { return tt.HasText("Downloading 45 MB") })
	qsShots(t, tt, "qs-downloading")
	s.answer <- nil
	until("connected", func() bool { return a.cv.qs.busy == "" })
	if a.cv.qs.err != "" || a.defaultModel != "made0:gpt-5.2-codex" {
		t.Fatalf("default %q, err %q", a.defaultModel, a.cv.qs.err)
	}
}

// Cancel ends the server's work too, and leaves nothing behind or said.
func TestQuickSetupAgentCancel(t *testing.T) {
	s, a, tt, until := qsAgentCard(t)
	if err := tt.Click("Use"); err != nil {
		t.Fatal(err)
	}
	until("the way out", func() bool { return tt.HasText("Cancel") })
	if err := tt.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	until("the end", func() bool { return a.cv.qs.busy == "" })
	select {
	case <-s.left:
	case <-time.After(5 * time.Second):
		t.Fatal("the server goes on")
	}
	if n := s.count(); n != 0 || a.cv.qs.err != "" {
		t.Fatalf("%d providers left, err %q", n, a.cv.qs.err)
	}
	tt.Frame()
	if !tt.HasText("Use") || tt.HasText("Cancel") {
		t.Fatalf("not offered again: %v", tt.Texts())
	}
}

// Why an agent couldn't be connected, as what to do about it.
func TestQuickSetupAgentWhy(t *testing.T) {
	for reason, want := range map[string]string{
		"sign_in":    "Codex CLI isn't signed in. Open it, sign in, then try again.",
		"download":   "What Codex CLI needs couldn't be downloaded. Check your network, then try again.",
		"timeout":    "Codex CLI didn't answer. Try again in a moment.",
		"no_program": "Codex CLI wasn't found on this computer. Install it, then try again.",
		"exited":     "Couldn't connect: its own words",
		"new_word":   "Couldn't connect: its own words",
	} {
		s, a, tt, until := qsAgentCard(t)
		s.answer <- map[string]any{"error": "its own words", "reason": reason}
		if err := tt.Click("Use"); err != nil {
			t.Fatal(err)
		}
		until(reason, func() bool { return a.cv.qs.err != "" })
		tt.Frame()
		if a.cv.qs.err != want || !tt.HasText(want) {
			t.Errorf("%s: %q, want %q", reason, a.cv.qs.err, want)
		}
		if n := s.count(); n != 0 {
			t.Errorf("%s: %d providers left", reason, n)
		}
		if reason == "sign_in" {
			qsShots(t, tt, "qs-sign-in")
		}
	}
	if _, r := frQsAgentWhy("Codex (ACP)", &api.ProvError{Reason: "exited"}); r != "exited" {
		t.Errorf("exited is sent as %q", r)
	}
	if text, r := frQsAgentWhy("Codex (ACP)", errors.New("x")); text != "" || r != "" {
		t.Errorf("another error: %q %q", text, r)
	}
}
