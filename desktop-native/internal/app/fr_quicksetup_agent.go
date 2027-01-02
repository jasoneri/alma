package app

import (
	"errors"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// Connecting a coding agent: what it talks through is downloaded the first
// time, up to 180 MB, and what can go wrong is mostly the user's to mend (a
// sign-in, the network).

// frQsGotMin is when a download is worth telling: an agent that is there
// already has a few KB looked up.
const frQsGotMin = 1 << 20

// frQsGot is "Downloading 45 MB", "" before there is much.
func frQsGot(n int64) string {
	if n < frQsGotMin {
		return ""
	}
	return i18n.T("main.quickSetup.downloading", "Downloading {{size}}", "size", w1FormatBytes(n>>20<<20))
}

// frQsAgentWhy is what to do about an agent that couldn't be reached, and the
// server's word for it; text is "" where the error's own words say most.
func frQsAgentWhy(name string, err error) (text, reason string) {
	var pe *api.ProvError
	if !errors.As(err, &pe) {
		return "", ""
	}
	name = strings.TrimSuffix(name, " (ACP)")
	switch pe.Reason {
	case "sign_in":
		text = i18n.T("main.quickSetup.signIn", "{{provider}} isn't signed in. Open it, sign in, then try again.", "provider", name)
	case "download":
		text = i18n.T("main.quickSetup.offline", "What {{provider}} needs couldn't be downloaded. Check your network, then try again.", "provider", name)
	case "timeout":
		text = i18n.T("main.quickSetup.noAnswer", "{{provider}} didn't answer. Try again in a moment.", "provider", name)
	case "no_program":
		text = i18n.T("main.quickSetup.notHere", "{{provider}} wasn't found on this computer. Install it, then try again.", "provider", name)
	case "exited":
	default: // a word this version doesn't know
		return "", ""
	}
	return text, pe.Reason
}

// frQsSlow is when a try that goes on gets a way out; tests shorten it.
var frQsSlow = 4 * time.Second

// frQsBusyMark is the end of a row that is being connected: how much came
// in, the spinner, and a way out of one that takes long.
func frQsBusyMark(c *ui.Context, p *theme.Palette, st *frQsState) {
	if got := frQsGot(st.got); got != "" {
		ui.Text(c, got).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Shrink(0)
	}
	ui.Spinner(c).FontSize(textSm).TextColor(p.MutedForeground).Margin(0, 9.75)
	if st.slow && mgBtn(c.Key("qs-cancel"), p, btnOpt{V: btnGhost, Sm: true, Label: i18n.T("common.cancel", "Cancel"), Disabled: st.stop == nil}).Clicked() && st.stop != nil {
		st.stop()
		st.stop = nil
	}
}
