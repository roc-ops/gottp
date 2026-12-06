package parser

import (
	_ "embed"
)

//go:embed schemas/manifest.schema.json
var manifestSchema []byte

// ManifestSchema returns the published JSON Schema for manifest.yaml. It
// describes the same rules ParseManifest enforces; the loader never evaluates
// it at run time.
func ManifestSchema() []byte {
	return append([]byte(nil), manifestSchema...)
}

//go:embed schemas/result.schema.json
var resultSchema []byte

// ResultSchema returns the published JSON Schema of the engine's result
// format, version ResultFormatVersion: the JSON of CheckResult, ParseResult
// and FailureReport, told apart by their kind, with $defs for Gate1Result,
// Gate2Result and Difference. It is versioned with gottp.
func ResultSchema() []byte {
	return append([]byte(nil), resultSchema...)
}
