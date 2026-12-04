package guard

import (
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"

	"github.com/roc-ops/gottp/parser"
)

// otherFileCopies refuses (as a leftover) each value the run replaces that
// still stands, unaccepted, in a file of an anonymized sample's parser the
// anonymizer doesn't rewrite (AnonymizeOptions.CheckOtherFiles). It looks
// as the guard's copy search does (copyFindings over otherParserFile, for
// the values copySought takes), with the replaced values in place of the
// samples' values, and judges each copy against the guard.yaml files as
// that search's findings are. A label prefix of a longer name the run
// replaces (labelOf) is accepted where it stands inside an accepted copy
// of that name.
func (r *anonRun) otherFileCopies() {
	var values []sampleValue
	for v := range r.mapping {
		fv := FoundValue{Kind: r.kinds[v], Value: v}
		if copySought(fv) {
			values = append(values, sampleValue{FoundValue: fv})
		}
	}
	if len(values) == 0 {
		return
	}
	sort.Slice(values, func(i, j int) bool { return values[i].Value < values[j].Value })
	dirs := map[string]bool{}
	rewritten := map[string]bool{}
	for _, ss := range r.samples {
		dirs[ss.p.Dir] = true
		if ss.s.VersionEvidencePath != "" {
			rewritten[ss.s.VersionEvidencePath] = true
		}
	}
	sub := &scanner{fsys: r.fsys, res: &Result{Problems: []parser.Problem{}}, parserDirs: r.scan.parserDirs, accepts: r.scan.accepts, sampleVals: map[string][]sampleValue{}}
	for dir := range dirs {
		sub.sampleVals[dir] = values
	}
	for _, f := range r.files {
		dir := sub.parserOf(f)
		if !dirs[dir] || rewritten[f] || !otherParserFile(dir, f) {
			continue
		}
		data, err := fs.ReadFile(r.fsys, f)
		if err != nil {
			msg := fmt.Sprintf("can't read it to check it holds no value the anonymizer replaces: %v", err)
			r.fail(AnonymizeReportEntry{Path: f, Check: CheckScan, Message: msg}, maskQuoted(msg))
			continue
		}
		sub.copyFindings(f, data, dir, nil)
	}
	// A label prefix of a longer name (labelOf) inherits the name's
	// acceptance where it stands inside an accepted copy of the name in
	// the same file: the guard reports the name there, not the label.
	type key struct{ file, value string }
	acceptedNames := map[key][][2]int{}
	for i := range sub.findings {
		f := &sub.findings[i]
		if len(r.labelOf) > 0 && sub.accepted(f) {
			k := key{f.File, f.value}
			acceptedNames[k] = append(acceptedNames[k], f.copySpan)
		}
	}
	insideAccepted := func(f *Finding) bool {
		for _, name := range r.labelOf[f.value] {
			for _, sp := range acceptedNames[key{f.File, name}] {
				if sp[0] <= f.copySpan[0] && f.copySpan[1] <= sp[1] {
					return true
				}
			}
		}
		return false
	}
	seen := map[key]bool{}
	for i := range sub.findings {
		f := sub.findings[i]
		if seen[key{f.File, f.value}] || sub.accepted(&f) || insideAccepted(&f) {
			continue
		}
		seen[key{f.File, f.value}] = true
		what := otherFileKind(sub.parserOf(f.File), f.File)
		const format = "the %s %q the anonymizer replaces in the samples would still stand in the parser's %s, which it doesn't rewrite"
		msg := fmt.Sprintf(format, f.Kind, PreviewKind(f.Kind, f.value), what)
		full := fmt.Sprintf(format, f.Kind, f.value, what)
		if f.copy != "" && f.copy != f.value {
			full += fmt.Sprintf(" (written %q there)", f.copy)
		}
		r.fail(AnonymizeReportEntry{Path: f.File, Check: CheckLeftover, Message: full}, msg+": replace it there by hand, or, if it is safe there, accept it in guard.yaml for that file or the parser")
	}
}

// otherFileKind names what a file of the parser in dir is, for a message:
// its template, schema, manifest, a sample's version evidence, its notes,
// or another file.
func otherFileKind(dir, file string) string {
	rel := relTo(dir, file)
	switch {
	case rel == parser.TemplateFile:
		return "template"
	case rel == parser.SchemaFile || strings.HasSuffix(rel, ".yang"):
		return "schema"
	case rel == parser.ManifestFile:
		return "manifest"
	case strings.HasPrefix(rel, parser.EvidenceDir+"/"):
		return "version evidence"
	case strings.EqualFold(path.Ext(rel), ".md") || strings.HasPrefix(rel, "notes/"):
		return "notes"
	}
	return "file"
}
