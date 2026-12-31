package app

// Clipboard Instant Translate floating popup (Ctrl+F11): a compact,
// transient, frameless always-on-top panel modeled after Gemini Desktop's
// floating pill window. Triggering it snapshots the clipboard without
// mutating it, translates via POST /api/translate/live (falling back to
// POST /api/refs/translate when LiveTranslate skips technical/code snippets),
// and creates zero threads until the user explicitly expands to the main
// window or submits a follow-up in Ask mode.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

const (
	qwTrWinW       = 460
	qwTrWinH       = 268
	qwTrCardR      = 22
	qwTrPillGap    = 10
	qwTrPillH      = 34
	qwTrReqTimeout = 35 * time.Second
	qwTrCopyFlash  = 2 * time.Second
)

// qwTrMode switches the popup between instant translation and Ask follow-up.
type qwTrMode int

const (
	qwTrModeTranslate qwTrMode = iota
	qwTrModeAsk
)

// qwTr holds the singleton clipboard translate popup state on the main App.
type qwTr struct {
	win     *mygo.Window
	visible bool
	closed  bool

	mode     qwTrMode
	focusAsk bool

	source     string
	translated string
	target     string
	loading    bool
	err        string

	seq    uint64
	cancel context.CancelFunc

	modelLabel    string
	modelKnown    bool
	modelFetching bool
	modelAskedAt  time.Time

	copiedUntil time.Time
	langOpen    bool
	askDraft    string
	suppress    time.Time

	lastPromotedPrompt   string
	lastPromotedAutoSend bool
}

// Package-level hooks so unit tests run with zero OS clipboard or window side effects.
var (
	qwTrReadClipboard = func() (string, error) {
		b, err := mygo.Clipboard.ReadFormat(transfer.Text)
		if err != nil {
			return "", err
		}
		return string(b), nil
	}
	qwTrWriteClipboard = func(text string) error {
		return mygo.Clipboard.Write(transfer.TextData(text))
	}
	qwTrNewWindow = func(opts mygo.WindowOptions) *mygo.Window {
		if !mygo.App.IsReady() {
			return nil
		}
		return mygo.NewWindow(opts)
	}
)

func init() {
	palHooks["clipboard-translate"] = func(a *App) { a.qwTrOpen() }
}

func (a *App) qwTrMain() *App {
	if a == nil {
		return nil
	}
	if a.qw.quick && a.qw.parent != nil {
		return a.qw.parent
	}
	return a
}

func (a *App) qwTrState() *qwTr {
	main := a.qwTrMain()
	if main == nil {
		return nil
	}
	if main.qw.tr == nil {
		_, target := main.ltLangs()
		if target == "" {
			target = "zh-Hans"
		}
		main.qw.tr = &qwTr{target: target}
	}
	return main.qw.tr
}

func (st *qwTr) cancelInFlight() {
	if st == nil {
		return
	}
	if st.cancel != nil {
		st.cancel()
		st.cancel = nil
	}
}

func (st *qwTr) invalidate() {
	if st == nil || st.win == nil || st.win.IsDestroyed() {
		return
	}
	st.win.Invalidate()
}

// qwTrOpen snapshots the current clipboard text without modifying it,
// shows & focuses the floating popup, and starts translating immediately.
func (a *App) qwTrOpen() {
	main := a.qwTrMain()
	if main == nil {
		return
	}
	st := main.qwTrState()
	if st.target == "" {
		_, target := main.ltLangs()
		if target == "" {
			target = "zh-Hans"
		}
		st.target = target
	}
	src, _ := qwTrReadClipboard()
	st.closed = false
	st.visible = true
	st.mode = qwTrModeTranslate
	st.focusAsk = false
	st.langOpen = false
	st.askDraft = ""
	st.copiedUntil = time.Time{}
	st.suppress = time.Now().Add(350 * time.Millisecond)

	main.qwTrShowWindow(st)
	main.qwTrTranslate(src, st.target)
}

func qwTrWindowPos() (int, int) {
	if !mygo.App.IsReady() {
		return 100, 100
	}
	wa := mygo.Screen.DisplayNearestPoint(mygo.Screen.CursorScreenPoint()).WorkArea
	if wa.Width <= 0 || wa.Height <= 0 {
		wa = mygo.Screen.PrimaryDisplay().WorkArea
	}
	if wa.Width <= 0 || wa.Height <= 0 {
		return 100, 100
	}
	x := wa.X + (wa.Width-qwTrWinW)/2
	y := wa.Y + wa.Height - qwTrWinH - 96
	if y < wa.Y+24 {
		y = wa.Y + (wa.Height-qwTrWinH)/2
	}
	return x, y
}

func (a *App) qwTrShowWindow(st *qwTr) {
	if st.win != nil && !st.win.IsDestroyed() {
		if !st.win.IsVisible() {
			x, y := qwTrWindowPos()
			st.win.SetBounds(mygo.Rectangle{X: x, Y: y, Width: qwTrWinW, Height: qwTrWinH})
		}
		st.win.Show()
		st.win.Focus()
		st.win.Invalidate()
		return
	}
	x, y := qwTrWindowPos()
	win := qwTrNewWindow(mygo.WindowOptions{
		Title:             i18n.T("clipboardTranslate.title", "Translate"),
		Width:             qwTrWinW,
		Height:            qwTrWinH,
		X:                 x,
		Y:                 y,
		MinWidth:          qwTrWinW,
		MinHeight:         qwTrWinH,
		Frameless:         true,
		Panel:             true,
		AlwaysOnTop:       true,
		SkipTaskbar:       true,
		DisableResize:     true,
		DisableShadow:     true,
		DisableMinimize:   true,
		DisableMaximize:   true,
		DisableFullScreen: true,
		Transparent:       true,
		BackgroundColor:   "#00000000",
		Content:           ui.View(a.qwTrView),
	})
	if win == nil {
		return
	}
	st.win = win
	a.gwTrack(win)
	win.OnBlur(func() { a.qwTrBlur() })
	win.OnClosed(func() {
		a.update(func() {
			if a.qw.tr == st && st.win == win {
				st.seq++
				st.cancelInFlight()
				st.loading = false
				st.visible = false
				st.closed = true
				st.langOpen = false
				st.win = nil
			}
		})
	})
	win.Show()
	win.Focus()
}

// qwTrTranslate runs the two-stage translation pipeline for src into target:
// 1) POST /api/translate/live (fast cached path),
// 2) fallback to POST /api/refs/translate if LiveTranslate skips it or returns nil.
// Empty/whitespace clipboard text makes zero HTTP requests.
func (a *App) qwTrTranslate(src, target string) {
	main := a.qwTrMain()
	if main == nil {
		return
	}
	st := main.qwTrState()
	st.cancelInFlight()
	st.seq++
	mySeq := st.seq

	st.source = src
	if target != "" {
		st.target = target
	}
	st.translated = ""
	st.err = ""
	st.copiedUntil = time.Time{}

	trimmed := strings.TrimSpace(src)
	if trimmed == "" {
		st.loading = false
		st.invalidate()
		return
	}
	client := main.client
	if client == nil {
		st.loading = false
		st.err = i18n.T("clipboardTranslate.failed", "Could not translate — try again.")
		st.invalidate()
		return
	}

	st.loading = true
	st.invalidate()
	main.qwTrFetchModel(client)

	reqCtx, cancel := context.WithTimeout(main.ctxOrBg(), qwTrReqTimeout)
	st.cancel = cancel
	dst := st.target

	go func() {
		defer cancel()
		res, err := client.LiveTranslate(reqCtx, []string{trimmed}, ltAuto, dst)
		if reqCtx.Err() != nil {
			return
		}
		var translated string
		var usedModel string
		var needFallback bool
		if err == nil {
			usedModel = res.Model
			skipped := len(res.Skipped) > 0 && res.Skipped[0]
			if !skipped && len(res.Translations) > 0 && res.Translations[0] != nil && strings.TrimSpace(*res.Translations[0]) != "" {
				translated = strings.TrimSpace(*res.Translations[0])
			} else {
				needFallback = true
			}
		}
		if needFallback {
			out, ferr := client.MsgTranslateSegments(reqCtx, []string{trimmed}, msgTargetLanguageName(dst))
			if reqCtx.Err() != nil {
				return
			}
			if ferr != nil {
				err = ferr
			} else if len(out) > 0 && strings.TrimSpace(out[0]) != "" {
				translated = strings.TrimSpace(out[0])
			} else {
				err = fmt.Errorf("%s", i18n.T("clipboardTranslate.failed", "Could not translate — try again."))
			}
		}
		if reqCtx.Err() != nil {
			return
		}
		main.update(func() {
			cur := main.qw.tr
			if cur == nil || cur.seq != mySeq || cur.closed || !cur.visible {
				return
			}
			cur.loading = false
			cur.cancel = nil
			if usedModel != "" && cur.modelLabel == "" {
				cur.modelLabel = qwTrCompactModelLabel("", usedModel)
			}
			if err != nil {
				msg := msgErrText(err)
				if strings.TrimSpace(msg) == "" {
					msg = i18n.T("clipboardTranslate.failed", "Could not translate — try again.")
				}
				cur.err = msg
			} else {
				cur.translated = translated
				cur.err = ""
			}
			cur.invalidate()
		})
	}()
}

// qwTrFetchModel loads the active translation model badge once (cached on qwTr).
func (a *App) qwTrFetchModel(client *api.Client) {
	st := a.qwTrState()
	if st == nil || client == nil || st.modelKnown || st.modelFetching || (!st.modelAskedAt.IsZero() && time.Since(st.modelAskedAt) < 10*time.Second) {
		return
	}
	st.modelFetching = true
	st.modelAskedAt = time.Now()
	go func() {
		ctx, cancel := context.WithTimeout(a.ctxOrBg(), 10*time.Second)
		defer cancel()
		info, err := client.LiveTranslateModelInfo(ctx)
		a.update(func() {
			cur := a.qw.tr
			if cur == nil {
				return
			}
			cur.modelFetching = false
			if err == nil {
				cur.modelKnown = true
				if lbl := qwTrCompactModelLabel(info.Label, info.Model); lbl != "" {
					cur.modelLabel = lbl
				}
				cur.invalidate()
			}
		})
	}()
}

// qwTrCompactModelLabel shortens "Provider:model" into the compact model badge.
func qwTrCompactModelLabel(label, model string) string {
	s := strings.TrimSpace(label)
	if s == "" {
		s = strings.TrimSpace(model)
	}
	if _, after, ok := strings.Cut(s, ":"); ok && strings.TrimSpace(after) != "" {
		s = strings.TrimSpace(after)
	}
	return s
}

// qwTrRetry re-runs translation for the current clipboard snapshot.
func (a *App) qwTrRetry() {
	main := a.qwTrMain()
	if main == nil {
		return
	}
	st := main.qwTrState()
	if st.closed || !st.visible {
		st.closed = false
		st.visible = true
	}
	main.qwTrTranslate(st.source, st.target)
}

// qwTrSetTarget switches the target language and re-translates the snapshot.
func (a *App) qwTrSetTarget(code string) {
	main := a.qwTrMain()
	if main == nil || code == "" {
		return
	}
	st := main.qwTrState()
	st.langOpen = false
	if st.target == code && (st.translated != "" || st.loading) {
		st.invalidate()
		return
	}
	st.target = code
	st.copiedUntil = time.Time{}
	if strings.TrimSpace(st.source) != "" {
		main.qwTrTranslate(st.source, code)
	} else {
		st.invalidate()
	}
}

// qwTrTargetLabel returns the display label for a target language code.
func qwTrTargetLabel(code string) string {
	for _, o := range ltTargets {
		if o.value == code {
			return o.label
		}
	}
	if len(ltTargets) > 0 {
		return ltTargets[0].label
	}
	return code
}

// qwTrCopy writes the translation to the clipboard ONLY when explicitly invoked.
func (a *App) qwTrCopy() bool {
	return a.qwTrCopyAt(time.Now())
}

func (a *App) qwTrCopyAt(now time.Time) bool {
	main := a.qwTrMain()
	if main == nil {
		return false
	}
	st := main.qwTrState()
	if strings.TrimSpace(st.translated) == "" {
		return false
	}
	if err := qwTrWriteClipboard(st.translated); err != nil {
		return false
	}
	st.copiedUntil = now.Add(qwTrCopyFlash)
	st.invalidate()
	return true
}

func (a *App) qwTrSetMode(mode qwTrMode) {
	st := a.qwTrState()
	if st == nil {
		return
	}
	st.mode = mode
	st.langOpen = false
	if mode == qwTrModeAsk {
		st.focusAsk = true
	}
	st.invalidate()
}

func (a *App) qwTrToggleMode() {
	st := a.qwTrState()
	if st == nil {
		return
	}
	if st.mode == qwTrModeTranslate {
		a.qwTrSetMode(qwTrModeAsk)
	} else {
		a.qwTrSetMode(qwTrModeTranslate)
	}
}

func (a *App) qwTrHandleEscape() {
	st := a.qwTrState()
	if st == nil {
		return
	}
	if st.langOpen {
		st.langOpen = false
		st.invalidate()
		return
	}
	a.qwTrHide()
}

// qwTrHide hides the popup, cancels any in-flight request, and bumps seq so
// late responses never mutate or reopen state.
func (a *App) qwTrHide() {
	main := a.qwTrMain()
	if main == nil {
		return
	}
	st := main.qw.tr
	if st == nil {
		return
	}
	st.seq++
	st.cancelInFlight()
	st.loading = false
	st.visible = false
	st.closed = true
	st.langOpen = false
	if st.win != nil && !st.win.IsDestroyed() {
		st.suppress = time.Now().Add(350 * time.Millisecond)
		st.win.Hide()
	}
}

// qwTrBlur hides the popup when focus moves elsewhere, respecting the open
// suppress window and open target language picker.
func (a *App) qwTrBlur() {
	main := a.qwTrMain()
	if main == nil {
		return
	}
	main.update(func() {
		st := main.qw.tr
		if st == nil || !st.visible || st.closed {
			return
		}
		if time.Now().Before(st.suppress) || st.langOpen {
			return
		}
		main.qwTrHide()
	})
}

func (a *App) qwTrShutdown() {
	if a == nil || a.qw.tr == nil {
		return
	}
	st := a.qw.tr
	st.seq++
	st.cancelInFlight()
	st.visible = false
	st.closed = true
	if st.win != nil && !st.win.IsDestroyed() {
		st.win.Close()
	}
	st.win = nil
}

// qwTrExpand hides the popup, focuses the main Alma window, and stages the
// source + translation context into a fresh composer WITHOUT auto-sending.
func (a *App) qwTrExpand() {
	main := a.qwTrMain()
	if main == nil {
		return
	}
	st := main.qwTrState()
	prompt := qwTrFormatPrompt(st.source, st.translated, "")
	main.qwTrPromote(prompt, false)
}

// qwTrSubmitAsk hides the popup, focuses the main Alma window, and submits
// the user's explicit follow-up prompt with source + translation context.
func (a *App) qwTrSubmitAsk() bool {
	main := a.qwTrMain()
	if main == nil {
		return false
	}
	st := main.qwTrState()
	q := strings.TrimSpace(st.askDraft)
	if q == "" {
		return false
	}
	prompt := qwTrFormatPrompt(st.source, st.translated, q)
	st.askDraft = ""
	main.qwTrPromote(prompt, true)
	return true
}

func (a *App) qwTrPromote(prompt string, autoSend bool) {
	main := a.qwTrMain()
	if main == nil {
		return
	}
	st := main.qwTrState()
	st.lastPromotedPrompt = prompt
	st.lastPromotedAutoSend = autoSend
	main.qwTrHide()
	main.menusShowWindow()
	main.menusNewChatLink(prompt)
	if autoSend && prompt != "" && main.client != nil && main.socket != nil {
		main.cmpInit()
		if main.cmpSubmit("", prompt) {
			main.draft[""] = ""
		}
	}
}

// qwTrFormatPrompt builds the handoff prompt carrying source, translation,
// and an optional follow-up question.
func qwTrFormatPrompt(source, translated, question string) string {
	var b strings.Builder
	src := strings.TrimSpace(source)
	tr := strings.TrimSpace(translated)
	q := strings.TrimSpace(question)
	if src != "" {
		lines := strings.Split(src, "\n")
		for i, line := range lines {
			if i > 0 {
				b.WriteByte('\n')
			}
			b.WriteString("> ")
			b.WriteString(line)
		}
	}
	if tr != "" && tr != src {
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(tr)
	}
	if q != "" {
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(q)
	} else if b.Len() > 0 {
		b.WriteString("\n\n")
	}
	return b.String()
}

// qwTrPreview flattens whitespace for the compact 1-2 line header snippet.
func qwTrPreview(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
