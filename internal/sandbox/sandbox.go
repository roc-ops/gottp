// Package sandbox is where gottp touches the host on a template's behalf:
// the files a template reads (<extend>, include=, <input url=...>, a
// group's input=, AddTemplate's paths), the TTP_TEMPLATES_DIR variable
// those paths are looked up in, and the files and packets its file and
// syslog returners write and send. Each goes through a Policy, which the
// Sandbox option (gottp.CompileOptions.Sandbox) enables: an enabled
// Policy refuses every one, before it touches the host, with an error
// that names what the template asked for and the option.
//
// The zero Policy allows everything, as Python TTP does.
//
// TestHostAccessGoesThroughSandbox (in package gottp) fails when code
// outside this package reads files or the environment, or writes, sends
// or prints, without an entry saying how that code is guarded.
package sandbox

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"os"
)

// ErrDisallowed is the error (errors.Is) every refusal of an enabled
// Policy matches.
var ErrDisallowed = errors.New("not allowed by the Sandbox option")

// Error is the error an enabled Policy refuses with.
type Error struct {
	// What is what the template asked for, such as
	// `<extend template="base.ttp"> reads a file`.
	What string
}

func (e *Error) Error() string {
	return e.What + ", which the Sandbox option forbids"
}

// Is reports whether target is ErrDisallowed.
func (e *Error) Is(target error) bool {
	return target == ErrDisallowed
}

// Policy says whether a template may cause side effects. Its zero value
// allows them all, as Python TTP does.
type Policy struct {
	// Enabled refuses every side effect.
	Enabled bool
	// what names the side effect in a refusal (see For).
	what string
}

// For returns p naming what, such as `<extend template="base.ttp"> reads
// a file`, in its refusals.
func (p Policy) For(what string) Policy {
	p.what = what
	return p
}

// Check returns nil when p allows side effects, and the refusal (an
// *Error) when it doesn't.
func (p Policy) Check() error {
	if !p.Enabled {
		return nil
	}
	what := p.what
	if what == "" {
		what = "the template causes a side effect"
	}
	return &Error{What: what}
}

// ReadFile is os.ReadFile.
func (p Policy) ReadFile(path string) ([]byte, error) {
	if err := p.Check(); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}

// Stat is os.Stat.
func (p Policy) Stat(path string) (fs.FileInfo, error) {
	if err := p.Check(); err != nil {
		return nil, err
	}
	return os.Stat(path)
}

// ReadDir is os.ReadDir.
func (p Policy) ReadDir(dir string) ([]fs.DirEntry, error) {
	if err := p.Check(); err != nil {
		return nil, err
	}
	return os.ReadDir(dir)
}

// Getenv is os.Getenv; an enabled Policy reads no variable and returns "".
func (p Policy) Getenv(key string) string {
	if p.Enabled {
		return ""
	}
	return os.Getenv(key)
}

// Mkdir is os.Mkdir.
func (p Policy) Mkdir(path string, perm fs.FileMode) error {
	if err := p.Check(); err != nil {
		return err
	}
	return os.Mkdir(path, perm)
}

// WriteFile is os.WriteFile.
func (p Policy) WriteFile(path string, data []byte, perm fs.FileMode) error {
	if err := p.Check(); err != nil {
		return err
	}
	return os.WriteFile(path, data, perm)
}

// ListenUDP is net.ListenUDP(network, laddr).
func (p Policy) ListenUDP(network string, laddr *net.UDPAddr) (*net.UDPConn, error) {
	if err := p.Check(); err != nil {
		return nil, err
	}
	return net.ListenUDP(network, laddr)
}

// LookupIPAddr is net.DefaultResolver.LookupIPAddr(ctx, host).
func (p Policy) LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error) {
	if err := p.Check(); err != nil {
		return nil, err
	}
	return net.DefaultResolver.LookupIPAddr(ctx, host)
}
