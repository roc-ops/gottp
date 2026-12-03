package cli

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/roc-ops/gottp/parser"
)

// The library write lock (#486). Every command that writes a library takes
// it before it reads what it will check and holds it until its last rename,
// so two writers never interleave between one's check and its write. It is
// advisory: one file, parser.LockFile, at the top of the library, created
// whole or not at all (written to a temporary file, then hard-linked into
// place; the link fails when the lock is held). The file says which command,
// process and host hold it, and since when, so a refused writer can say who
// holds it. gottp never removes a lock it doesn't hold: a stale one (its
// process gone) is reported with the way to clear it, removing the file.
//
// Reading commands don't take it. The loader, the digest and a zip export
// skip it (a dotfile), and so does the sample guard.

// libraryLock is a held write lock.
type libraryLock struct {
	root  *os.Root
	path  string // the lock file's full path, for messages
	token string // ours: release removes the file only while it holds this
}

// lockHolder is what a lock file says about who holds it.
type lockHolder struct {
	command, host, since, token string
	pid                         int
}

// Seams for tests.
var (
	lockPID      = os.Getpid
	lockHostname = os.Hostname
	lockNow      = time.Now
	// lockAlive reports whether process pid runs on this host; known is
	// false where gottp can't tell.
	lockAlive = processAlive
)

// lockLibrary takes the write lock of the library at dir for command (the
// gottp command's name, such as "approve"). It never waits: when another
// process holds the lock, the error names the lock file, who holds it, and
// what to do.
func lockLibrary(dir, command string) (*libraryLock, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	l := &libraryLock{root: root, path: filepath.Join(dir, parser.LockFile)}
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		root.Close()
		return nil, err
	}
	l.token = hex.EncodeToString(b[:])
	host, err := lockHostname()
	if err != nil || host == "" {
		host = "unknown"
	}
	data := fmt.Sprintf("# gottp holds this library's write lock while a command writes the library.\n"+
		"# Remove this file only when no gottp command is writing the library.\n"+
		"command: gottp %s\npid: %d\nhost: %s\nsince: %s\ntoken: %s\n",
		command, lockPID(), host, lockNow().UTC().Format(time.RFC3339), l.token)
	tmp, err := rootWriteTemp(root, ".", []byte(data))
	if err != nil {
		root.Close()
		return nil, fmt.Errorf("taking the library's write lock %s: %w", l.path, err)
	}
	err = root.Link(tmp, parser.LockFile)
	root.Remove(tmp)
	if err != nil && !errors.Is(err, fs.ErrExist) {
		// Where hard links aren't supported: create the file
		// exclusively and write it. A writer refused in between reads
		// a partial lock, which is still a held lock.
		var f *os.File
		if f, err = root.OpenFile(parser.LockFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644); err == nil {
			_, werr := f.WriteString(data)
			if cerr := f.Close(); werr == nil {
				werr = cerr
			}
			if werr != nil {
				root.Remove(parser.LockFile)
				root.Close()
				return nil, fmt.Errorf("taking the library's write lock %s: %w", l.path, werr)
			}
		}
	}
	if errors.Is(err, fs.ErrExist) {
		held := heldError(root, l.path, host)
		root.Close()
		if held == nil {
			// Released between our link and our read.
			held = broken("another gottp command was writing the library at %s a moment ago (it held the library's write lock %s): run the command again", dir, l.path)
		}
		return nil, &lockHeldError{held}
	}
	if err != nil {
		root.Close()
		return nil, fmt.Errorf("taking the library's write lock %s: %w", l.path, err)
	}
	return l, nil
}

// lockHeldError is lockLibrary's error when another writer holds the lock
// (as opposed to one it couldn't take for another reason).
type lockHeldError struct{ err error }

func (e *lockHeldError) Error() string { return e.err.Error() }
func (e *lockHeldError) Unwrap() error { return e.err }

// heldError says who holds the lock at lockPath (the file parser.LockFile
// under root), read from its file, and what to do; nil when it isn't held.
func heldError(root *os.Root, lockPath, ourHost string) error {
	data, err := root.ReadFile(parser.LockFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	dir := filepath.Dir(lockPath)
	h := parseLock(data)
	if err != nil || h.pid <= 0 || h.host == "" {
		return broken("the library at %s is locked for writing (%s), by a process gottp can't identify: if no gottp command is writing the library, remove %s and run the command again", dir, lockPath, lockPath)
	}
	who := fmt.Sprintf("%s (process %d on %s, since %s)", orUnknown(h.command), h.pid, h.host, orUnknown(h.since))
	if h.host == ourHost && ourHost != "unknown" {
		who = fmt.Sprintf("%s (process %d on this machine, since %s)", orUnknown(h.command), h.pid, orUnknown(h.since))
		if alive, known := lockAlive(h.pid); known && !alive {
			return broken("the library's write lock %s is stale: %s is no longer running. If no gottp command is writing the library, remove %s and run the command again", lockPath, who, lockPath)
		}
		return broken("the library at %s is being written by %s, which holds its write lock %s: run the command again when it has finished (if that process is not gottp, the lock is stale: remove %s)", dir, who, lockPath, lockPath)
	}
	return broken("the library at %s is locked for writing by %s, which holds its write lock %s; gottp can't tell from this machine whether it is still running. If no gottp command is writing the library, remove %s and run the command again", dir, who, lockPath, lockPath)
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

// parseLock reads a lock file's "key: value" lines.
func parseLock(data []byte) lockHolder {
	var h lockHolder
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if !ok || strings.HasPrefix(k, "#") {
			continue
		}
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "command":
			h.command = v
		case "pid":
			h.pid, _ = strconv.Atoi(v)
		case "host":
			h.host = v
		case "since":
			h.since = v
		case "token":
			h.token = v
		}
	}
	return h
}

// release removes the lock file, but only while it is still ours (a person
// may have removed it and another writer taken it since), and closes the
// lock.
func (l *libraryLock) release() error {
	defer l.root.Close()
	data, err := l.root.ReadFile(parser.LockFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if parseLock(data).token != l.token {
		return nil
	}
	return l.root.Remove(parser.LockFile)
}

// lockStatus says who holds the write lock of the library at dir, and what
// to do, or "" when no one does. It reads only.
func lockStatus(dir string) string {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return ""
	}
	defer root.Close()
	host, err := lockHostname()
	if err != nil || host == "" {
		host = "unknown"
	}
	if err := heldError(root, filepath.Join(dir, parser.LockFile), host); err != nil {
		return err.Error()
	}
	return ""
}

// lockFor takes the write lock of the library at root for the current
// command, unless dryRun (a dry run writes nothing), and returns the
// function that releases it, which every caller defers: the lock is
// released whether the command succeeds or fails. When the lock can't be
// removed, the release says so on stderr, naming the file.
func (e *env) lockFor(root string, dryRun bool) (func(), error) {
	if dryRun {
		return func() {}, nil
	}
	l, err := lockLibrary(root, e.cmd.name)
	if err != nil {
		return nil, err
	}
	return func() {
		if err := l.release(); err != nil {
			fmt.Fprintf(e.inv.Stderr, "gottp %s: couldn't remove the library's write lock %s (%v): remove it once no gottp command is writing the library\n", e.cmd.name, l.path, err)
		}
	}, nil
}
