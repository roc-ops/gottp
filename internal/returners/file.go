// Package returners holds Python TTP 0.10.1's file and syslog returners
// (ttp/returners/file_returner.py and syslog_returner.py), which an
// <output returner=...> runs on the output's value.
package returners

import (
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/roc-ops/gottp/internal/functions/output"
	"github.com/roc-ops/gottp/internal/pymethod"
	"github.com/roc-ops/gottp/internal/sandbox"
)

// Supported reports whether this build can write files and send syslog
// messages: js/wasm (the editor, in a browser) has no filesystem and no
// UDP, so there the file and syslog returners do nothing.
const Supported = runtime.GOOS != "js"

// ctimeLayout is TTP's ctime, time.strftime("%Y-%m-%d_%H-%M-%S").
const ctimeLayout = "2006-01-02_15-04-05"

// FileOutput is what the file returner reads about its output.
type FileOutput struct {
	// Name is the output's name attribute; nil when it has none (TTP's
	// None).
	Name interface{}
	// Vars are the variables filename's {name} fields name: TTP's
	// _ttp_["vars"], the variables of the last input parsed.
	Vars map[string]interface{}
	// Now is when the output ran, for the default filename.
	Now time.Time
}

// File is Python TTP's file returner: it writes value to url/filename.
//
//   - url defaults to "./Output/" and is created when it doesn't exist,
//     with os.mkdir, so its parent must exist;
//   - filename's {name} fields are filled from the variables, as
//     filename.format(**vars); when that fails (a name no variable has) the
//     filename is kept as written, as TTP logs the error and keeps it;
//   - without filename (or with filename=""), the file is
//     "<output name>_output_<%Y-%m-%d_%H-%M-%S>.txt"; an output with no
//     name then fails, as TTP's None + "_" raises TypeError;
//   - an excel Workbook is saved, with ".xlsx" added to the path when it
//     doesn't end with it;
//   - any other value is written as text: a string as it is, anything else
//     as Python's str(value) (dict keys sorted: Go maps keep no insertion
//     order). The text is UTF-8, and on
//     Windows each "\n" is written as "\r\n", as Python's text mode does.
//
// The filename's strftime directives were applied when the output started
// (see Strftime).
//
// An enabled policy (the Sandbox option) refuses the write, before
// anything else.
func File(p sandbox.Policy, value interface{}, kwargs map[string]interface{}, out FileOutput) error {
	p = p.For(`returner="file" writes a file`)
	if err := p.Check(); err != nil {
		return err
	}
	url := "./Output/"
	if u, ok := kwargs["url"]; ok {
		s, isStr := u.(string)
		if !isStr {
			return fmt.Errorf("returner=\"file\": url must be a string, not %s", output.PyTypeName(u))
		}
		url = s
	}
	fn, hasFilename := kwargs["filename"]
	var filename string
	if hasFilename {
		s, isStr := fn.(string)
		if !isStr {
			return fmt.Errorf("returner=\"file\": filename must be a string, not %s", output.PyTypeName(fn))
		}
		filename = s
		if f, err := pymethod.FormatKeywords(s, out.Vars); err == nil {
			filename = f
		}
	} else {
		filename = "output_" + out.Now.Format(ctimeLayout) + ".txt"
	}
	if output.PythonFalsy(fn) {
		name, ok := out.Name.(string)
		if !ok {
			return fmt.Errorf("returner=\"file\": an output without filename needs a name (Python TTP raises TypeError: unsupported operand type(s) for +: 'NoneType' and 'str')")
		}
		filename = name + "_" + filename
	}
	if _, err := p.Stat(url); err != nil {
		if err := p.Mkdir(url, 0o777); err != nil {
			return fmt.Errorf("returner=\"file\": %w", err)
		}
	}
	path := PathJoin(url, filename)
	if wb, ok := value.(output.Workbook); ok {
		if !strings.HasSuffix(path, ".xlsx") {
			path += ".xlsx"
		}
		if err := wb.SaveXLSX(path); err != nil {
			return fmt.Errorf("returner=\"file\": %w", err)
		}
		return nil
	}
	text := pymethod.StrOrdered(value, output.KeyOrderOf(kwargs).Func())
	if runtime.GOOS == "windows" {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	if err := p.WriteFile(path, []byte(text), 0o666); err != nil {
		return fmt.Errorf("returner=\"file\": %w", err)
	}
	return nil
}

// PathJoin is Python's os.path.join(a, b) on POSIX: an absolute b replaces
// a, and a "/" is added between them unless a is empty or ends with one.
// The excel formatter finds the workbook to update with it.
func PathJoin(a, b string) string {
	sep := "/"
	if runtime.GOOS == "windows" {
		sep = `\`
	}
	switch {
	case strings.HasPrefix(b, "/") || strings.HasPrefix(b, sep):
		return b
	case a == "" || strings.HasSuffix(a, "/") || strings.HasSuffix(a, sep):
		return a + b
	}
	return a + sep + b
}
