// Package objctest runs a test that calls AppKit in a child process. A fault
// inside AppKit kills the process with no message. The child takes that
// fault, and the parent fails with what macOS wrote about it.
package objctest

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/wow-look-at-my/beacon/internal/objc"
)

// Child runs one test of this test binary in a child process, with env set
// to mode. The test fails with the crash report when the child dies.
func Child(t *testing.T, test, env, mode string) {
	started := time.Now()
	cmd := exec.Command("/bin/sh", os.Args[0], "-test.run=^"+test+"$", "-test.v")
	cmd.Env = append(os.Environ(), env+"="+mode)
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	if err := cmd.Start(); err != nil {
		t.Fatalf("start the child of %s: %v", test, err)
	}
	pid := cmd.Process.Pid
	err := cmd.Wait()
	out := buf.Bytes()
	if len(out) > 6000 {
		out = out[:6000]
	}
	t.Logf("child process (%s):\n%s", mode, out)
	if err == nil {
		return
	}
	t.Errorf("the child of %s (%s) died: %v\n%s\n%s\n%s", test, mode, err, command("sw_vers"), systemLog(pid), crashReport(started))
}

// ReportAborts makes an abort of this process end it with no handler, so macOS writes a crash report. A child calls it first.
func ReportAborts() error {
	_, err := objc.CCall("signal", 6, 0)
	return err
}

func command(name string, args ...string) string {
	out, err := exec.Command(name, args...).CombinedOutput()
	if len(out) > 9000 {
		out = out[len(out)-9000:]
	}
	if err != nil {
		return fmt.Sprintf("%s: %v\n%s", name, err, out)
	}
	return string(out)
}

// systemLog returns what the process wrote to the macOS log. A fault inside
// a system framework states its reason there and nowhere else.
func systemLog(pid int) string {
	return "system log of the child:\n" + command("/usr/bin/log", "show", "--last", "2m", "--style", "compact",
		"--predicate", fmt.Sprintf("processID == %d", pid))
}

// crashReport returns the start of the crash report that macOS wrote after
// the given time. The system writes it a few seconds after the fault.
func crashReport(after time.Time) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "no crash report: " + err.Error()
	}
	dir := filepath.Join(home, "Library", "Logs", "DiagnosticReports")
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(time.Second) {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			info, err := e.Info()
			if err != nil || info.ModTime().Before(after) {
				continue
			}
			body, err := os.ReadFile(filepath.Join(dir, e.Name()))
			if err != nil {
				continue
			}
			if len(body) > 14000 {
				body = body[:14000]
			}
			return "crash report " + e.Name() + ":\n" + string(body)
		}
	}
	entries, _ := os.ReadDir(dir)
	return fmt.Sprintf("macOS wrote no crash report under %s, which holds %d entries", dir, len(entries))
}
