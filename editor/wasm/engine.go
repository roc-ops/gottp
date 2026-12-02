package main

// The engine's parser library calls, exported to JavaScript. Each takes the
// files as a JavaScript object of library-relative path → Uint8Array and
// returns the bridge.Response as a JSON string; package bridge does the
// work and holds its tests.

import (
	"encoding/json"
	"fmt"
	"syscall/js"

	"github.com/roc-ops/gottp/editor/wasm/bridge"
)

// jsFiles copies a JavaScript object of path → Uint8Array into Go.
func jsFiles(v js.Value) (bridge.Files, error) {
	if v.Type() != js.TypeObject {
		return nil, fmt.Errorf("files: want an object of path → Uint8Array")
	}
	keys := js.Global().Get("Object").Call("keys", v)
	out := make(bridge.Files, keys.Length())
	for i := 0; i < keys.Length(); i++ {
		k := keys.Index(i).String()
		b, err := jsBytes(v.Get(k))
		if err != nil {
			return nil, fmt.Errorf("files[%q]: %w", k, err)
		}
		out[k] = b
	}
	return out, nil
}

// jsBytes copies a Uint8Array into Go.
func jsBytes(v js.Value) ([]byte, error) {
	if !v.InstanceOf(js.Global().Get("Uint8Array")) {
		return nil, fmt.Errorf("want a Uint8Array")
	}
	b := make([]byte, v.Get("length").Int())
	js.CopyBytesToGo(b, v)
	return b, nil
}

func argError(err error) any {
	return (&bridge.Response{Error: err.Error()}).JSON()
}

// filesCall wraps a call that takes the files as its first argument.
func filesCall(args []js.Value, call func(bridge.Files) *bridge.Response) any {
	if len(args) < 1 {
		return argError(fmt.Errorf("missing argument: files"))
	}
	f, err := jsFiles(args[0])
	if err != nil {
		return argError(err)
	}
	return call(f).JSON()
}

// engineLoad(files) → bridge.Load.
func engineLoad(_ js.Value, args []js.Value) any {
	return filesCall(args, bridge.Load)
}

// engineInfo(files) → bridge.Info.
func engineInfo(_ js.Value, args []js.Value) any {
	return filesCall(args, bridge.Info)
}

// engineDigest(files) → bridge.Digest.
func engineDigest(_ js.Value, args []js.Value) any {
	return filesCall(args, bridge.Digest)
}

// engineTest(files, optionsJSON?) → bridge.Test.
func engineTest(_ js.Value, args []js.Value) any {
	var opts bridge.TestOptions
	if len(args) >= 2 && args[1].Type() == js.TypeString && args[1].String() != "" {
		if err := json.Unmarshal([]byte(args[1].String()), &opts); err != nil {
			return argError(fmt.Errorf("options: %w", err))
		}
	}
	return filesCall(args, func(f bridge.Files) *bridge.Response { return bridge.Test(f, opts) })
}

// engineCheck(files, parserDir) → bridge.Check.
func engineCheck(_ js.Value, args []js.Value) any {
	if len(args) < 2 {
		return argError(fmt.Errorf("missing argument: parser folder"))
	}
	dir := args[1].String()
	return filesCall(args, func(f bridge.Files) *bridge.Response { return bridge.Check(f, dir) })
}

// engineParse(files, parserDir, sampleName, sampleText, expectEmpty) →
// bridge.Parse. sampleText is a Uint8Array.
func engineParse(_ js.Value, args []js.Value) any {
	if len(args) < 4 {
		return argError(fmt.Errorf("missing arguments: need files, parser folder, sample name, sample text"))
	}
	dir, name := args[1].String(), args[2].String()
	text, err := jsBytes(args[3])
	if err != nil {
		return argError(fmt.Errorf("sample text: %w", err))
	}
	expectEmpty := len(args) >= 5 && args[4].Truthy()
	return filesCall(args, func(f bridge.Files) *bridge.Response { return bridge.Parse(f, dir, name, text, expectEmpty) })
}

// engineImportZip(zip Uint8Array) → {response: JSON string, files: object of
// path → Uint8Array, or null when nothing was imported}.
func engineImportZip(_ js.Value, args []js.Value) any {
	if len(args) < 1 {
		return map[string]any{"response": argError(fmt.Errorf("missing argument: zip")), "files": js.Null()}
	}
	data, err := jsBytes(args[0])
	if err != nil {
		return map[string]any{"response": argError(fmt.Errorf("zip: %w", err)), "files": js.Null()}
	}
	files, resp := bridge.ImportZip(data)
	if files == nil {
		return map[string]any{"response": resp.JSON(), "files": js.Null()}
	}
	obj := js.Global().Get("Object").New()
	u8 := js.Global().Get("Uint8Array")
	for p, b := range files {
		a := u8.New(len(b))
		js.CopyBytesToJS(a, b)
		obj.Set(p, a)
	}
	return map[string]any{"response": resp.JSON(), "files": obj}
}
