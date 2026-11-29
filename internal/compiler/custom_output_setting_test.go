package compiler

import "testing"

// TestCustomOutputSetting: an output setting runs the custom output
// function it names, except the settings TTP reads itself and format and
// load, which TTP gives every output (KNOWN_DIFFERENCES.md).
func TestCustomOutputSetting(t *testing.T) {
	for name, want := range map[string]bool{
		"myfn": true, "sep": true, "traverse": true,
		"functions": false, "name": false, "Name": false, "returner": false, "filename": false,
		"format_attributes": false, "path": false, "headers": false, "condition": false,
		"format": false, "load": false,
	} {
		if got := CustomOutputSetting(name); got != want {
			t.Errorf("CustomOutputSetting(%q) = %v, want %v", name, got, want)
		}
	}
}
