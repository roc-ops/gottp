// Command python-api shows gottp's Python-style API, which works as
// Python TTP's ttp class does.
package main

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"github.com/roc-ops/gottp"
)

const template = `
<group name="interfaces">
interface {{ interface | upper_first }}
 ip address {{ ip }}/{{ mask }}
</group>
`

func main() {
	// ttp()
	parser := gottp.NewParser()

	// add_function(fun, scope="match", name="upper_first"): add functions
	// before the templates that call them.
	err := parser.AddFunction(func(v interface{}, _ []string, _ map[string]interface{}) (interface{}, error) {
		s := v.(string)
		return strings.ToUpper(s[:1]) + s[1:], nil
	}, "match", "upper_first")
	if err != nil {
		log.Fatal(err)
	}

	// add_template(template): add templates before their inputs.
	if err := parser.AddTemplate(template); err != nil {
		log.Fatalf("Failed to add template: %v", err)
	}

	// add_input(data): the data comes first, then the input name. As in
	// TTP, a file or directory path is read too.
	if err := parser.AddInput("interface loopback0\n ip address 192.168.0.1/24\n", gottp.DefaultInputName); err != nil {
		log.Fatal(err)
	}
	if err := parser.Parse(); err != nil {
		log.Fatalf("Failed to parse: %v", err)
	}
	fmt.Printf("Result 1: %v\n", parser.Result())

	// set_input replaces the inputs; results add up until clear_result.
	if err := parser.SetInput("interface vlan100\n ip address 10.0.0.1/24\n", nil); err != nil {
		log.Fatal(err)
	}
	if err := parser.Parse(); err != nil {
		log.Fatalf("Failed to parse: %v", err)
	}
	fmt.Printf("Result 2: %v\n", parser.Result())

	// result(structure="flat_list") and result(format="json")
	flat, err := parser.ResultWithOptions(&gottp.ResultOptions{Structure: "flat_list"})
	if err != nil {
		log.Fatal(err)
	}
	b, _ := json.Marshal(flat)
	fmt.Printf("Flat list: %s\n", b)
	formatted, err := parser.ResultWithOptions(&gottp.ResultOptions{Format: "json"})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("JSON:\n%s\n", formatted.([]interface{})[0])

	parser.ClearResult()
	parser.ClearInput()
}
