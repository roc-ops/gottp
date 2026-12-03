// Package smhook lets gottp's own parser package read what a parse knows
// but the public API doesn't carry: the compiled template a
// gottp.CompiledTemplate holds, and an internal source map whose Detail
// gives, for each match, the compiled group that made it and the variables
// whose values never reached the results. Package gottp sets the functions
// when it is initialized; package gottp can't be imported here (it imports
// this package), so they take its values as any.
//
// Gate 1 (parser.Gate1) uses them to tell groups apart exactly (a void and
// a data group with one name, unnamed groups) and to find dropped matches,
// without adding anything to the public source map. An ordinary source map
// (gottp.ParseOptions.EnableSourceMap) records no detail and costs nothing
// more.
package smhook

import (
	"github.com/roc-ops/gottp/internal/compiled"
	"github.com/roc-ops/gottp/internal/compiler"
)

var (
	// Compiled returns the compiled template of a *gottp.CompiledTemplate,
	// or nil for another value.
	Compiled func(ct any) *compiler.CompiledTemplate
	// Parse parses inputs with a *gottp.CompiledTemplate as
	// ParseWithValidation does without YANG modules, and returns its
	// internal source map with Detail (compiled.ParseOptions.SourceMapDetail).
	// opts is a *gottp.ParseOptions (its Context and MacroLimits), or nil.
	Parse func(ct any, inputs map[string]string, opts any) (*compiled.SourceMap, error)
)
