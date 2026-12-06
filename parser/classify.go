package parser

// Classifications of a failing sample (SampleResult.Classification,
// FailureReport.Classification): whose side the failure is on, as the
// library's own records show it. See Classify.
const (
	// ClassRegression: the sample's approved output was made by the
	// parser when it was approved, and the template, the schema or the
	// engine (the gottp version) has changed since: the library broke it.
	ClassRegression = "regression"
	// ClassDrift: the sample was added after the template's (and
	// schema's) last change, by the gottp version running now, and was
	// never approved: device output the parser, built from earlier
	// samples, never handled.
	ClassDrift = "drift"
	// ClassUnknown: the records can't prove either.
	ClassUnknown = "unknown"
)

// Classify sets the classification of each failing sample of c, a check
// result of p, in its sample result and its failure report, judged with
// gottpVersion as the version of the gottp running the check (empty when
// it isn't known). A failure report with no sample (a parser with no
// samples) is unknown. Passing and unapproved samples get none.
//
// The evidence is only the library's own files: each sample's manifest
// records (added_with, approved_with: SampleRecord), its approved output,
// and the parser's template and schema now; never history or the clock.
// When they can't prove regression or drift, the answer is unknown:
//
//   - regression: the sample has an approved output and an approved_with
//     record, and the template's or schema's digest differs from the
//     record, or gottpVersion is known and differs from the record's.
//   - drift: the sample has no approved output and no approved_with
//     record, no parser-level failure fails it, and its added_with record
//     has the template's and schema's digests now and gottpVersion (known)
//     as its version.
//   - unknown: everything else. That includes a sample never approved that
//     may have passed the gates before (the template, the schema or the
//     engine changed since it was added), a library with no records, and
//     records that contradict the files (an approval record with no
//     approved output, or an approved output with no approval record).
func (p *Parser) Classify(c *CheckResult, gottpVersion string) {
	if c == nil {
		return
	}
	byName := map[string]*Sample{}
	for i := range p.Samples {
		byName[p.Samples[i].Name] = &p.Samples[i]
	}
	parserFailed := len(c.Failures) > 0
	class := map[string]string{}
	for i := range c.Samples {
		sr := &c.Samples[i]
		if sr.Status != StatusFail {
			sr.Classification = ""
			continue
		}
		sr.Classification = p.classify(byName[sr.Sample], parserFailed, gottpVersion)
		class[sr.Sample] = sr.Classification
	}
	for i := range c.Reports {
		r := &c.Reports[i]
		if cl, ok := class[r.Sample]; ok && r.Sample != "" {
			r.Classification = cl
		} else {
			r.Classification = ClassUnknown
		}
	}
}

func (p *Parser) classify(s *Sample, parserFailed bool, gottpVersion string) string {
	if s == nil {
		return ClassUnknown
	}
	now := recordOf(p, gottpVersion)
	approved, added := s.Meta.ApprovedWith, s.Meta.AddedWith
	if s.ExpectedPath != "" {
		if approved == nil || approved.GottpVersion == "" {
			return ClassUnknown
		}
		if approved.TemplateDigest != now.TemplateDigest || approved.SchemaDigest != now.SchemaDigest {
			return ClassRegression
		}
		if gottpVersion != "" && approved.GottpVersion != gottpVersion {
			return ClassRegression
		}
		// Nothing recorded changed: the records can't say why the output
		// the parser made then differs now.
		return ClassUnknown
	}
	switch {
	case approved != nil, parserFailed, added == nil, gottpVersion == "":
		return ClassUnknown
	case added.GottpVersion != gottpVersion:
		return ClassUnknown
	case added.TemplateDigest != now.TemplateDigest || added.SchemaDigest != now.SchemaDigest:
		return ClassUnknown
	}
	return ClassDrift
}
