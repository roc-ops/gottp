package library

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/roc-ops/gottp/parser"
)

// LabelFirst is RevisionLabel.Class for a module's first published
// revision: 1.0.0, compared against nothing.
const LabelFirst = "first"

// RevisionLabel is the revision label an export gives a revision (ADR
// 0006): a draft it publishes, or a revision published before labels were
// given. A front end shows it, and asks a person to confirm each
// incompatible one (BundleOptions.ConfirmIncompatible) before the export
// writes anything.
type RevisionLabel struct {
	// Platform is the platform folder and Module the bundle module.
	Platform string `json:"platform"`
	Module   string `json:"module"`
	// Date is the revision's date.
	Date string `json:"date"`
	// Revisions are the library's numbers of the revision (schema/<n>.yang),
	// sorted; one schema is one revision, so there may be several.
	Revisions []int `json:"revisions"`
	// Label is MAJOR.MINOR.PATCH, with YANG Semver's meaning.
	Label string `json:"label"`
	// Class is LabelFirst for the module's first revision (1.0.0), else
	// the step taken: parser.ChangePatch (a patch step),
	// parser.ChangeCompatible (a minor step) or parser.ChangeIncompatible
	// (the next free major).
	Class string `json:"class"`
	// StepFrom is, for a patch or minor step, the label of the revision
	// the step was taken on: the highest of the base's major line.
	StepFrom string `json:"step_from,omitempty"`
	// BasedOn is the label of the revision it was compared against: the
	// revision its draft was based on (Draft.BasedOn); empty for the
	// first, and for one with no based_on to compare against.
	BasedOn string `json:"based_on,omitempty"`
	// Incompatible is set for an incompatible change (Class
	// incompatible).
	Incompatible bool `json:"incompatible"`
	// Raised is set when a person raised the class (BundleOptions.Raise)
	// above the classifier's.
	Raised bool `json:"raised,omitempty"`
	// Confirmed is set for an incompatible change a person confirmed
	// (BundleOptions.ConfirmIncompatible, or a raise to incompatible,
	// including one of a revision the classifier calls incompatible
	// already, which doesn't set Raised).
	// An export with an unconfirmed one writes nothing.
	Confirmed bool `json:"confirmed,omitempty"`
	// Changes are the changes that decided the class, with the label of
	// the revision each was found against: against the base, every
	// change; against the other revisions of the base's major line, the
	// incompatible ones (a minor or patch step must be compatible with
	// every earlier revision of its major line).
	Changes []LabelChange `json:"changes"`
}

// LabelChange is a change that decided a revision label's class.
type LabelChange struct {
	// Against is the label of the revision the change was found against;
	// empty for a reason that isn't a schema change (no based_on to
	// compare against, say).
	Against string `json:"against,omitempty"`
	parser.SchemaChange
}

// Unconfirmed are the labels of res that are incompatible and that no
// person has confirmed: while there are any, the export writes nothing.
func (res *BundleResult) Unconfirmed() []RevisionLabel {
	var out []RevisionLabel
	for _, l := range res.Labels {
		if l.Incompatible && !l.Confirmed {
			out = append(out, l)
		}
	}
	return out
}

// labelInfo is a revision label as a record or a bundle's history holds it.
type labelInfo struct {
	label        string
	incompatible bool
}

// labelNode is one revision of a module, as labelling sees it: one date,
// one schema.
type labelNode struct {
	date, digest string
	numbers      map[int]bool
	// text is the revision's bundle module, normalised; empty when it
	// isn't known (a revision only an earlier bundle's history has).
	text  string
	group *revisionGroup
	// recorded is set when schema.yaml records it.
	recorded bool
	// label and incompatible are its label; fixed when a record or the
	// previous bundle's history gave it.
	label        string
	incompatible bool
	fixed        bool
	bases        map[*labelNode]bool
	baseProblem  string
	// computed is the label computed now, when it wasn't fixed.
	computed *RevisionLabel
}

// moduleLabels labels a module's revisions.
type moduleLabels struct {
	plat      *Platform
	module    string
	stem      string
	namespace string
	cmd       *commandFolder
	records   map[int]Publication
	drafts    map[int]Draft
	hist      map[string]string
	histLabel map[string]labelInfo
	// confirm and raise are a person's confirmations and raises of this
	// module's revisions, by date; raised records the raises used.
	confirm map[string]bool
	raise   map[string]string
	raised  map[string]bool
	fsys    fs.FS
	// prev is the folder of the previous bundles (BundleOptions.Previous),
	// or nil: the text of a revision only its history has.
	prev fs.FS

	nodes  []*labelNode
	byDate map[string]*labelNode
	byNum  map[int]*labelNode
	cmps   map[[2]*labelNode]*parser.SchemaComparison
	errs   map[[2]*labelNode]error
}

// label gives every revision of the module in this export, and every one
// schema.yaml records, its label: the one a record or the previous
// bundle's history gives it, else one computed now (ADR 0006). It returns
// the problems that stop the export.
func (m *moduleLabels) label(groups []*revisionGroup) []parser.Problem {
	file := path.Join(m.plat.Dir, CommandsDir, m.stem, RevisionsFile)
	var problems []parser.Problem
	problem := func(format string, args ...any) {
		problems = append(problems, parser.Problem{Path: file, Message: fmt.Sprintf(format, args...)})
	}
	m.byDate, m.byNum = map[string]*labelNode{}, map[int]*labelNode{}
	m.cmps, m.errs = map[[2]*labelNode]*parser.SchemaComparison{}, map[[2]*labelNode]error{}
	node := func(date string) *labelNode {
		if n := m.byDate[date]; n != nil {
			return n
		}
		n := &labelNode{date: date, numbers: map[int]bool{}}
		m.byDate[date] = n
		m.nodes = append(m.nodes, n)
		return n
	}
	for _, g := range groups {
		n := node(g.date)
		n.group, n.digest, n.text = g, g.digest, g.mod.normalised()
		for r := range g.revisions {
			n.numbers[r] = true
		}
	}
	for _, r := range sortedNumbers(m.records) {
		rec := m.records[r]
		n := m.byNum[r]
		if n == nil {
			for _, x := range m.nodes {
				if x.numbers[r] {
					n = x
				}
			}
		}
		if n == nil {
			n = node(rec.Date)
		}
		n.numbers[r] = true
		n.recorded = true
		if n.text == "" {
			n.text, n.digest = m.revisionText(r)
		}
	}
	// A revision only the previous bundle's history has: published (maybe
	// with no record), so a later revision is never the module's first.
	// Its numbers are the library revisions whose bundle module has its
	// digest; its text theirs, or its file in the previous bundle.
	assigned := map[int]bool{}
	for _, n := range m.nodes {
		for r := range n.numbers {
			assigned[r] = true
		}
	}
	byDigest := map[string][]int{}
	texts := map[string]string{}
	if m.cmd != nil {
		for _, r := range sortedNumbers(m.cmd.schemaFiles) {
			if text, digest := m.revisionText(r); digest != "" {
				byDigest[digest] = append(byDigest[digest], r)
				texts[digest] = text
			}
		}
	}
	for _, date := range sortedNames(m.hist) {
		if m.byDate[date] != nil {
			continue
		}
		digest := m.hist[date]
		n := node(date)
		n.digest = digest
		for _, r := range byDigest[digest] {
			if !assigned[r] {
				n.numbers[r] = true
				assigned[r] = true
			}
		}
		n.text = texts[digest]
		if n.text == "" {
			n.text = m.previousText(date, digest)
		}
	}
	for _, n := range m.nodes {
		for r := range n.numbers {
			m.byNum[r] = n
		}
	}
	sort.Slice(m.nodes, func(i, j int) bool { return m.nodes[i].date < m.nodes[j].date })

	// Labels given already: by a record, or by the previous bundle.
	for _, n := range m.nodes {
		var from string
		for _, r := range sortedNumbers(n.numbers) {
			rec, ok := m.records[r]
			if !ok || rec.Label == "" {
				continue
			}
			li := labelInfo{rec.Label, rec.Incompatible}
			if n.fixed && (li.label != n.label || li.incompatible != n.incompatible) {
				problem("revisions %s of %s are one schema, and %s records them with different labels (%s): one revision has one label", numberList(n.numbers), m.module, RevisionsFile, from)
				continue
			}
			n.label, n.incompatible, n.fixed = li.label, li.incompatible, true
			from = fmt.Sprintf("revision %d: %s", r, li.label)
		}
		if h, ok := m.histLabel[n.date]; ok {
			if n.fixed && (h.label != n.label || h.incompatible != n.incompatible) {
				problem("%s records %s@%s as %s, but the previous bundle (bundle.yaml) published it as %s: the library's record and the previous bundle disagree. Export to the bundle the record came from, or correct the record", RevisionsFile, m.module, n.date, describeLabel(labelInfo{n.label, n.incompatible}), describeLabel(h))
				continue
			}
			n.label, n.incompatible, n.fixed = h.label, h.incompatible, true
		}
	}
	seen := map[string]string{}
	for _, n := range m.nodes {
		if !n.fixed {
			continue
		}
		if d, ok := seen[n.label]; ok {
			problem("%s@%s and %s@%s are both labelled %s: a label names one revision", m.module, d, m.module, n.date, n.label)
		}
		seen[n.label] = n.date
	}
	if len(problems) > 0 {
		return problems
	}

	// What each revision was based on.
	for _, n := range m.nodes {
		n.bases = map[*labelNode]bool{}
		for _, r := range sortedNumbers(n.numbers) {
			b := m.records[r].BasedOn
			if b == 0 {
				b = m.drafts[r].BasedOn
			}
			if b == 0 {
				continue
			}
			base, why := m.resolveBase(b)
			switch {
			case base == n:
			case base == nil:
				n.baseProblem = why
			default:
				n.bases[base] = true
			}
		}
		if len(n.bases) > 1 {
			var labels []string
			for b := range n.bases {
				labels = append(labels, b.date)
			}
			sort.Strings(labels)
			n.baseProblem = fmt.Sprintf("its revision numbers %s were based on different revisions (dated %s), so there is no one revision to compare it against", numberList(n.numbers), strings.Join(labels, ", "))
		}
	}

	// Label, in an order where a revision's base comes first.
	todo := map[*labelNode]bool{}
	for _, n := range m.nodes {
		if !n.fixed {
			todo[n] = true
		}
	}
	for len(todo) > 0 {
		var next *labelNode
		for _, n := range m.nodes {
			if !todo[n] {
				continue
			}
			ready := true
			for b := range n.bases {
				if todo[b] {
					ready = false
				}
			}
			if ready {
				next = n
				break
			}
		}
		if next == nil {
			// A cycle of based_on: the earliest goes first, with its
			// unlabelled base unusable.
			for _, n := range m.nodes {
				if todo[n] {
					next = n
					break
				}
			}
		}
		delete(todo, next)
		if p := m.compute(next); p != "" {
			problem("%s", p)
		}
	}
	// A raise of a revision that has its label already.
	for _, date := range sortedNames(m.raise) {
		if n := m.byDate[date]; n != nil && n.fixed && !m.raised[date] {
			m.raised[date] = true
			problem("%s@%s is labelled %s already (a record or the previous bundle holds it), and a published revision's label never changes, so there is nothing to raise", m.module, date, describeLabel(labelInfo{n.label, n.incompatible}))
		}
	}
	return problems
}

// resolveBase is the node of revision number b, following the based_on of
// drafts no node holds (a draft no version list publishes) to the revision
// they were made from.
func (m *moduleLabels) resolveBase(b int) (*labelNode, string) {
	seen := map[int]bool{}
	for b != 0 && !seen[b] {
		seen[b] = true
		if n := m.byNum[b]; n != nil {
			return n, ""
		}
		b = m.drafts[b].BasedOn
	}
	return nil, "the revision its draft was based on was never published, nor anything it was based on"
}

// previousText is the text of module@date in the previous bundle,
// normalised as its digest is, when it is there and has that digest.
func (m *moduleLabels) previousText(date, digest string) string {
	if m.prev == nil {
		return ""
	}
	data, err := fs.ReadFile(m.prev, path.Join(m.plat.Dir, BundleYANGDir, m.module+"@"+date+".yang"))
	if err != nil {
		return ""
	}
	line := "\n  revision " + date + ";\n"
	if strings.Count(string(data), line) != 1 {
		return ""
	}
	norm := strings.Replace(string(data), line, "", 1)
	if sum := sha256.Sum256([]byte(norm)); "sha256:"+hex.EncodeToString(sum[:]) != digest {
		return ""
	}
	return norm
}

// revisionText is revision number r's bundle module, normalised, and its
// digest; empty when it can't be read or transformed.
func (m *moduleLabels) revisionText(r int) (string, string) {
	if m.cmd == nil {
		return "", ""
	}
	file := fmt.Sprintf("%s/%s/%d.yang", m.cmd.dir, SchemaDir, r)
	data, err := fs.ReadFile(m.fsys, file)
	if err != nil {
		return "", ""
	}
	mod, probs := toModule(file, data, m.stem, m.module, m.namespace)
	if len(probs) > 0 {
		return "", ""
	}
	norm := mod.normalised()
	sum := sha256.Sum256([]byte(norm))
	return norm, "sha256:" + hex.EncodeToString(sum[:])
}

// compare classifies the change from a to b.
func (m *moduleLabels) compare(a, b *labelNode) (*parser.SchemaComparison, error) {
	k := [2]*labelNode{a, b}
	if c, ok := m.cmps[k]; ok {
		return c, m.errs[k]
	}
	var c *parser.SchemaComparison
	var err error
	switch {
	case a.text == "":
		err = fmt.Errorf("the text of %s (%s@%s) isn't available to compare against", a.label, m.module, a.date)
	case b.text == "":
		err = fmt.Errorf("the text of %s@%s isn't available to compare", m.module, b.date)
	default:
		c, err = parser.ClassifySchemaChange([]byte(a.text), []byte(b.text))
	}
	m.cmps[k], m.errs[k] = c, err
	return c, err
}

// compute labels n, which has no label yet (ADR 0006). It returns a
// problem that stops the export, or "".
func (m *moduleLabels) compute(n *labelNode) string {
	rl := &RevisionLabel{Platform: m.plat.Dir, Module: m.module, Date: n.date, Revisions: sortedNumbers(n.numbers), Changes: []LabelChange{}}
	n.computed = rl
	finish := func() string {
		n.label, n.incompatible = rl.Label, rl.Incompatible
		if rl.Incompatible {
			// A raise to incompatible confirms it, whether or not it
			// raised the class (#677): asking for incompatible states
			// the intent.
			rl.Confirmed = m.confirm[n.date] || m.raise[n.date] == parser.ChangeIncompatible
		}
		return ""
	}

	var labelled []*labelNode
	for _, x := range m.nodes {
		if x.label != "" {
			labelled = append(labelled, x)
		}
	}
	earlier := false
	for _, x := range m.nodes {
		earlier = earlier || x.date < n.date
	}
	if len(labelled) == 0 && !earlier {
		if c, ok := m.raise[n.date]; ok {
			m.raised[n.date] = true
			return fmt.Sprintf("%s@%s: it is the module's first revision, 1.0.0, compared against nothing, so there is no class to raise (asked for %s)", m.module, n.date, c)
		}
		rl.Label, rl.Class = "1.0.0", LabelFirst
		return finish()
	}
	maxMajor := 0
	for _, x := range labelled {
		if v, ok := parseLabel(x.label); ok && v[0] > maxMajor {
			maxMajor = v[0]
		}
	}
	major := func() {
		rl.Label, rl.Class, rl.Incompatible = fmt.Sprintf("%d.0.0", maxMajor+1), parser.ChangeIncompatible, true
	}
	reason := func(msg string) {
		rl.Changes = append(rl.Changes, LabelChange{SchemaChange: parser.SchemaChange{Class: parser.ChangeIncompatible, Path: "module", Message: msg}})
	}

	var base *labelNode
	for b := range n.bases {
		base = b
	}
	switch {
	case n.baseProblem != "":
		reason(n.baseProblem + ": it counts as incompatible")
	case base == nil && len(labelled) == 0:
		reason("a revision of the module was published before it, and none has a label to compare it against: it counts as incompatible")
	case base == nil:
		reason("no based_on is recorded for it, so gottp can't tell which revision it follows: it counts as incompatible")
	case base.label == "":
		reason(fmt.Sprintf("the revision it was based on (%s@%s) has no label: it counts as incompatible", m.module, base.date))
		base = nil
	}
	if base == nil || n.baseProblem != "" {
		major()
		return m.raiseAndFinish(rl, finish, maxMajor, nil)
	}
	rl.BasedOn = base.label
	bv, _ := parseLabel(base.label)

	add := func(against *labelNode, c *parser.SchemaComparison, all bool) {
		for _, ch := range c.Changes {
			if all || ch.Class == parser.ChangeIncompatible {
				rl.Changes = append(rl.Changes, LabelChange{Against: against.label, SchemaChange: ch})
			}
		}
	}
	c, err := m.compare(base, n)
	if err != nil {
		reason(fmt.Sprintf("it can't be classified against %s: %v: it counts as incompatible", base.label, err))
		major()
		return m.raiseAndFinish(rl, finish, maxMajor, nil)
	}
	add(base, c, true)
	step := c.Class
	// Every earlier revision of the base's major line: a minor or patch
	// step must be compatible with each.
	var line []*labelNode
	var highest *labelNode
	var hv [3]int
	for _, x := range labelled {
		v, ok := parseLabel(x.label)
		if !ok || v[0] != bv[0] {
			continue
		}
		line = append(line, x)
		if highest == nil || v[1] > hv[1] || v[1] == hv[1] && v[2] > hv[2] {
			highest, hv = x, v
		}
	}
	vsHighest := c
	for _, x := range line {
		if x == base {
			continue
		}
		cx, err := m.compare(x, n)
		if err != nil {
			rl.Changes = append(rl.Changes, LabelChange{Against: x.label, SchemaChange: parser.SchemaChange{Class: parser.ChangeIncompatible, Path: "module", Message: fmt.Sprintf("it can't be classified against %s, of the same major line: %v", x.label, err)}})
			step = parser.ChangeIncompatible
			continue
		}
		if cx.Class == parser.ChangeIncompatible {
			step = parser.ChangeIncompatible
			add(x, cx, false)
		}
		if x == highest {
			vsHighest = cx
		}
	}
	if step != parser.ChangeIncompatible {
		// The step is taken from the highest revision of the line: a
		// patch on it, or the next minor.
		step = vsHighest.Class
	}
	return m.raiseAndFinish(rl, finish, maxMajor, func(class string) {
		switch class {
		case parser.ChangeIncompatible:
			major()
		case parser.ChangeCompatible:
			rl.Label, rl.Class, rl.StepFrom = fmt.Sprintf("%d.%d.0", hv[0], hv[1]+1), parser.ChangeCompatible, highest.label
		default:
			rl.Label, rl.Class, rl.StepFrom = fmt.Sprintf("%d.%d.%d", hv[0], hv[1], hv[2]+1), parser.ChangePatch, highest.label
		}
	}, step)
}

// raiseAndFinish applies a person's raise to rl and finishes it. set gives
// rl the label of a class (nil when rl is already the next major, with no
// base to step from); classes, when given, is the classifier's class.
func (m *moduleLabels) raiseAndFinish(rl *RevisionLabel, finish func() string, maxMajor int, set func(string), classes ...string) string {
	class := parser.ChangeIncompatible
	if len(classes) > 0 {
		class = classes[0]
	}
	if raise, ok := m.raise[rl.Date]; ok {
		m.raised[rl.Date] = true
		switch {
		case parser.MoreSevere(class, raise):
			return fmt.Sprintf("%s@%s: the classifier finds a %s change, and a person may raise a class but never lower one (asked for %s)", m.module, rl.Date, class, raise)
		case parser.MoreSevere(raise, class):
			class, rl.Raised = raise, true
		}
	}
	if set != nil {
		set(class)
	}
	return finish()
}

// parseLabel reads MAJOR.MINOR.PATCH.
func parseLabel(s string) ([3]int, bool) {
	var v [3]int
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

func describeLabel(l labelInfo) string {
	if l.incompatible {
		return l.label + " (incompatible)"
	}
	return l.label
}

func numberList(set map[int]bool) string {
	var s []string
	for _, n := range sortedNumbers(set) {
		s = append(s, strconv.Itoa(n))
	}
	return strings.Join(s, ", ")
}
