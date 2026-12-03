package bridge

import (
	"errors"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/guard"
)

// A reverse mapping that can't be encoded fails loudly: never "[]".
func TestMappingJSONFailsLoudly(t *testing.T) {
	s := &Secrets{Mapping: []guard.Replacement{{Kind: "mac", Original: "02:00:5e:10:00:01", Fake: "02:aa:bb:cc:dd:ee"}}}
	got, err := s.MappingJSON()
	if err != nil || !strings.Contains(got, "02:00:5e:10:00:01") {
		t.Fatalf("MappingJSON = %q, %v", got, err)
	}
	if got, err := (&Secrets{}).MappingJSON(); err != nil || got != "[]" {
		t.Errorf("no replacement: %q, %v; want []", got, err)
	}
	old := marshalMapping
	t.Cleanup(func() { marshalMapping = old })
	marshalMapping = func([]guard.Replacement) ([]byte, error) { return nil, errors.New("boom") }
	got, err = s.MappingJSON()
	if err == nil || got != "" || !strings.Contains(err.Error(), "boom") {
		t.Errorf("a failing encode: got %q, %v; want an error and nothing", got, err)
	}
}
