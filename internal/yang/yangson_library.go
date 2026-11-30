package yang

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"github.com/openconfig/goyang/pkg/yang"
)

// This file loads the data model of Python TTP's output function
// validate_yangson (ttp/output/validate_yangson.py), which validates the
// results with the yangson library: a YANG library document (RFC 7895
// ietf-yang-library:modules-state JSON, the only form yangson 1.6.7's
// DataModel reads) names the modules, and the modules are read from a
// directory. TTP generates the library from the directory's .yang files
// when the output gives none (MakeYangsonLibrary).
//
// The files are read through a FileSystem, the caller's sandbox policy.

// FileSystem reads the files a data model is loaded from.
// sandbox.Policy is one.
type FileSystem interface {
	ReadFile(path string) ([]byte, error)
	ReadDir(dir string) ([]fs.DirEntry, error)
}

// PythonError is an exception Python TTP's validate_yangson catches and
// reports in its result (with traceback.format_exc()): Type is the
// exception's class as a traceback's last line names it
// ("yangson.exceptions.SchemaError", "FileNotFoundError") and Message is
// its str().
type PythonError struct {
	Type    string
	Message string
}

// Error is the last line of the exception's traceback.
func (e *PythonError) Error() string {
	if e.Message == "" {
		return e.Type
	}
	return e.Type + ": " + e.Message
}

func yangsonError(class, format string, args ...interface{}) *PythonError {
	return &PythonError{Type: "yangson.exceptions." + class, Message: fmt.Sprintf(format, args...)}
}

// UnsupportedError is a construct of the data model or the instance that
// yangson decides and gottp's port doesn't: the validation fails with it
// rather than return a verdict that may differ from yangson's.
type UnsupportedError struct {
	What string
}

func (e *UnsupportedError) Error() string {
	return "gottp can't decide what yangson does here: " + e.What
}

func unsupported(format string, args ...interface{}) *UnsupportedError {
	return &UnsupportedError{What: fmt.Sprintf(format, args...)}
}

// osError is Python's exception for a file operation on path that failed
// with err: FileNotFoundError and the like, with Python's message.
func osError(err error, path string) *PythonError {
	p := pyStrRepr(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return &PythonError{Type: "FileNotFoundError", Message: "[Errno 2] No such file or directory: " + p}
	case errors.Is(err, fs.ErrPermission):
		return &PythonError{Type: "PermissionError", Message: "[Errno 13] Permission denied: " + p}
	case strings.Contains(err.Error(), "not a directory"):
		return &PythonError{Type: "NotADirectoryError", Message: "[Errno 20] Not a directory: " + p}
	case strings.Contains(err.Error(), "is a directory"):
		return &PythonError{Type: "IsADirectoryError", Message: "[Errno 21] Is a directory: " + p}
	}
	return &PythonError{Type: "OSError", Message: fmt.Sprintf("%v: %s", err, p)}
}

// yangDataKeywords are the statements that contribute nodes to the schema
// tree (validate_yangson.py data_kws): a module with none at its top is
// import-only.
var yangDataKeywords = map[string]bool{
	"augment": true, "container": true, "leaf": true, "leaf-list": true,
	"list": true, "rpc": true, "notification": true, "identity": true,
}

// MakeYangsonLibrary returns the YANG library of the .yang files in dir,
// as Python TTP's _make_library (a copy of yangson's mkylib.py) makes it:
// every module, at the first revision it lists, implemented unless it (or
// a submodule it includes) holds none of yangDataKeywords at its top, with
// the features it and its submodules define. The files are read in name
// order (TTP takes the file system's order).
//
// TTP keeps the modules it has read in module-level variables, so a later
// call also lists the modules of earlier calls' directories; gottp reads
// each directory afresh.
func MakeYangsonLibrary(fsys FileSystem, dir string) (string, error) {
	entries, err := fsys.ReadDir(dir)
	if err != nil {
		return "", osError(err, dir)
	}
	type modRec struct {
		name, rev, namespace string
		importOnly           bool
		features             []string
		includes             [][2]string // name, revision-date ("" for none)
		hasRev               []bool
	}
	type subRec struct {
		rev        string
		importOnly bool
		features   []string
	}
	var mods []*modRec
	modIndex := map[[2]string]int{}
	subs := map[string]*subRec{}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".yang") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, n := range names {
		path := dir + "/" + n
		data, err := fsys.ReadFile(path)
		if err != nil {
			return "", osError(err, path)
		}
		stmts, err := yang.Parse(string(data), path)
		if err != nil || len(stmts) == 0 {
			return "", unsupported("goyang can't parse %s: %v", path, err)
		}
		mst := stmts[0]
		submod := mst.Keyword == "submodule"
		importOnly := true
		rev := ""
		var features []string
		var includes [][2]string
		var hasRev []bool
		namespace, haveNS := "", false
		for _, sst := range mst.SubStatements() {
			switch {
			case rev == "" && sst.Keyword == "revision":
				rev = sst.Argument
			case importOnly && yangDataKeywords[sst.Keyword]:
				importOnly = false
			case sst.Keyword == "feature":
				features = append(features, sst.Argument)
			case submod:
			case sst.Keyword == "namespace":
				namespace, haveNS = sst.Argument, true
			case sst.Keyword == "include":
				rd, has := "", false
				for _, s := range sst.SubStatements() {
					if s.Keyword == "revision-date" {
						rd, has = s.Argument, true
						break
					}
				}
				includes = append(includes, [2]string{sst.Argument, rd})
				hasRev = append(hasRev, has)
			}
		}
		if submod {
			subs[mst.Argument] = &subRec{rev: rev, importOnly: importOnly, features: features}
			continue
		}
		if !haveNS {
			// rec["namespace"] is missing: men["namespace"] =
			// mrec["namespace"] raises KeyError.
			return "", &PythonError{Type: "KeyError", Message: "'namespace'"}
		}
		key := [2]string{mst.Argument, rev}
		rec := &modRec{name: mst.Argument, rev: rev, namespace: namespace, importOnly: importOnly,
			features: features, includes: includes, hasRev: hasRev}
		if i, ok := modIndex[key]; ok {
			mods[i] = rec
		} else {
			modIndex[key] = len(mods)
			mods = append(mods, rec)
		}
	}
	var marr []interface{}
	for _, m := range mods {
		men := orderedJSON{{"name", m.name}, {"revision", m.rev}, {"namespace", m.namespace}}
		fts := append([]string(nil), m.features...)
		impOnly := m.importOnly
		var sarr []interface{}
		for i, inc := range m.includes {
			srec, ok := subs[inc[0]]
			if !ok {
				// TTP prints "Submodule ... not available." and returns 1,
				// which DataModel can't read.
				return "", &PythonError{Type: "TypeError", Message: "the JSON object must be str, bytes or bytearray, not int"}
			}
			if m.hasRev[i] && inc[1] != srec.rev {
				return "", &PythonError{Type: "TypeError", Message: "the JSON object must be str, bytes or bytearray, not int"}
			}
			impOnly = impOnly || srec.importOnly
			fts = append(fts, srec.features...)
			sarr = append(sarr, orderedJSON{{"name", inc[0]}, {"revision", srec.rev}})
		}
		if len(fts) > 0 {
			men = append(men, jsonMember{"feature", fts})
		}
		if len(sarr) > 0 {
			men = append(men, jsonMember{"submodule", sarr})
		}
		ct := "implement"
		if impOnly {
			ct = "import"
		}
		men = append(men, jsonMember{"conformance-type", ct})
		marr = append(marr, men)
	}
	if marr == nil {
		marr = []interface{}{}
	}
	lib := orderedJSON{{"ietf-yang-library:modules-state", orderedJSON{{"module-set-id", ""}, {"module", marr}}}}
	out, err := json.MarshalIndent(lib, "", "  ")
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// jsonMember and orderedJSON write a JSON object with its members in order.
type jsonMember struct {
	key   string
	value interface{}
}

type orderedJSON []jsonMember

func (o orderedJSON) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(m.key)
		b.Write(k)
		b.WriteByte(':')
		v, err := json.Marshal(m.value)
		if err != nil {
			return nil, err
		}
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// yangsonModule is a module (or submodule) the library lists.
type yangsonModule struct {
	name, rev    string
	namespace    *string // the library's namespace member, nil when absent
	implement    bool
	features     []string
	submodules   []*yangsonModule
	main         *yangsonModule // the module a submodule belongs to; itself for a module
	text         string
	stmt         *yang.Statement
	prefix       string
	imports      []yangsonImport
	isSubmodule  bool
	hasDeviation bool
}

type yangsonImport struct {
	name, rev string
	hasRev    bool
}

// YangsonModel is a data model loaded as yangson's DataModel loads it.
type YangsonModel struct {
	ms          *ModuleSet
	v           *Validator
	modules     []*yangsonModule // the library's modules, in order
	byName      map[string]*yangsonModule
	implemented map[string]bool
	sequence    []string // implemented modules in yangson's processing order
	root        *ysNode
	features    map[string]map[string]bool // module -> supported features
	identities  map[ysIdent][]ysIdent       // identity -> its bases
	// hasFeatureEnums is set when an enum or bit has an if-feature.
	hasFeatureEnums bool
}

// LoadYangsonModel loads the data model of library (YANG library JSON
// text), with the modules read from dir, as yangson's DataModel(yltxt,
// mod_path=[dir]) does. An error yangson raises is a *PythonError, which
// Python TTP reports in its result; a model gottp can't load the way
// yangson does is an *UnsupportedError or another error.
func LoadYangsonModel(fsys FileSystem, library, dir string) (*YangsonModel, error) {
	var lib interface{}
	dec := json.NewDecoder(strings.NewReader(library))
	dec.UseNumber()
	if err := dec.Decode(&lib); err != nil {
		return nil, yangsonError("BadYangLibraryData", "%s", jsonErrorMessage(library, err))
	}
	if dec.More() {
		return nil, yangsonError("BadYangLibraryData", "%s", "Extra data")
	}
	m := &YangsonModel{byName: map[string]*yangsonModule{}, implemented: map[string]bool{}}
	missing := func(key string) error {
		return yangsonError("BadYangLibraryData", "missing %s", pyStrRepr(key))
	}
	top, ok := lib.(map[string]interface{})
	if !ok {
		return nil, unsupported("the YANG library is not a JSON object")
	}
	msRaw, ok := top["ietf-yang-library:modules-state"]
	if !ok {
		return nil, missing("ietf-yang-library:modules-state")
	}
	msObj, ok := msRaw.(map[string]interface{})
	if !ok {
		return nil, unsupported("ietf-yang-library:modules-state is not a JSON object")
	}
	modsRaw, ok := msObj["module"]
	if !ok {
		return nil, missing("module")
	}
	mods, ok := modsRaw.([]interface{})
	if !ok {
		return nil, unsupported("the YANG library's module member is not a JSON array")
	}
	str := func(o map[string]interface{}, key string) (string, error) {
		v, ok := o[key]
		if !ok {
			return "", missing(key)
		}
		s, ok := v.(string)
		if !ok {
			return "", unsupported("the YANG library's %s member is not a string", key)
		}
		return s, nil
	}
	ids := map[[2]string]*yangsonModule{}
	for _, item := range mods {
		o, ok := item.(map[string]interface{})
		if !ok {
			return nil, unsupported("a YANG library module entry is not a JSON object")
		}
		name, err := str(o, "name")
		if err != nil {
			return nil, err
		}
		rev, err := str(o, "revision")
		if err != nil {
			return nil, err
		}
		ym := &yangsonModule{name: name, rev: rev}
		ym.main = ym
		if ns, ok := o["namespace"].(string); ok {
			ym.namespace = &ns
		}
		ct, err := str(o, "conformance-type")
		if err != nil {
			return nil, err
		}
		if ct == "implement" {
			if m.implemented[name] {
				return nil, yangsonError("MultipleImplementedRevisions", "%s", name)
			}
			m.implemented[name] = true
			ym.implement = true
		}
		if err := m.readModule(fsys, dir, ym); err != nil {
			return nil, err
		}
		if fl, ok := o["feature"]; ok {
			arr, ok := fl.([]interface{})
			if !ok {
				return nil, unsupported("the YANG library's feature member is not a JSON array")
			}
			for _, f := range arr {
				s, ok := f.(string)
				if !ok {
					return nil, unsupported("a YANG library feature is not a string")
				}
				ym.features = append(ym.features, s)
			}
		}
		if sl, ok := o["submodule"]; ok {
			arr, ok := sl.([]interface{})
			if !ok {
				return nil, unsupported("the YANG library's submodule member is not a JSON array")
			}
			for _, s := range arr {
				so, ok := s.(map[string]interface{})
				if !ok {
					return nil, unsupported("a YANG library submodule entry is not a JSON object")
				}
				sname, err := str(so, "name")
				if err != nil {
					return nil, err
				}
				srev, err := str(so, "revision")
				if err != nil {
					return nil, err
				}
				sm := &yangsonModule{name: sname, rev: srev, main: ym, isSubmodule: true}
				if err := m.readModule(fsys, dir, sm); err != nil {
					return nil, err
				}
				if sm.stmt.Keyword != "submodule" || findSub(sm.stmt, "belongs-to", name) == nil {
					return nil, yangsonError("StatementNotFound", "`belongs-to' in `%s'", sm.stmt.Keyword)
				}
				ym.submodules = append(ym.submodules, sm)
				ids[[2]string{sname, srev}] = sm
			}
		}
		m.modules = append(m.modules, ym)
		m.byName[name] = ym
		ids[[2]string{name, rev}] = ym
	}
	if err := m.processImports(ids); err != nil {
		return nil, err
	}
	if err := m.build(); err != nil {
		return nil, err
	}
	return m, nil
}

// jsonErrorMessage is the message of Python's json.JSONDecodeError for
// text, as near as gottp tells it.
func jsonErrorMessage(text string, err error) string {
	var se *json.SyntaxError
	if errors.As(err, &se) {
		line, col := 1, 1
		for i := 0; i < int(se.Offset)-1 && i < len(text); i++ {
			if text[i] == '\n' {
				line, col = line+1, 1
			} else {
				col++
			}
		}
		return fmt.Sprintf("%s: line %d column %d (char %d)", se.Error(), line, col, se.Offset-1)
	}
	if strings.TrimSpace(text) == "" {
		return "Expecting value: line 1 column 1 (char 0)"
	}
	return err.Error()
}

func findSub(s *yang.Statement, keyword, arg string) *yang.Statement {
	for _, sub := range s.SubStatements() {
		if sub.Keyword == keyword && (arg == "" || sub.Argument == arg) {
			return sub
		}
	}
	return nil
}

// readModule reads ym from dir as yangson's _load_module does: from
// NAME@REVISION.yang, else NAME.yang, the file whose module name (and
// revision, when the library gives one) matches.
func (m *YangsonModel) readModule(fsys FileSystem, dir string, ym *yangsonModule) error {
	for run := 0; run < 2; run++ {
		fn := dir + "/" + ym.name
		if ym.rev != "" && run == 0 {
			fn += "@" + ym.rev
		}
		fn += ".yang"
		data, err := fsys.ReadFile(fn)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
				continue
			}
			return osError(err, fn)
		}
		stmts, err := yang.Parse(string(data), fn)
		if err != nil || len(stmts) == 0 {
			return unsupported("goyang can't parse %s: %v", fn, err)
		}
		st := stmts[0]
		if st.Argument != ym.name {
			continue // ModuleNameMismatch
		}
		if ym.rev != "" {
			if r := findSub(st, "revision", ""); r == nil || r.Argument != ym.rev {
				continue // ModuleRevisionMismatch
			}
		}
		ym.text = string(data)
		ym.stmt = st
		if ym.isSubmodule {
			if bt := findSub(st, "belongs-to", ""); bt != nil {
				if p := findSub(bt, "prefix", ""); p != nil {
					ym.prefix = p.Argument
				}
			}
		} else if p := findSub(st, "prefix", ""); p != nil {
			ym.prefix = p.Argument
		} else {
			return yangsonError("StatementNotFound", "`prefix' in `%s'", st.Keyword)
		}
		for _, sub := range st.SubStatements() {
			switch sub.Keyword {
			case "import":
				imp := yangsonImport{name: sub.Argument}
				if rd := findSub(sub, "revision-date", ""); rd != nil {
					imp.rev, imp.hasRev = rd.Argument, true
				}
				ym.imports = append(ym.imports, imp)
			case "deviation":
				ym.hasDeviation = true
			}
		}
		return nil
	}
	if ym.rev != "" {
		return yangsonError("ModuleNotFound", "%s@%s", ym.name, ym.rev)
	}
	return yangsonError("ModuleNotFound", "%s", ym.name)
}

// processImports checks the imports as yangson's _process_imports does and
// orders the implemented modules: each after those it imports.
func (m *YangsonModel) processImports(ids map[[2]string]*yangsonModule) error {
	if len(m.implemented) == 0 {
		return nil
	}
	deps := map[*yangsonModule]map[*yangsonModule]bool{}
	impby := map[*yangsonModule][]*yangsonModule{}
	var impl []*yangsonModule
	for _, ym := range m.modules {
		if ym.implement {
			impl = append(impl, ym)
			deps[ym] = map[*yangsonModule]bool{}
		}
	}
	all := append([]*yangsonModule(nil), m.modules...)
	for _, ym := range m.modules {
		all = append(all, ym.submodules...)
	}
	for _, ym := range all {
		for _, imp := range ym.imports {
			var target *yangsonModule
			if imp.hasRev {
				target = ids[[2]string{imp.name, imp.rev}]
				if target == nil {
					return yangsonError("ModuleNotRegistered", "%s@%s", imp.name, imp.rev)
				}
			} else {
				for id, t := range ids {
					if id[0] == imp.name && (target == nil || id[1] > target.rev) {
						target = t
					}
				}
				if target == nil {
					return yangsonError("ModuleNotRegistered", "%s", imp.name)
				}
			}
			mm := ym.main
			if mm.implement && target.implement {
				if !deps[mm][target] {
					deps[mm][target] = true
					impby[target] = append(impby[target], mm)
				}
			}
		}
	}
	var free []*yangsonModule
	for _, ym := range impl {
		if len(deps[ym]) == 0 {
			free = append(free, ym)
		}
	}
	if len(free) == 0 {
		return yangsonError("CyclicImports", "")
	}
	for len(free) > 0 {
		nid := free[len(free)-1]
		free = free[:len(free)-1]
		m.sequence = append(m.sequence, nid.name)
		for _, mid := range impby[nid] {
			delete(deps[mid], nid)
			if len(deps[mid]) == 0 {
				free = append(free, mid)
			}
		}
	}
	for _, d := range deps {
		if len(d) > 0 {
			return yangsonError("CyclicImports", "")
		}
	}
	return nil
}

// build loads the modules into goyang and builds the schema tree.
func (m *YangsonModel) build() error {
	ms := NewModuleSet()
	for _, ym := range m.modules {
		if ym.hasDeviation {
			return unsupported("module %s has a deviation statement, which gottp's port of validate_yangson doesn't apply as yangson does", ym.name)
		}
		for _, sm := range ym.submodules {
			if sm.hasDeviation {
				return unsupported("submodule %s has a deviation statement, which gottp's port of validate_yangson doesn't apply as yangson does", sm.name)
			}
			if err := ms.AddModule(sm.name, sm.text); err != nil {
				return err
			}
		}
		if err := ms.AddModule(ym.name, ym.text); err != nil {
			return err
		}
	}
	if err := ms.ProcessAllModules(); err != nil {
		return err
	}
	m.features = map[string]map[string]bool{}
	var names []string
	for _, ym := range m.modules {
		f := map[string]bool{}
		for _, n := range ym.features {
			f[n] = true
			names = append(names, ym.name+":"+n)
		}
		m.features[ym.name] = f
	}
	if names == nil {
		names = []string{}
	}
	ms.SetFeatures(names)
	m.ms = ms
	m.v = NewValidator(ms)
	// yangson's _check_feature_dependences: a supported feature whose
	// if-features don't hold.
	for _, ym := range m.modules {
		mod, ok := ms.mset.Modules[ym.name]
		if !ok {
			continue
		}
		for _, f := range mod.Feature {
			if !m.features[ym.name][f.Name] {
				continue
			}
			for _, iff := range f.IfFeature {
				if iff == nil {
					continue
				}
				switch m.evalFeature(f, iff.Name) {
				case triFalse:
					return yangsonError("FeaturePrerequisiteError", "%s:%s", ym.name, f.Name)
				case triUnknown:
					return unsupported("if-feature %q of feature %s", iff.Name, f.Name)
				}
			}
		}
	}
	m.identityGraph()
	m.hasFeatureEnums = m.scanFeatureEnums()
	return m.buildSchema()
}

// FileError is Python's exception for reading the file path that failed
// with err (FileNotFoundError and the like).
func FileError(err error, path string) *PythonError {
	return osError(err, path)
}
