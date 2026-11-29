// Command macro shows the two kinds of macro: a match variable macro that
// changes one value, and a group macro that changes the record.
//
// A <macro> with no language attribute runs as Starlark, which reads most
// Python macro code as Python TTP does. Python TTP 0.10.1 gives the same
// result for this template and data.
package main

import (
	"encoding/json"
	"fmt"
	"log"

	"github.com/roc-ops/gottp"
)

func main() {
	template := `
<macro>
def to_mbps(data):
    return int(data) // 1000
</macro>

<macro>
def classify(data):
    if data["speed_mbps"] >= 1000:
        data["class"] = "fast"
    else:
        data["class"] = "slow"
    return data
</macro>

<group name="interfaces" macro="classify">
interface {{ interface }} speed {{ speed_mbps | macro("to_mbps") }}
</group>
`

	data := `
interface Gi1 speed 1000000
interface Fa2 speed 100000
`

	compiled, err := gottp.CompileTemplate(template)
	if err != nil {
		log.Fatalf("Failed to compile: %v", err)
	}
	for _, w := range compiled.GetWarnings() {
		log.Printf("warning: %s", w)
	}

	result, err := compiled.Parse(gottp.Inputs{"Default_Input": data}, nil, nil)
	if err != nil {
		log.Fatalf("Failed to parse: %v", err)
	}

	out, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		log.Fatalf("Failed to marshal JSON: %v", err)
	}
	fmt.Println(string(out))
}
