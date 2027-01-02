//go:build windows

package acp

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// An agent's .cmd that is called off takes what it started with it.
func TestKillEndsWhatTheCmdStarted(t *testing.T) {
	f := filepath.Join(t.TempDir(), "agent.cmd")
	if err := os.WriteFile(f, []byte("@powershell -NoProfile -Command \"$PID; Start-Sleep 60\"\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := SpawnProcess("cmd.exe", []string{"/d", "/c", f}, t.TempDir(), os.Environ(), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(p.Stdout).ReadString('\n')
	pid, perr := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || perr != nil {
		_ = p.Kill()
		t.Fatalf("the child's number: %q %v %v", line, err, perr)
	}
	if err := p.Kill(); err != nil {
		t.Fatal(err)
	}
	<-p.Exited
	_ = p.Kill() // again, once it is gone: nothing to end
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		out, _ := exec.Command("tasklist", "/FI", "PID eq "+strconv.Itoa(pid), "/NH").Output()
		if !strings.Contains(strings.ToLower(string(out)), "powershell") {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("still running: %s", out)
		}
	}
}
