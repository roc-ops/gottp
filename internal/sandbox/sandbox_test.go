package sandbox

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestEnabledPolicyRefusesEverything: an enabled Policy touches nothing,
// and its refusal matches ErrDisallowed and names what was asked for; the
// zero Policy does what package os does.
func TestEnabledPolicyRefusesEverything(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(file, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOTTP_SANDBOX_TEST", "value")
	on := Policy{Enabled: true}.For(`<tag> does a thing`)
	calls := map[string]func(p Policy) error{
		"ReadFile":  func(p Policy) error { _, err := p.ReadFile(file); return err },
		"Stat":      func(p Policy) error { _, err := p.Stat(file); return err },
		"ReadDir":   func(p Policy) error { _, err := p.ReadDir(dir); return err },
		"Mkdir":     func(p Policy) error { return p.Mkdir(filepath.Join(dir, "new"), 0o755) },
		"WriteFile": func(p Policy) error { return p.WriteFile(filepath.Join(dir, "w.txt"), nil, 0o644) },
		"ListenUDP": func(p Policy) error {
			c, err := p.ListenUDP("udp", nil)
			if c != nil {
				c.Close()
			}
			return err
		},
		"LookupIPAddr": func(p Policy) error { _, err := p.LookupIPAddr(context.Background(), "localhost"); return err },
	}
	for name, call := range calls {
		err := call(on)
		if !errors.Is(err, ErrDisallowed) || !strings.Contains(err.Error(), "<tag> does a thing") || !strings.Contains(err.Error(), "Sandbox option") {
			t.Errorf("enabled %s = %v", name, err)
		}
		if name != "LookupIPAddr" && name != "ListenUDP" {
			if err := call(Policy{}); err != nil {
				t.Errorf("zero %s = %v", name, err)
			}
		}
	}
	for _, p := range []string{"new", "w.txt"} {
		if _, err := os.Stat(filepath.Join(dir, p)); err != nil {
			t.Errorf("zero Policy didn't make %s: %v", p, err)
		}
	}
	if got := on.Getenv("GOTTP_SANDBOX_TEST"); got != "" {
		t.Errorf("enabled Getenv = %q", got)
	}
	if got := (Policy{}).Getenv("GOTTP_SANDBOX_TEST"); got != "value" {
		t.Errorf("zero Getenv = %q", got)
	}
	if err := (Policy{}).Check(); err != nil {
		t.Errorf("zero Check = %v", err)
	}
}

// TestSkipPolicyReadsNoEnvironment: under Skip (the Python TTP export's
// no-I/O mode) Getenv reads no variable and returns "", as the other
// hooks refuse; it doesn't report a skipped read either (#845).
func TestSkipPolicyReadsNoEnvironment(t *testing.T) {
	t.Setenv("GOTTP_SANDBOX_TEST", "value")
	var skipped []string
	skip := Policy{Skip: func(what string) { skipped = append(skipped, what) }}.For("TTP_TEMPLATES_DIR")
	if got := skip.Getenv("GOTTP_SANDBOX_TEST"); got != "" {
		t.Errorf("Skip Getenv = %q, want empty", got)
	}
	if _, err := skip.ReadFile(filepath.Join(t.TempDir(), "f.txt")); !errors.Is(err, ErrDisallowed) {
		t.Errorf("Skip ReadFile = %v, want a refusal", err)
	}
	if len(skipped) != 0 {
		t.Errorf("Skip called for %q; only Skipping reports a skipped read", skipped)
	}
}
