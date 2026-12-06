package library_test

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"sort"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/library"
)

// A consumer holds the captured output of some commands from one device,
// keyed by full command, and the device's platform and software version. It
// asks the library which parsers it can run, builds each one's inputs and
// parses them.
func ExampleLibrary_ParsersFor() {
	lib, err := library.Load(os.DirFS("../testdata/multi-input-library"))
	if err != nil {
		log.Fatal(err)
	}
	captures := map[string]string{
		"show interfaces brief": "Gi0/0 192.0.2.1 up\n",
		"show version":          "Example OS Software, Version 1.2(3)A\nlab-rtr-alpha uptime is 3 days\n",
	}
	have := make([]string, 0, len(captures))
	for cmd := range captures {
		have = append(have, cmd)
	}
	sort.Strings(have)

	for _, p := range lib.ParsersFor("Example OS", "1.2(3)A", have) {
		inputs, err := p.InputsFrom(captures)
		if err != nil {
			log.Fatal(err)
		}
		ct, err := gottp.CompileTemplateWithOptions(string(p.Template), &gottp.CompileOptions{Sandbox: true})
		if err != nil {
			log.Fatal(err)
		}
		out, err := ct.Parse(inputs, nil, nil)
		if err != nil {
			log.Fatal(err)
		}
		data, err := json.Marshal(out)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("%s (%s): %s\n", p.Dir, p.Manifest.Title(), data)
	}
	// Output:
	// example-os/1-2-3-a/interfaces-with-version (interfaces with version): [{"interfaces":[{"ip":"192.0.2.1","name":"Gi0/0","status":"up"}]},{"ver":{"dev":"lab-rtr-alpha","uptime":"3 days","version":"1.2(3)A"}}]
	// example-os/1-2-3-a/show-version (show version): [{"ver":{"version":"1.2(3)A"}}]
}
