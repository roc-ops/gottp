package yang

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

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

// Error is the last line of the exception's traceback, as
// traceback.format_exc().strip().splitlines()[-1] gives it.
func (e *PythonError) Error() string {
	s := e.Type
	if e.Message != "" {
		s += ": " + e.Message
	}
	s = strings.TrimFunc(s, isPySpace)
	if i := strings.LastIndexFunc(s, isPyLineBreak); i >= 0 {
		_, size := utf8.DecodeRuneInString(s[i:])
		s = s[i+size:]
	}
	return s
}

// isPyLineBreak reports whether str.splitlines() splits at r.
func isPyLineBreak(r rune) bool {
	switch r {
	case '\n', '\r', '\v', '\f', 0x1c, 0x1d, 0x1e, 0x85, 0x2028, 0x2029:
		return true
	}
	return false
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

// ysUnicodeVersion is the Unicode version of Go's unicode tables that the
// port of Python's Unicode handling (str.isspace, decimal digits, the
// translation of yangson's patterns to RE2: \d, \w, \s, categories) was
// checked against: Python 3.12's unicodedata.unidata_version, which
// TestPyUnicodeTables and TestYangsonPatternsOracle compare with.
const ysUnicodeVersion = "15.0.0"

// checkUnicodeVersion fails when Go's Unicode tables (goVersion, which is
// unicode.Version) aren't ysUnicodeVersion: a character whose properties
// changed could get another verdict than yangson's, so validate_yangson
// refuses to run rather than risk it.
func checkUnicodeVersion(goVersion string) error {
	if goVersion != ysUnicodeVersion {
		return unsupported("gottp was built with Go's Unicode %s tables, and validate_yangson's port of Python's Unicode handling was checked against Unicode %s (Python 3.12); build gottp with a Go whose unicode.Version is %s", goVersion, ysUnicodeVersion, ysUnicodeVersion)
	}
	return nil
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

// YangsonOptions are where a data model departs from Python TTP's
// validate_yangson (and yangson) for RFC 7950's sake. The zero value is
// validate_yangson's behaviour, which the validate_yangson output keeps.
type YangsonOptions struct {
	// RFC7950 makes two departures, both of them places where TTP and
	// yangson break RFC 7950 and so reject valid standard models' data:
	//
	//   - MakeYangsonLibraryWith implements a module whose data nodes all
	//     come from a top-level uses (or a choice, anydata, anyxml or
	//     deviation), as every OpenConfig model's do, and a module whose
	//     submodule has data. TTP's _make_library lists such a module
	//     import-only, so its data is unknown (RawMemberError).
	//   - In a when or must, "=" and "!=" between an identityref node and
	//     a literal written with a prefix ('ianaift:ethernetCsmacd')
	//     compare identities: the prefix is resolved in the module the
	//     expression is written in (RFC 7950 9.10.3 and 6.4.1), so it
	//     matches the RFC 7951 value "iana-if-type:ethernetCsmacd".
	//     yangson compares the two strings, which never match.
	RFC7950 bool
}

// yangRFC7950DataKeywords add, to yangDataKeywords, the other statements
// that put data nodes in the schema tree from a module's top: a uses's
// grouping's, a choice's, anydata and anyxml. A deviation changes the
// schema tree too, and yangson applies only an implemented module's.
var yangRFC7950DataKeywords = map[string]bool{
	"uses": true, "choice": true, "anydata": true, "anyxml": true, "deviation": true,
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
	return MakeYangsonLibraryWith(fsys, dir, YangsonOptions{})
}

// MakeYangsonLibraryWith is MakeYangsonLibrary with opts. With
// opts.RFC7950, a module is implemented when it or any submodule it
// includes has a data definition, an augment, a uses, an rpc, a
// notification, an identity or a deviation at its top (see
// YangsonOptions).
func MakeYangsonLibraryWith(fsys FileSystem, dir string, opts YangsonOptions) (string, error) {
	isData := func(st *ysStmt) bool {
		if !opts.RFC7950 {
			// TTP compares the keyword only: an extension named
			// container counts.
			return yangDataKeywords[st.kw]
		}
		return st.pref == "" && (yangDataKeywords[st.kw] || yangRFC7950DataKeywords[st.kw])
	}
	entries, err := fsys.ReadDir(dir)
	if err != nil {
		return "", osError(err, dir)
	}
	type modRec struct {
		name, rev, namespace string
		haveNS, importOnly   bool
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
		mst, _, err := loadModuleText(data, path, true, "", "")
		if err != nil {
			return "", err
		}
		submod := mst.kw == "submodule"
		importOnly := true
		rev := ""
		var features []string
		var includes [][2]string
		var hasRev []bool
		namespace, haveNS := "", false
		for _, sst := range mst.subs {
			// _module_entry compares the keyword only, and keeps None
			// arguments, which gottp doesn't.
			if sst.arg == nil && (sst.kw == "revision" || sst.kw == "feature" || sst.kw == "namespace" || sst.kw == "include") {
				return "", unsupported("validate_yangson: the %s statement of %s has no argument", sst.kw, path)
			}
			switch {
			case rev == "" && sst.kw == "revision":
				rev = sst.argument()
			case importOnly && isData(sst):
				importOnly = false
			case sst.kw == "feature":
				features = append(features, sst.argument())
			case submod:
			case sst.kw == "namespace":
				namespace, haveNS = sst.argument(), true
			case sst.kw == "include":
				rd, has := "", false
				if r := sst.find1("revision-date", ""); r != nil {
					rd, has = r.argument(), true
				}
				includes = append(includes, [2]string{sst.argument(), rd})
				hasRev = append(hasRev, has)
			}
		}
		if mst.arg == nil {
			return "", unsupported("validate_yangson: the module statement of %s has no argument", path)
		}
		if submod {
			subs[mst.argument()] = &subRec{rev: rev, importOnly: importOnly, features: features}
			continue
		}
		key := [2]string{mst.argument(), rev}
		rec := &modRec{name: mst.argument(), rev: rev, namespace: namespace, haveNS: haveNS, importOnly: importOnly,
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
		if !m.haveNS {
			// men["namespace"] = mrec["namespace"] raises KeyError.
			return "", &PythonError{Type: "KeyError", Message: "'namespace'"}
		}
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
			if opts.RFC7950 {
				// Data in the module or any submodule makes it
				// implemented.
				impOnly = impOnly && srec.importOnly
			} else {
				// TTP: a submodule without data makes the module
				// import-only.
				impOnly = impOnly || srec.importOnly
			}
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
	stmt         *ysStmt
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
	opts        YangsonOptions
	ms          *ModuleSet
	v           *Validator
	modules     []*yangsonModule // the library's modules, in order
	byName      map[string]*yangsonModule
	implemented map[string]bool
	sequence    []string // implemented modules in yangson's processing order
	root        *ysNode
	features    map[string]map[string]bool // module -> supported features
	identities  map[ysIdent][]ysIdent      // identity -> its bases
	// patternErrs are the patterns of the nodes' types that make the
	// data model fail to load (patternLoadError), in patternOrder;
	// inRef is set while a leafref's target type is made.
	patternErrs  map[string]error
	patternOrder []string
	inRef        int
	// hasAnnotations is set when a module has an annotation statement
	// (RFC 7952), which gottp doesn't read.
	hasAnnotations bool
	// multiBases are the identityref types with several bases, by
	// module (or submodule) and statement path (stripMultiBases).
	multiBases map[string]map[string][]string
	// loadErr is the first other statement yangson's DataModel fails to
	// load (a refine's).
	loadErr *UnsupportedError
	// xpathErr is the first XPath expression (a when, must, unique or
	// leafref path) yangson's DataModel fails to load.
	xpathErr *UnsupportedError
}

// LoadYangsonModel loads the data model of library (YANG library JSON
// text), with the modules read from dir, as yangson's DataModel(yltxt,
// mod_path=[dir]) does. An error yangson raises is a *PythonError, which
// Python TTP reports in its result; a model gottp can't load the way
// yangson does is an *UnsupportedError or another error.
func LoadYangsonModel(fsys FileSystem, library, dir string) (*YangsonModel, error) {
	return LoadYangsonModelWith(fsys, library, dir, YangsonOptions{})
}

// LoadYangsonModelWith is LoadYangsonModel with opts (see
// YangsonOptions).
func LoadYangsonModelWith(fsys FileSystem, library, dir string, opts YangsonOptions) (*YangsonModel, error) {
	if err := checkUnicodeVersion(unicode.Version); err != nil {
		return nil, err
	}
	if msg := pyJSONError(library); msg == "RecursionError" {
		return nil, unsupported("the YANG library nests JSON more than 1000 deep; near Python's recursion limit json raises RecursionError")
	} else if msg != "" {
		return nil, yangsonError("BadYangLibraryData", "%s", msg)
	}
	var lib interface{}
	dec := json.NewDecoder(strings.NewReader(library))
	dec.UseNumber()
	if err := dec.Decode(&lib); err != nil || dec.More() {
		// Python reads it (NaN, Infinity, a lone surrogate): gottp
		// doesn't read it as Python does.
		return nil, unsupported("the YANG library is JSON Python reads and Go doesn't: %v", err)
	}
	m := &YangsonModel{byName: map[string]*yangsonModule{}, implemented: map[string]bool{}, opts: opts}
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
		if prev, ok := m.byName[name]; ok {
			// yangson keeps each revision; goyang, which gottp loads the
			// modules with, keeps one module of a name.
			return nil, unsupported("validate_yangson: the YANG library lists module %s at two revisions (%s and %s), which gottp can't load as yangson does", name, pyStrRepr(prev.rev), pyStrRepr(rev))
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
				bt := sm.stmt.find1("belongs-to", name)
				if bt == nil {
					return nil, yangsonError("StatementNotFound", "`belongs-to' in `%s'", sm.stmt)
				}
				p := bt.find1("prefix", "")
				if p == nil {
					return nil, yangsonError("StatementNotFound", "`prefix' in `%s'", bt)
				}
				sm.prefix = p.argument()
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
		st, text, err := loadModuleText(data, fn, false, ym.name, ym.rev)
		if errors.Is(err, errContentMismatch) {
			continue // ModuleNameMismatch, ModuleRevisionMismatch
		}
		if err != nil {
			return err
		}
		ym.text = text
		ym.stmt = st
		if !ym.isSubmodule {
			p := st.find1("prefix", "")
			if p == nil {
				return yangsonError("StatementNotFound", "`prefix' in `%s'", st)
			}
			ym.prefix = p.argument()
		}
		for _, sub := range st.subs {
			if sub.pref != "" {
				continue
			}
			switch sub.kw {
			case "import":
				imp := yangsonImport{name: sub.argument()}
				if rd := sub.find1("revision-date", ""); rd != nil {
					imp.rev, imp.hasRev = rd.argument(), true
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
	m.multiBases = map[string]map[string][]string{}
	for _, ym := range m.modules {
		if ym.stmt != nil {
			m.multiBases[ym.name] = multiBases(ym.stmt)
			m.hasAnnotations = m.hasAnnotations || hasAnnotation(ym.stmt)
		}
		for _, sm := range ym.submodules {
			if sm.stmt != nil {
				m.multiBases[sm.name] = multiBases(sm.stmt)
				m.hasAnnotations = m.hasAnnotations || hasAnnotation(sm.stmt)
			}
		}
		if ym.hasDeviation && !ym.implement {
			// yangson applies only an implemented module's deviations;
			// goyang, which gottp loads the modules with, applies every
			// module's.
			return unsupported("module %s has a deviation statement, but the YANG library lists it import-only, and yangson applies only an implemented module's deviations: list %s with conformance-type implement", ym.name, ym.name)
		}
		for _, sm := range ym.submodules {
			if sm.hasDeviation {
				// yangson applies them with the module's, in an order
				// gottp's port doesn't follow.
				return unsupported("submodule %s has a deviation statement, and gottp's port of validate_yangson applies only a module's own deviations: move the deviation into module %s", sm.name, ym.name)
			}
			if err := ms.AddModule(sm.name, sm.text); err != nil {
				return goyangError(err)
			}
		}
		if err := ms.AddModule(ym.name, ym.text); err != nil {
			return goyangError(err)
		}
	}
	if err := ms.ProcessAllModules(); err != nil {
		return goyangError(err)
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
	// yangson checks the library's features as listed (below).
	for _, q := range ms.unmetFeatures {
		ms.features[q] = true
	}
	ms.unmetFeatures = nil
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
	if err := m.buildSchema(); err != nil {
		return err
	}
	if m.xpathErr != nil {
		return m.xpathErr
	}
	if m.loadErr != nil {
		return m.loadErr
	}
	return m.patternLoadError()
}

// goyangError is an error of goyang's loading the modules, which
// yangson may load (it doesn't check a derived type's range or length
// against its base's, and reads a choice directly in a choice).
func goyangError(err error) error {
	return unsupported("validate_yangson: goyang, which gottp loads the YANG modules with, rejects them, where yangson may not: %v", err)
}

// FileError is Python's exception for reading the file path that failed
// with err (FileNotFoundError and the like).
func FileError(err error, path string) *PythonError {
	return osError(err, path)
}
