package lead

import (
	"strings"
	"testing"
)

// #1867: the lead hears of a thread that is done though a command of its own
// still runs, and the report says so.
func TestReportTellsOfCommandsLeftRunning(t *testing.T) {
	const still = "still running in the background"
	r := newRig(t)
	must(r.svc.StartLead(r.ctx, obj(t, `{"ref":"alma:lead1"}`)))
	id := str(at(must(r.svc.Spawn(r.ctx, obj(t, `{"lead":"alma:lead1","title":"Docs","brief":"Check the docs"}`))), "open.threadId"))
	r.f.mu.Lock()
	r.f.threads[id].left = 1
	r.f.mu.Unlock()
	r.f.setThread(id, "done", strp("Checked 12 pages."))
	r.svc.Sweep(r.ctx)
	ts := r.f.turns()
	if len(ts) != 1 || !strings.Contains(ts[0].text, "Checked 12 pages.") || !strings.Contains(ts[0].text, "A command it started is "+still) {
		t.Fatalf("turns %+v", ts)
	}

	// It ended, the thread went on with it and stopped again: an ordinary report.
	r.f.setThread(id, "running", strp("Checked 12 pages."))
	r.svc.WakeThread(id, true) // as its thread_generating does
	r.svc.Sweep(r.ctx)
	r.f.mu.Lock()
	r.f.threads[id].left = 0
	r.f.mu.Unlock()
	r.f.setThread(id, "done", strp("The tests passed too."))
	r.svc.Sweep(r.ctx)
	ts = r.f.turns()
	if len(ts) != 2 || !strings.Contains(ts[1].text, "The tests passed too.") || strings.Contains(ts[1].text, still) {
		t.Fatalf("turns %+v", ts)
	}

	reply := "x"
	if got := reportText([]reportItem{{n: 2, title: "Docs", agent: "alma", state: "done", lastReply: &reply, left: 3}}, 0); !strings.Contains(got, "3 commands it started are "+still) {
		t.Fatal(got)
	}
}
