package parser

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// Markup lines that never close (<rect .../>) used to make the markup
// check scan the rest of the template once per group tag and markup line:
// 5,000 lines took about 20 s. It is linear now.
func TestShortTagScanUnclosedMarkupIsLinear(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 1250; i++ {
		fmt.Fprintf(&b, "<g name=\"s%d\">\n<rect x=\"{{ x }}\"/>\n id%d {{ v }}\n</g>\n", i, i)
	}
	start := time.Now()
	scanShortTags(b.String())
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("scanShortTags took %v on 5,000 lines", d)
	}
}
