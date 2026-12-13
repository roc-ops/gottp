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

// engineView(files) → bridge.View: {response, files} as a step returns
// them, files the parser folders of the library's view.
func engineView(_ js.Value, args []js.Value) any {
	if len(args) < 1 {
		return argError(fmt.Errorf("missing argument: files"))
	}
	return stepCall(args[:1], &struct{}{}, func(f bridge.Files) (bridge.Written, []byte, *bridge.Secrets, *bridge.Response) {
		w, r := bridge.View(f)
		return w, nil, nil, r
	})
}

// engineWriteback(files, changes, readsJSON?, optionsJSON?, modules?) →
// bridge.Writeback: changes (path → Uint8Array, at paths of the view) as
// the library's own files to write, and the reads (paths) as the library's
// own files. optionsJSON is bridge.WritebackOptions: the person's answer to
// a refusal, never set by the editor on its own.
func engineWriteback(_ js.Value, args []js.Value) any {
	if len(args) < 2 {
		return argError(fmt.Errorf("missing argument: changes"))
	}
	changes, err := jsFiles(args[1])
	if err != nil {
		return map[string]any{"response": argError(err), "files": js.Null(), "data": js.Null(), "secrets": js.Null()}
	}
	var reads []string
	if len(args) >= 3 && args[2].Type() == js.TypeString && args[2].String() != "" {
		if err := json.Unmarshal([]byte(args[2].String()), &reads); err != nil {
			return map[string]any{"response": argError(fmt.Errorf("reads: %w", err)), "files": js.Null(), "data": js.Null(), "secrets": js.Null()}
		}
	}
	var o bridge.WritebackOptions
	if err := options(args, 3, &o); err != nil {
		return map[string]any{"response": argError(err), "files": js.Null(), "data": js.Null(), "secrets": js.Null()}
	}
	mods, err := jsModules(args, 4)
	if err != nil {
		return map[string]any{"response": argError(err), "files": js.Null(), "data": js.Null(), "secrets": js.Null()}
	}
	o.Modules = mods
	return stepCall(args[:1], &struct{}{}, func(f bridge.Files) (bridge.Written, []byte, *bridge.Secrets, *bridge.Response) {
		w, r := bridge.Writeback(f, changes, o, reads...)
		return w, nil, nil, r
	})
}

// engineLoad(files) → bridge.Load.
func engineLoad(_ js.Value, args []js.Value) any {
	return filesCall(args, bridge.Load)
}

// jsModules reads the optional module folder argument at i: an object of
// "<module>@<revision>.yang" → Uint8Array a person loaded into the editor
// for the parsers bound to a standard YANG model, or nil.
func jsModules(args []js.Value, i int) (bridge.Files, error) {
	if len(args) <= i || args[i].Type() != js.TypeObject {
		return nil, nil
	}
	m, err := jsFiles(args[i])
	if err != nil {
		return nil, fmt.Errorf("modules: %w", err)
	}
	return m, nil
}

// engineTest(files, optionsJSON?, modules?) → bridge.Test.
func engineTest(_ js.Value, args []js.Value) any {
	var opts bridge.TestOptions
	if len(args) >= 2 && args[1].Type() == js.TypeString && args[1].String() != "" {
		if err := json.Unmarshal([]byte(args[1].String()), &opts); err != nil {
			return argError(fmt.Errorf("options: %w", err))
		}
	}
	mods, err := jsModules(args, 2)
	if err != nil {
		return argError(err)
	}
	opts.Modules = mods
	return filesCall(args, func(f bridge.Files) *bridge.Response { return bridge.Test(f, opts) })
}

// engineCheck(files, parserDir, modules?) → bridge.Check.
func engineCheck(_ js.Value, args []js.Value) any {
	if len(args) < 2 {
		return argError(fmt.Errorf("missing argument: parser folder"))
	}
	dir := args[1].String()
	mods, err := jsModules(args, 2)
	if err != nil {
		return argError(err)
	}
	return filesCall(args, func(f bridge.Files) *bridge.Response { return bridge.Check(f, dir, mods) })
}

// engineYANGBindings(files, parserDir, pathsJSON, modules?) →
// bridge.ParserYANGBindings: the node each yang= path binds in the
// modules the parser's gate 2 checks it against (#883).
func engineYANGBindings(_ js.Value, args []js.Value) any {
	if len(args) < 3 {
		return argError(fmt.Errorf("missing arguments: need files, parser folder, paths"))
	}
	dir := args[1].String()
	var paths []string
	if err := json.Unmarshal([]byte(args[2].String()), &paths); err != nil {
		return argError(fmt.Errorf("paths: %w", err))
	}
	mods, err := jsModules(args, 3)
	if err != nil {
		return argError(err)
	}
	return filesCall(args, func(f bridge.Files) *bridge.Response { return bridge.ParserYANGBindings(f, dir, paths, mods) })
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
	mods, err := jsModules(args, 5)
	if err != nil {
		return argError(err)
	}
	return filesCall(args, func(f bridge.Files) *bridge.Response { return bridge.Parse(f, dir, name, text, expectEmpty, mods) })
}

// engineParseInputs(files, parserDir, sampleName, inputs,
// expectEmptyInputsJSON?) → bridge.ParseInputs. inputs is an object of
// input name → Uint8Array; expectEmptyInputsJSON a JSON array of input
// names.
func engineParseInputs(_ js.Value, args []js.Value) any {
	if len(args) < 4 {
		return argError(fmt.Errorf("missing arguments: need files, parser folder, sample name, inputs"))
	}
	dir, name := args[1].String(), args[2].String()
	inputs, err := jsFiles(args[3])
	if err != nil {
		return argError(fmt.Errorf("inputs: %w", err))
	}
	var empty []string
	if len(args) >= 5 && args[4].Type() == js.TypeString && args[4].String() != "" {
		if err := json.Unmarshal([]byte(args[4].String()), &empty); err != nil {
			return argError(fmt.Errorf("expect-empty inputs: %w", err))
		}
	}
	mods, err := jsModules(args, 5)
	if err != nil {
		return argError(err)
	}
	return filesCall(args, func(f bridge.Files) *bridge.Response {
		return bridge.ParseInputs(f, dir, name, inputs, empty, mods)
	})
}

// engineInferSchema(files, parserDir, optionsJSON?) → bridge.InferSchema.
func engineInferSchema(_ js.Value, args []js.Value) any {
	if len(args) < 2 {
		return argError(fmt.Errorf("missing argument: parser folder"))
	}
	dir := args[1].String()
	var opts bridge.InferOptions
	if len(args) >= 3 && args[2].Type() == js.TypeString && args[2].String() != "" {
		if err := json.Unmarshal([]byte(args[2].String()), &opts); err != nil {
			return argError(fmt.Errorf("options: %w", err))
		}
	}
	return filesCall(args, func(f bridge.Files) *bridge.Response { return bridge.InferSchema(f, dir, opts) })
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

// jsWritten copies files a step returns into a JavaScript object of path →
// Uint8Array.
func jsWritten(files bridge.Written) js.Value {
	obj := js.Global().Get("Object").New()
	for _, f := range files {
		obj.Set(f.Path, jsU8(f.Data))
	}
	return obj
}

func jsU8(b []byte) js.Value {
	a := js.Global().Get("Uint8Array").New(len(b))
	js.CopyBytesToJS(a, b)
	return a
}

// jsSecrets is an anonymization's originals and reverse mapping, or null.
// They hold real values: the editor keeps them in its key store only. A
// mapping that can't be encoded is an error (never an empty mapping).
func jsSecrets(s *bridge.Secrets) (any, error) {
	if s == nil {
		return js.Null(), nil
	}
	m, err := s.MappingJSON()
	if err != nil {
		return nil, err
	}
	return map[string]any{"originals": jsWritten(s.Originals), "mapping": m}, nil
}

// options decodes the JSON options string at args[i] into v; a missing or
// empty one leaves v as it is.
func options(args []js.Value, i int, v any) error {
	if len(args) > i && args[i].Type() == js.TypeString && args[i].String() != "" {
		if err := json.Unmarshal([]byte(args[i].String()), v); err != nil {
			return fmt.Errorf("options: %w", err)
		}
	}
	return nil
}

// stepCall wraps a step taking the files and JSON options: it returns
// {response: JSON string, files: object of path → Uint8Array or null,
// data: Uint8Array or null, secrets: {originals, mapping} or null}.
func stepCall(args []js.Value, opts any, call func(bridge.Files) (bridge.Written, []byte, *bridge.Secrets, *bridge.Response)) any {
	fail := func(err error) any {
		return map[string]any{"response": argError(err), "files": js.Null(), "data": js.Null(), "secrets": js.Null()}
	}
	if len(args) < 1 {
		return fail(fmt.Errorf("missing argument: files"))
	}
	if err := options(args, 1, opts); err != nil {
		return fail(err)
	}
	f, err := jsFiles(args[0])
	if err != nil {
		return fail(err)
	}
	w, data, sec, resp := call(f)
	secrets, err := jsSecrets(sec)
	if err != nil {
		// Nothing goes back: no file to write, no data to hand out, and
		// no secret, so the step writes nothing.
		return fail(err)
	}
	out := map[string]any{"response": resp.JSON(), "files": js.Null(), "data": js.Null(), "secrets": secrets}
	if w != nil {
		out["files"] = jsWritten(w)
	}
	if data != nil {
		out["data"] = jsU8(data)
	}
	return out
}

// engineApprove(files, optionsJSON, modules?) → bridge.Approve.
func engineApprove(_ js.Value, args []js.Value) any {
	var o bridge.ApproveOptions
	mods, err := jsModules(args, 2)
	if err != nil {
		return map[string]any{"response": argError(err), "files": js.Null(), "data": js.Null(), "secrets": js.Null()}
	}
	o.Modules = mods
	return stepCall(args, &o, func(f bridge.Files) (bridge.Written, []byte, *bridge.Secrets, *bridge.Response) {
		w, r := bridge.Approve(f, o)
		return w, nil, nil, r
	})
}

// engineGuard(files, optionsJSON) → bridge.Guard.
func engineGuard(_ js.Value, args []js.Value) any {
	var o bridge.GuardOptions
	if err := options(args, 1, &o); err != nil {
		return argError(err)
	}
	return filesCall(args, func(f bridge.Files) *bridge.Response { return bridge.Guard(f, o) })
}

// engineGuardAccept(files, optionsJSON) → bridge.GuardAccept.
func engineGuardAccept(_ js.Value, args []js.Value) any {
	var o bridge.AcceptOptions
	return stepCall(args, &o, func(f bridge.Files) (bridge.Written, []byte, *bridge.Secrets, *bridge.Response) {
		w, r := bridge.GuardAccept(f, o)
		return w, nil, nil, r
	})
}

// engineAnonymize(files, optionsJSON) → bridge.Anonymize.
func engineAnonymize(_ js.Value, args []js.Value) any {
	var o bridge.AnonymizeOptions
	return stepCall(args, &o, func(f bridge.Files) (bridge.Written, []byte, *bridge.Secrets, *bridge.Response) {
		w, s, r := bridge.Anonymize(f, o)
		return w, nil, s, r
	})
}

// engineZipExport(files, optionsJSON) → bridge.ZipExport; data is the zip.
func engineZipExport(_ js.Value, args []js.Value) any {
	var o bridge.ZipExportOptions
	return stepCall(args, &o, func(f bridge.Files) (bridge.Written, []byte, *bridge.Secrets, *bridge.Response) {
		z, s, r := bridge.ZipExport(f, o)
		return nil, z, s, r
	})
}

// engineExportReports(files, optionsJSON) → bridge.ExportReports; data is
// the failure reports file.
func engineExportReports(_ js.Value, args []js.Value) any {
	var o bridge.ReportExportOptions
	return stepCall(args, &o, func(f bridge.Files) (bridge.Written, []byte, *bridge.Secrets, *bridge.Response) {
		d, s, r := bridge.ExportReports(f, o)
		return nil, d, s, r
	})
}

// engineSaveGenerated(files, optionsJSON) → bridge.SaveGenerated.
func engineSaveGenerated(_ js.Value, args []js.Value) any {
	var o bridge.GeneratedOptions
	return stepCall(args, &o, func(f bridge.Files) (bridge.Written, []byte, *bridge.Secrets, *bridge.Response) {
		w, r := bridge.SaveGenerated(f, o)
		return w, nil, nil, r
	})
}

// engineApproveTemplate(files, optionsJSON, modules?) → bridge.ApproveTemplate.
func engineApproveTemplate(_ js.Value, args []js.Value) any {
	var o bridge.ApproveTemplateOptions
	mods, err := jsModules(args, 2)
	if err != nil {
		return map[string]any{"response": argError(err), "files": js.Null(), "data": js.Null(), "secrets": js.Null()}
	}
	o.Modules = mods
	return stepCall(args, &o, func(f bridge.Files) (bridge.Written, []byte, *bridge.Secrets, *bridge.Response) {
		w, r := bridge.ApproveTemplate(f, o)
		return w, nil, nil, r
	})
}

// engineSampleHardware(files, optionsJSON) → bridge.SampleHardware.
func engineSampleHardware(_ js.Value, args []js.Value) any {
	var o bridge.SampleHardwareOptions
	return stepCall(args, &o, func(f bridge.Files) (bridge.Written, []byte, *bridge.Secrets, *bridge.Response) {
		w, r := bridge.SampleHardware(f, o)
		return w, nil, nil, r
	})
}

// engineExportBundle(files, optionsJSON, modules?) → bridge.ExportBundle; data is the
// bundle zip, files the publication records to write.
func engineExportBundle(_ js.Value, args []js.Value) any {
	var o bridge.BundleExportOptions
	mods, err := jsModules(args, 2)
	if err != nil {
		return map[string]any{"response": argError(err), "files": js.Null(), "data": js.Null(), "secrets": js.Null()}
	}
	o.Modules = mods
	return stepCall(args, &o, func(f bridge.Files) (bridge.Written, []byte, *bridge.Secrets, *bridge.Response) {
		w, z, r := bridge.ExportBundle(f, o)
		return w, z, nil, r
	})
}

// engineAddSample(files, optionsJSON) → bridge.AddSample.
func engineAddSample(_ js.Value, args []js.Value) any {
	var o bridge.AddSampleOptions
	return stepCall(args, &o, func(f bridge.Files) (bridge.Written, []byte, *bridge.Secrets, *bridge.Response) {
		w, r := bridge.AddSample(f, o)
		return w, nil, nil, r
	})
}

// engineNewParser(files, optionsJSON) → bridge.NewParser.
func engineNewParser(_ js.Value, args []js.Value) any {
	var o bridge.NewParserOptions
	return stepCall(args, &o, func(f bridge.Files) (bridge.Written, []byte, *bridge.Secrets, *bridge.Response) {
		w, r := bridge.NewParser(f, o)
		return w, nil, nil, r
	})
}

// engineInit(optionsJSON) → bridge.Init: {response, files}.
func engineInit(_ js.Value, args []js.Value) any {
	var o bridge.InitOptions
	if err := options(args, 0, &o); err != nil {
		return map[string]any{"response": argError(err), "files": js.Null()}
	}
	w, r := bridge.Init(o)
	out := map[string]any{"response": r.JSON(), "files": js.Null()}
	if w != nil {
		out["files"] = jsWritten(w)
	}
	return out
}

// engineNewKey() → bridge.NewKey.
func engineNewKey(_ js.Value, _ []js.Value) any {
	return bridge.NewKey().JSON()
}

// engineReadKey(Uint8Array) → bridge.ReadKey.
func engineReadKey(_ js.Value, args []js.Value) any {
	if len(args) < 1 {
		return argError(fmt.Errorf("missing argument: key file"))
	}
	b, err := jsBytes(args[0])
	if err != nil {
		return argError(fmt.Errorf("key file: %w", err))
	}
	return bridge.ReadKey(b).JSON()
}

// engineKeyFile(hexKey) → {response, data: the key file's bytes or null}.
func engineKeyFile(_ js.Value, args []js.Value) any {
	if len(args) < 1 {
		return map[string]any{"response": argError(fmt.Errorf("missing argument: key")), "data": js.Null()}
	}
	b, r := bridge.KeyFile(args[0].String())
	out := map[string]any{"response": r.JSON(), "data": js.Null()}
	if b != nil {
		out["data"] = jsU8(b)
	}
	return out
}
