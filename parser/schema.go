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
