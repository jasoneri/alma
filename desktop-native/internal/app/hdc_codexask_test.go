package app

import (
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// The card over a question Codex keeps in its queue, before and after its
// panel opened: every choice and the row for the user's own words, with what
// the card says of its own in the app's language. ALMA_CODEXASK_SHOTS keeps
// pictures of it.
func TestCodexQuestionCard(t *testing.T) {
	raw, err := os.ReadFile("../herdr/testdata/codex-question-panels.json")
	if err != nil {
		t.Fatal(err)
	}
	var panels []struct {
		Screen []string `json:"screen"`
	}
	if err := json.Unmarshal(raw, &panels); err != nil {
		t.Fatal(err)
	}
	was := i18n.Language()
	t.Cleanup(func() { i18n.SetLanguage(was) })
	i18n.SetLanguage("zh")
	queued := "• Queued follow-up inputs\n  ? 2 questions\n    ⇧← to answer\n\n› \n  ? for shortcuts"
	for _, tc := range []struct {
		name, screen string
		want         []string
	}{
		{"queued", queued, []string{"有 2 个问题等你回答", "回答问题（⇧←）"}},
		{"choices", strings.Join(panels[0].Screen, "\n"), []string{"第 1/2 题", "Which mode do you prefer?", "Option A", "Option B", "输入内容"}},
		{"words", strings.Join(panels[3].Screen, "\n"), []string{"第 2/2 题", "What should the branch be called?", "输入内容"}},
	} {
		prompt := herdr.ParsePrompt(tc.screen)
		if prompt == nil {
			t.Fatalf("%s: no prompt", tc.name)
		}
		for _, dark := range []bool{false, true} {
			a := New()
			ps := &hdcPaneSt{open: map[string]bool{}, sel: &hdcSel{}}
			ps.prompt = hdcPromptSt{mounted: true, ghost: true, prompt: prompt, screen: tc.screen}
			p, name := theme.Light(), tc.name+"-light"
			if dark {
				p, name = theme.Dark(), tc.name+"-dark"
			}
			tt := ui.NewTester(func(c *ui.Context) {
				ui.Column(c).Fill().Background(p.Background).Padding(24).Children(func() {
					a.hdcPromptBanner(c.Key("b"), p, ps, func() {})
				})
			}, 760, 330)
			for range 30 {
				tt.Advance(16 * time.Millisecond)
				tt.Frame()
			}
			for _, w := range tc.want {
				if !tt.HasText(w) {
					t.Errorf("%s: no %q in %q", name, w, tt.Texts())
				}
			}
			if dir := os.Getenv("ALMA_CODEXASK_SHOTS"); dir != "" {
				_ = os.MkdirAll(dir, 0o755)
				f, err := os.Create(filepath.Join(dir, name+".png"))
				if err != nil {
					t.Fatal(err)
				}
				if err := png.Encode(f, tt.Image()); err != nil {
					t.Fatal(err)
				}
				f.Close()
			}
		}
	}
}

const codexFolded = "• Working (3m 02s • esc to interrupt)\n\n• Queued follow-up inputs\n  ? 2 questions\n    ⇧← to answer\n\n› \n  ? for shortcuts"

// A question Codex asked while it works on keeps the card for as long as its
// screen shows it, whatever the pane's status and the chat say: it went away
// while the terminal still asked (X: @Puremilk_chun).
func TestCodexQuestionStays(t *testing.T) {
	if !herdr.CodexQuestionWaits(codexFolded) || herdr.CodexQuestionWaits("• Working (3m 02s • esc to interrupt)\n\n› \n") {
		t.Fatal("CodexQuestionWaits reads the screen wrong")
	}
	if !hdcScreenAsks("codex", codexFolded) {
		t.Fatal("the folded question isn't read as one")
	}
	for _, tc := range []struct {
		name       string
		status     string
		kind       string
		ps         *hdcPaneSt
		busy, want bool
	}{
		{"working, the screen asks", "working", "", &hdcPaneSt{screenAsk: true, codexWaits: true}, true, true},
		{"idle, the screen asks", "idle", "", &hdcPaneSt{screenAsk: true, codexWaits: true}, false, true},
		{"working, no question", "working", "", &hdcPaneSt{}, true, false},
		{"another agent at work with an old dialog in view", "working", "", &hdcPaneSt{screenAsk: true}, true, false},
		{"blocked with its dialog", "blocked", "ask", &hdcPaneSt{screenAsk: true}, true, true},
		{"blocked, at work in the chat", "blocked", "ask", &hdcPaneSt{}, true, false},
		{"refused", "blocked", "ask", &hdcPaneSt{refused: true}, true, true},
		{"out of usage", "blocked", "usage_limit", &hdcPaneSt{refused: true}, false, false},
	} {
		if got := hdcAsks(herdr.ChatPane{AgentStatus: tc.status, BlockedKind: tc.kind}, tc.ps, tc.busy); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// ⇧← in the empty composer opens the folded question, as the card says and
// as the terminal does; and while Codex works on, the card keeps Stop.
func TestCodexQuestionShiftLeft(t *testing.T) {
	var mu sync.Mutex
	var keys []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
			Params struct {
				Keys []string `json:"keys"`
			} `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("content-type", "application/json")
		if req.Method == "pane.send_keys" {
			mu.Lock()
			keys = append(keys, req.Params.Keys...)
			mu.Unlock()
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"result": map[string]any{"ok": true, "read": map[string]any{"text": codexFolded}}})
	}))
	t.Cleanup(srv.Close)
	var uiMu sync.Mutex
	a := New()
	t.Cleanup(a.Close)
	a.post = func(fn func()) { uiMu.Lock(); defer uiMu.Unlock(); fn() }
	ps := &hdcPaneSt{
		open: map[string]bool{}, barShown: "prompt",
		sel: &hdcSel{HostID: "local", Backend: herdr.NewChatBackend("local", srv.URL), Pane: herdr.ChatPane{ID: "p2", Agent: "codex", AgentStatus: "blocked"}},
	}
	ps.prompt = hdcPromptSt{gen: 1, mounted: true, screen: codexFolded, prompt: ps.readPrompt(codexFolded), shownAt: ux1Now()}
	uiMu.Lock()
	if !herdr.IsCodexQueued(ps.prompt.prompt) {
		t.Fatalf("not the folded question: %+v", ps.prompt.prompt)
	}
	if a.ux1HerdrPromptKey(ps, ui.KeyLeft, 0, "") || a.ux1HerdrPromptKey(ps, ui.KeyLeft, ui.Shift, "a draft") {
		t.Error("← alone, or ⇧← over a draft, belongs to the composer")
	}
	if !a.ux1HerdrPromptKey(ps, ui.KeyLeft, ui.Shift, "") {
		t.Error("⇧← did nothing")
	}
	uiMu.Unlock()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		mu.Lock()
		ok := slices.Equal(keys, []string{"shift+left"})
		mu.Unlock()
		if ok {
			break
		}
	}
	mu.Lock()
	if !slices.Equal(keys, []string{"shift+left"}) {
		t.Errorf("keys sent: %q", keys)
	}
	mu.Unlock()

	was := i18n.Language()
	t.Cleanup(func() { i18n.SetLanguage(was) })
	i18n.SetLanguage("zh")
	for _, works := range []bool{true, false} {
		b := New()
		b.post = func(func()) {}
		q := &hdcPaneSt{open: map[string]bool{}, effects: map[string]*hdcEffect{}, sel: ps.sel, worksOn: works}
		q.prompt = hdcPromptSt{mounted: true, prompt: herdr.ParsePrompt(codexFolded), screen: codexFolded}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Fill().Background(theme.Light().Background).Padding(24).Children(func() {
				b.hdcPromptBanner(c.Key("b"), theme.Light(), q, func() {})
			})
		}, 760, 330)
		for range 30 {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
		if got := tt.HasText("停止"); got != works {
			t.Errorf("works on %v: Stop shown %v", works, got)
		}
		if dir := os.Getenv("ALMA_CODEXASK_SHOTS"); dir != "" && works {
			_ = os.MkdirAll(dir, 0o755)
			if f, err := os.Create(filepath.Join(dir, "stop-light.png")); err == nil {
				_ = png.Encode(f, tt.Image())
				f.Close()
			}
		}
		q.stopEffects()
		b.Close()
	}
}
