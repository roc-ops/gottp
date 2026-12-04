package parser

import (
	"sort"
	"strings"

	"github.com/roc-ops/gottp"
)

// DefaultInput is the input name a single-command parser's capture is parsed
// under: the engine's default input, which a template with no input=
// attribute reads.
const DefaultInput = "Default_Input"

// MissingCapturesError is InputsFrom's error when the captures lack a command
// the parser reads.
type MissingCapturesError struct {
	// Dir is the parser's folder.
	Dir string
	// Commands are the missing full commands, sorted.
	Commands []string
}

func (e *MissingCapturesError) Error() string {
	q := make([]string, len(e.Commands))
	for i, c := range e.Commands {
		q[i] = `"` + c + `"`
	}
	noun := "command"
	if len(q) > 1 {
		noun = "commands"
	}
	return "parser " + e.Dir + " has no capture of " + noun + " " + strings.Join(q, ", ") + ": give the captured output of every command it reads"
}

// InputsFrom builds the Inputs map for p from captures keyed by full command.
//
// For a single-command parser the map holds one input, DefaultInput, with the
// capture of the manifest's Command. For a multi-input parser it holds each
// declared input's name (Manifest.Inputs) with the capture of that input's
// command, the names the template's input= attributes route by. Commands
// match exactly as the manifest writes them, as Library.ParsersFor matches
// them; an empty capture is a command that printed nothing and is kept.
// Captures of commands p doesn't read are ignored. When a command p reads has
// no capture it returns a *MissingCapturesError naming every missing command.
//
// The map is what (*gottp.CompiledTemplate).Parse takes, the template
// compiled from p.Template (with gottp.CompileOptions.Sandbox, as the gates
// compile it). InputsFrom only builds the map: it doesn't parse or run the
// gates (see Parse and ParseInputs for those).
func (p *Parser) InputsFrom(captures map[string]string) (gottp.Inputs, error) {
	m := &p.Manifest
	if !m.MultiInput() {
		text, ok := captures[m.Command]
		if !ok {
			return nil, &MissingCapturesError{Dir: p.Dir, Commands: []string{m.Command}}
		}
		return gottp.Inputs{DefaultInput: text}, nil
	}
	in := make(gottp.Inputs, len(m.Inputs))
	var missing []string
	for name, cmd := range m.Inputs {
		text, ok := captures[cmd]
		if !ok {
			missing = append(missing, cmd)
			continue
		}
		in[name] = text
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return nil, &MissingCapturesError{Dir: p.Dir, Commands: missing}
	}
	return in, nil
}
