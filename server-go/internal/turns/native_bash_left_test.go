//go:build !windows

package turns

import (
	"os/exec"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/ai/jsjson"
)

// #1867: a stopped background command whose child got away and still holds
// its output counted as running for good, and its thread with it.
func TestAStoppedShellEndsThoughItsChildHoldsTheOutput(t *testing.T) {
	if _, err := exec.LookPath("perl"); err != nil {
		t.Skip("no perl")
	}
	force, give := bashForceKill, bashKillGiveUp
	bashForceKill, bashKillGiveUp = 200*time.Millisecond, 200*time.Millisecond
	defer func() { bashForceKill, bashKillGiveUp = force, give }()

	tr, b, _ := newBashTestTurn(t)
	v, err := runNative(t, tr, "Bash", bashIn("command", `perl -MPOSIX -e 'POSIX::setsid(); sleep 8' & sleep 30`, "description", "bg", "run_in_background", true))
	if err != nil {
		t.Fatal(err)
	}
	id := v.(*jsjson.Object).GetString("bash_id")
	time.Sleep(500 * time.Millisecond) // the child is in a session of its own
	if _, err := runNative(t, tr, "KillShell", bashIn("shell_id", id)); err != nil {
		t.Fatal(err)
	}
	s := getBashShell(id)
	select {
	case <-s.done:
	case <-time.After(5 * time.Second):
		t.Fatal("still running after it was stopped")
	}
	if n := RunningBackgroundShells(s.threadID); n != 0 {
		t.Fatalf("%d still counted", n)
	}
	// Its output closes later: the end is told once.
	time.Sleep(8 * time.Second)
	if ends := b.opsOf("shell-end"); len(ends) != 1 {
		t.Fatalf("its end was told %d times: %v", len(ends), ends)
	}
}
