package guard_test

import (
	"crypto/sha256"
	"strconv"
	"testing"

	"github.com/roc-ops/gottp/guard"
)

// Two different secrets never share a fake under one key, even when each is
// anonymized in a separate run (so no collision check sees both): an
// all-hex secret's fake is all hex, and any other secret's fake is not, so
// the classes never meet; within a class the rule is one-to-one (#503).
func TestSecretFakeOneToOneAcrossRuns(t *testing.T) {
	const chars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	var values []string
	for _, c := range chars {
		values = append(values, string(c))
	}
	for _, c := range chars {
		for _, d := range chars {
			values = append(values, string(c)+string(d))
		}
	}
	// Three characters from both sides of the hex line, in both cases.
	const mix = "adfghzADGZ07"
	for _, c := range mix {
		for _, d := range mix {
			for _, e := range mix {
				values = append(values, string(c)+string(d)+string(e))
			}
		}
	}
	values = append(values, "a-b", "d-h", "x.y", "$1$ab", "$1$gh", "$6$x", "deadbeef", "deadbeeg", "DEADBEEF", "DeadBeef")
	for i := 0; i < 16; i++ {
		key := sha256.Sum256([]byte("secret-one-to-one-" + strconv.Itoa(i)))
		got := map[string]string{}
		for _, v := range values {
			// A fresh Anonymizer per value is a separate run.
			a, err := guard.NewAnonymizer(key[:])
			if err != nil {
				t.Fatal(err)
			}
			f, err := a.Fake(guard.KindSecret, v)
			if err != nil {
				t.Fatal(err)
			}
			if o, dup := got[f]; dup {
				t.Fatalf("key %d: the secret fakes of %q and %q are both %q", i, o, v, f)
			}
			got[f] = v
			if len(f) != len(v) {
				t.Errorf("key %d: the secret fake of %q is %q, a different length", i, v, f)
			}
			if hexV, hexF := isAllHex(v), isAllHex(f); hexV != hexF {
				t.Errorf("key %d: the secret fake of %q is %q: all hex %v, want %v", i, v, f, hexF, hexV)
			}
		}
	}
}

func isAllHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F') {
			return false
		}
	}
	return s != ""
}

// A secret of digits outside ASCII takes the hex rule, so it is faked, not
// refused as its own fake (#503 review).
func TestSecretFakeNonASCIIDigits(t *testing.T) {
	for i := 0; i < 32; i++ {
		key := sha256.Sum256([]byte("secret-non-ascii-digits-" + strconv.Itoa(i)))
		for _, v := range []string{"٣", "١٢٣٤٥٦", "１２３４"} {
			a, err := guard.NewAnonymizer(key[:])
			if err != nil {
				t.Fatal(err)
			}
			f, err := a.Fake(guard.KindSecret, v)
			if err != nil {
				t.Fatal(err)
			}
			if f == v {
				t.Errorf("key %d: the secret %q is its own fake", i, v)
			}
		}
	}
}
