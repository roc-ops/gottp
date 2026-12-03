package cli_test

// Tests for the library write lock (#486).

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/cmd/gottp/internal/mcpserver"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// writeLock puts a lock file held by pid on host in the library at root
// and returns its path.
func writeLock(t *testing.T, root string, pid int, host string) string {
	t.Helper()
	p := filepath.Join(root, parser.LockFile)
	data := fmt.Sprintf("command: gottp approve\npid: %d\nhost: %s\nsince: 2026-12-03T09:00:00Z\ntoken: 0123\n", pid, host)
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func thisHost(t *testing.T) string {
	t.Helper()
	h, err := os.Hostname()
	if err != nil || h == "" {
		t.Skip("no host name")
	}
	return h
}

// writerArgs are the commands that write a library, each with arguments
// that would write: every one takes the lock.
func writerArgs(t *testing.T) map[string][]string {
	return map[string][]string{
		"approve":      {"approve", "--yes", tArp},
		"stamp":        {"stamp"},
		"sample add":   {"sample", "add", "--name", "edge-9", tInterfaces, sampleFile(t, "edge.txt", "Gi0/9 192.0.2.9 up\n")},
		"parser new":   {"parser", "new", "--platform", "Example OS", "--version", "1.2(3)A", "--command", "show ip route", "--template", sampleFile(t, "t.ttp", sTemplate)},
		"guard accept": {"guard", "accept", gSample, "--value", "10.0.3.78", "--kind", "ipv4", "--reason", "lab", "--by", "Test Person", "--at", "2026-12-02T10:00:00Z"},
		"schema infer": {"schema", "infer", "--revision", "2026-12-03", tInterfaces},
	}
}

// Every writer is refused while another process holds the lock: nothing is
// written, the lock stays, and the message names the lock file and who
// holds it. A dry run and the reading commands aren't refused.
func TestWritersRefuseAHeldLock(t *testing.T) {
	released(t, "v0.5.0")
	host := thisHost(t)
	for name, args := range writerArgs(t) {
		t.Run(name, func(t *testing.T) {
			root := unapprovedLibrary(t)
			lock := writeLock(t, root, os.Getpid(), host)
			before := treeSnapshot(t, root)
			r := runIn(t, root, "", args...)
			if r.code != 2 || !strings.Contains(r.stderr, lock) || !strings.Contains(r.stderr, "being written by gottp approve (process ") || !strings.Contains(r.stderr, "on this machine") {
				t.Fatalf("want a refusal naming the lock: %+v", r)
			}
			if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
				t.Fatalf("a refused writer wrote:\n%v\n%v", before, after)
			}
		})
	}
	root := unapprovedLibrary(t)
	writeLock(t, root, os.Getpid(), host)
	for _, args := range [][]string{
		{"approve", "--dry-run", tArp},
		{"stamp", "--dry-run"},
		{"test"},
		{"guard"},
		{"info"},
	} {
		if r := runIn(t, root, "", args...); r.code == 2 {
			t.Errorf("%v is refused: %+v", args, r)
		}
	}
	// The guard doesn't scan the lock (it names this host).
	if r := runIn(t, root, "", "guard"); strings.Contains(r.stdout+r.stderr, parser.LockFile) {
		t.Errorf("the guard scans the lock: %+v", r)
	}
}

// anonymize --in-place and init take the lock too.
func TestAnonymizeAndInitRefuseAHeldLock(t *testing.T) {
	host := thisHost(t)
	isolateConfig(t)
	root := anonLibrary(t)
	run(t, root, "anonymize", "key", "new")
	lock := writeLock(t, root, os.Getpid(), host)
	before := treeSnapshot(t, root)
	if r := run(t, root, "anonymize", "--in-place", "--by", "Test Person"); r.code != 2 || !strings.Contains(r.stderr, lock) {
		t.Fatalf("anonymize --in-place: %+v", r)
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatal("a refused anonymize wrote")
	}

	dir := filepath.Join(t.TempDir(), "new")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	lock = writeLock(t, dir, os.Getpid(), host)
	if r := run(t, filepath.Dir(dir), "init", "new"); r.code != 2 || !strings.Contains(r.stderr, lock) {
		t.Fatalf("init: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(dir, "library.yaml")); err == nil {
		t.Fatal("a refused init wrote")
	}
}

// Two writers at once: approve holds the lock while it waits for its
// "yes", and a second writer that starts then is refused, naming approve.
// When approve has written, the lock is gone and the second writer runs.
func TestTwoWritersOneRefused(t *testing.T) {
	released(t, "v0.5.0")
	root := unapprovedLibrary(t)
	lock := filepath.Join(root, parser.LockFile)
	pr, pw := io.Pipe()
	done := make(chan result)
	go func() {
		done <- runWith(t, context.Background(), root, pr, "approve", tArp)
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(lock); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("approve never took the lock")
		}
		time.Sleep(5 * time.Millisecond)
	}
	second := []string{"sample", "add", "--name", "edge-9", tInterfaces, sampleFile(t, "edge.txt", "Gi0/9 192.0.2.9 up\n")}
	r := run(t, root, second...)
	if r.code != 2 || !strings.Contains(r.stderr, "being written by gottp approve") || !strings.Contains(r.stderr, lock) {
		t.Errorf("the second writer: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(root, tInterfaces, "samples", "edge-9.txt")); err == nil {
		t.Error("the refused writer wrote")
	}
	io.WriteString(pw, "yes\n")
	if r := <-done; r.code != 0 {
		t.Fatalf("approve: %+v", r)
	}
	if _, err := os.Stat(lock); err == nil {
		t.Fatal("approve left its lock")
	}
	if r := run(t, root, second...); r.code != 0 {
		t.Fatalf("the second writer, after: %+v", r)
	}
}

// Two writers in the gap between one's check and its write (sample add's
// engine read and its createFiles): the second is refused.
func TestWriterRefusedBetweenAnotherWritersCheckAndWrite(t *testing.T) {
	root := newLibrary(t)
	var inner result
	defer cli.SetBeforeWrite(func() {
		inner = run(t, root, "parser", "new", "--platform", "Example OS", "--version", "1.2(3)A", "--command", "show ip route", "--template", sampleFile(t, "t.ttp", sTemplate))
	})()
	r := run(t, root, "sample", "add", "--name", "edge-9", tInterfaces, sampleFile(t, "edge.txt", "Gi0/9 192.0.2.9 up\n"))
	if r.code != 0 {
		t.Fatalf("sample add: %+v", r)
	}
	if inner.code != 2 || !strings.Contains(inner.stderr, "being written by gottp sample add") {
		t.Fatalf("parser new inside sample add's write: %+v", inner)
	}
	if _, err := os.Stat(filepath.Join(root, parser.LockFile)); err == nil {
		t.Fatal("sample add left its lock")
	}
}

// A lock whose process is gone (on this machine) is stale: the writer is
// refused with the way to clear it, and the lock is never removed for it.
// Removing the file, as the message says, lets the writer run.
func TestStaleLock(t *testing.T) {
	host := thisHost(t)
	cmd := exec.Command("go", "version")
	if err := cmd.Run(); err != nil {
		t.Skip(err)
	}
	dead := cmd.Process.Pid
	root := newLibrary(t)
	lock := writeLock(t, root, dead, host)
	held, _ := os.ReadFile(lock)
	args := []string{"sample", "add", "--name", "edge-9", tInterfaces, sampleFile(t, "edge.txt", "Gi0/9 192.0.2.9 up\n")}
	r := run(t, root, args...)
	want := fmt.Sprintf("the library's write lock %s is stale: gottp approve (process %d on this machine, since 2026-12-03T09:00:00Z) is no longer running. If no gottp command is writing the library, remove %s and run the command again", lock, dead, lock)
	if r.code != 2 || !strings.Contains(r.stderr, want) {
		t.Fatalf("want the stale lock's message:\n%s\ngot %+v", want, r)
	}
	if now, _ := os.ReadFile(lock); string(now) != string(held) {
		t.Fatal("the stale lock was touched")
	}
	// gottp info says so too, and reads only.
	if r := run(t, root, "info"); r.code != 0 || !strings.Contains(r.stderr, want) {
		t.Fatalf("info: %+v", r)
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if r := run(t, root, args...); r.code != 0 {
		t.Fatalf("after removing the lock: %+v", r)
	}
}

// A lock from another host is never judged stale: gottp can't tell.
func TestLockFromAnotherHost(t *testing.T) {
	released(t, "v0.5.0")
	defer cli.SetLockAlive(func(int) (bool, bool) { return false, true })()
	root := newLibrary(t)
	lock := writeLock(t, root, 1, "build-02.example.net")
	r := run(t, root, "stamp")
	if r.code != 2 || !strings.Contains(r.stderr, "locked for writing by gottp approve (process 1 on build-02.example.net") || !strings.Contains(r.stderr, "can't tell from this machine") || !strings.Contains(r.stderr, "remove "+lock) {
		t.Fatalf("%+v", r)
	}
	if _, err := os.Stat(lock); err != nil {
		t.Fatal("another host's lock was removed")
	}
	// A lock file gottp can't read is held too.
	if err := os.WriteFile(lock, []byte("garbage\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := run(t, root, "stamp"); r.code != 2 || !strings.Contains(r.stderr, "by a process gottp can't identify") || !strings.Contains(r.stderr, "remove "+lock) {
		t.Fatalf("%+v", r)
	}
}

// The lock is released when the command fails after taking it, as when it
// succeeds.
func TestLockReleasedOnError(t *testing.T) {
	released(t, "v0.5.0")
	root := unapprovedLibrary(t)
	lock := filepath.Join(root, parser.LockFile)
	for _, args := range [][]string{
		{"guard", "accept", gSample, "--value", "10.0.3.78", "--kind", "nonsense", "--reason", "lab", "--by", "Test Person"},
		{"approve", "--yes", "example-os/1-2-3-a/no-such-parser"},
		{"schema", "infer", "--revision", "2026-12-03", "example-os/1-2-3-a/no-such-parser"},
		{"sample", "add", tInterfaces, sampleFile(t, "edge.txt", "")},
	} {
		r := runIn(t, root, "", args...)
		if r.code == 0 {
			t.Errorf("%v succeeded: %+v", args, r)
		}
		if _, err := os.Stat(lock); err == nil {
			t.Fatalf("%v left its lock: %+v", args, r)
		}
	}
	// A failing write (a rename fails) releases it too.
	defer cli.SetRenameFile(func(string, string) error { return fmt.Errorf("disk on fire") })()
	if r := runIn(t, root, "", "approve", "--yes", tArp); r.code == 0 || !strings.Contains(r.stderr, "disk on fire") {
		t.Fatalf("approve: %+v", r)
	}
	if _, err := os.Stat(lock); err == nil {
		t.Fatal("a failed write left the lock")
	}
}

// A writer releases only its own lock: one a person replaced while it ran
// (removed as stale, then taken by another writer) stays.
func TestReleaseLeavesAnotherWritersLock(t *testing.T) {
	root := newLibrary(t)
	lock := filepath.Join(root, parser.LockFile)
	other := "command: gottp stamp\npid: 1\nhost: build-02.example.net\nsince: 2026-12-03T09:00:00Z\ntoken: theirs\n"
	defer cli.SetBeforeWrite(func() {
		if err := os.WriteFile(lock, []byte(other), 0o644); err != nil {
			t.Fatal(err)
		}
	})()
	run(t, root, "sample", "add", "--name", "edge-9", tInterfaces, sampleFile(t, "edge.txt", "Gi0/9 192.0.2.9 up\n"))
	if got, _ := os.ReadFile(lock); string(got) != other {
		t.Fatalf("another writer's lock was removed or changed: %q", got)
	}
}

// save_parser takes the lock: refused, with a fixed message, while another
// writer holds it; saved once it is released.
func TestMCPSaveParserRefusedWhileLocked(t *testing.T) {
	root := approvedLibrary(t)
	lock := writeLock(t, root, os.Getpid(), "build-02.example.net")
	cs := connect(t, cli.MCPConfig{Library: root, AllowWrite: true})
	args := map[string]any{"platform": "Example OS", "software_version": "2.0(1)", "command": "show clock", "template": clockTmpl}
	before := treeSnapshot(t, root)
	r := call(t, cs, "save_parser", args)
	if !r.isError || !strings.Contains(r.text, "another gottp command is writing the library") || strings.Contains(r.text, "build-02") {
		t.Fatalf("save_parser: %+v", r)
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatal("a refused save_parser wrote")
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if r := call(t, cs, "save_parser", args); r.isError || r.data["saved"] != true {
		t.Fatalf("save_parser after: %+v", r)
	}
	if _, err := os.Stat(lock); err == nil {
		t.Fatal("save_parser left its lock")
	}
}

// A lock save_parser can't take for another reason than another writer
// (here, a library folder it can't create files in) isn't reported as held:
// the call is refused with the generic message.
func TestMCPSaveParserLockFailureIsNotHeld(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only folder")
	}
	root := approvedLibrary(t)
	cs := connect(t, cli.MCPConfig{Library: root, AllowWrite: true})
	if err := os.Chmod(root, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(root, 0o755) })
	args := map[string]any{"platform": "Example OS", "software_version": "2.0(1)", "command": "show clock", "template": clockTmpl}
	r := call(t, cs, "save_parser", args)
	if !r.isError || r.text != mcpserver.SaveLockFailedMessage {
		t.Fatalf("save_parser: %+v", r)
	}
}

// An init that fails after it made the library's folder (and the folders
// above it) removes the folders it made, and only those.
func TestInitFailingLeavesNoFolder(t *testing.T) {
	base := t.TempDir()
	defer cli.SetInitWrite(func(string, []library.File, bool) error { return fmt.Errorf("disk full") })()
	r := run(t, base, "init", "a/b/lib")
	if r.code == 0 {
		t.Fatalf("init: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(base, "a")); !os.IsNotExist(err) {
		t.Fatalf("a failed init left its folder: %v", err)
	}
	// A folder that was there stays.
	if err := os.Mkdir(filepath.Join(base, "there"), 0o755); err != nil {
		t.Fatal(err)
	}
	if r := run(t, base, "init", "there/lib"); r.code == 0 {
		t.Fatalf("init: %+v", r)
	}
	if got := listTree(t, filepath.Join(base, "there")); strings.Join(got, " ") != "." {
		t.Fatalf("left %v", got)
	}
}
