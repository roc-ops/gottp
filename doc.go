// Package gottp is a Go implementation of the Template Text Parser (TTP)
// library.
//
// GoTTP parses semi-structured text with templates and returns the
// extracted data as Go maps and slices. It reads Python TTP 0.10.1
// templates, and most give the same results; the known differences are
// listed in test/comparison/KNOWN_DIFFERENCES.md in the repository.
//
// # Quick Start
//
//	package main
//
//	import (
//		"fmt"
//		"log"
//
//		"github.com/roc-ops/gottp"
//	)
//
//	func main() {
//		template := `
//	<group name="interfaces">
//	interface {{ interface }}
//	 ip address {{ ip }}/{{ mask }}
//	</group>
//	`
//
//		compiled, err := gottp.CompileTemplate(template)
//		if err != nil {
//			log.Fatal(err)
//		}
//		for _, w := range compiled.GetWarnings() {
//			log.Println("warning:", w)
//		}
//
//		data := `
//	interface Loopback0
//	 ip address 192.168.0.1/24
//	!`
//
//		// Parse can be called repeatedly, and concurrently, without a reset.
//		result, err := compiled.Parse(gottp.Inputs{"Default_Input": data}, nil, nil)
//		if err != nil {
//			log.Fatal(err)
//		}
//		fmt.Printf("%+v\n", result)
//		// [map[interfaces:map[interface:Loopback0 ip:192.168.0.1 mask:24]]]
//	}
//
// Parse returns a list with one item per input. With
// <template results="per_template"> it returns the merged dict instead.
//
// # Warnings
//
// CompileTemplate returns an error for a template it can't use (malformed
// XML, a broken function call, a regex RE2 can't compile). Other problems,
// such as an unknown function name or a TTP function gottp doesn't support,
// are compile warnings: read them with CompiledTemplate.GetWarnings.
//
// # Stateless Design
//
// A CompiledTemplate holds no parse state. Parse takes all its inputs as
// arguments, so a template can be parsed repeatedly without a reset and
// from several goroutines at once.
//
// # Template Syntax
//
// GoTTP uses Python TTP's template syntax. Templates are XML-like text with
// these tags:
//
//   - <template>: root container (optional)
//   - <group>: pattern matching group
//   - <input>: input data source configuration
//   - <output>: output functions and formatters
//   - <vars>: template variables
//   - <lookup>: lookup tables
//   - <macro>: macro function definitions
//   - <extend>: template extension
//   - <doc>: documentation text
//
// # Pattern Matching
//
// Patterns use double curly braces to define variables:
//
//	interface {{ interface }}
//	 ip address {{ ip }}/{{ mask }}
//
// A variable can take a pattern name (IP, MAC, ORPHRASE, ...) and functions:
//
//	{{ ip | IP }}
//	{{ description | ORPHRASE }}
//	{{ mtu | to_int }}
//
// An indented template line matches only the same indent, and greedy
// captures keep trailing whitespace, as in Python TTP. Regexes are read as
// Python regexes and run on Go's RE2 engine, so backreferences and
// lookaround are compile errors.
//
// # Macros
//
// Supported macro languages:
//
//   - Starlark (the default): a <macro> with no language attribute runs as
//     Starlark, with Python built-ins and some Python-only syntax added, so
//     most Python TTP macros run unchanged. The _ttp_ dict is empty.
//   - JavaScript: language="javascript", using the goja runtime.
//   - Python: gottp doesn't run language="python" macros: the template
//     compiles with a warning, and a parse that calls one fails with
//     ErrPythonMacro, as does a call of a macro no block defines while the
//     template has a Python block. Leave the language attribute off to run
//     the macro as Starlark.
//
// Go functions can be registered as macros with CompileOptions.Functions.
//
// Example:
//
//	<macro>
//	def process_data(data):
//	    return data.upper()
//	</macro>
//
// # Custom Functions
//
// CompileTemplateWithOptions and ParseOptions.Functions register Go match,
// group, input, output and macro functions. ParseOptions.Functions take
// precedence over CompileOptions.Functions, which take precedence over the
// built-in functions.
//
// # YANG Validation
//
// A group with a yang="module:path/to/list" attribute is validated against
// the modules in ParseOptions.YANGModules by ParseWithValidation. Parse does
// not validate, and ParseStream refuses such a template when YANGModules is
// set. A record or list entry without its list's key is a warning, one per
// list and key, unless ParseOptions.YANGStrictListKeys makes it an error,
// and so is a repeated key or unique value in a list inside a record. A when
// is evaluated with an XPath subset, an if-feature against
// YANGModules.Features when set; a condition gottp can't evaluate leaves its
// node unrequired.
//
// # Saving Compiled Templates
//
// SaveCompiledTemplate and LoadCompiledTemplate save a compiled template as
// gob, JSON or YAML bytes, for example to embed with go:embed.
//
// # Templates From an Untrusted Source
//
// As in Python TTP, a template can read files (<extend>, include=,
// <input url=...>, a group's input=), write them (returner="file"), send
// packets (returner="syslog") and print (returner="terminal"). For
// template text from an untrusted source, compile with
// CompileOptions.Sandbox (the Python-style API: ParserOptions.Sandbox),
// which fails the compile, with an error matching ErrSandbox, on any side
// effect, and load saved bytes from such a source with
// LoadCompiledTemplateWithOptions. Without it gottp does what TTP does.
// Sandbox also bounds what such a template may take from the host
// (MacroLimits): each macro call's steps and time, the whole parse's time
// (30 s), and the values its macros' built-ins make, 1 GiB by default
// (MacroLimits.ParseAlloc, the parse's own budget), which also bounds the
// compile's <vars> and <lookup> bodies. A parse that goes over it fails
// with an error matching ErrMemoryLimit and ErrSandbox.
//
// # Examples
//
// See the examples/ directory in the repository for complete programs.
package gottp
