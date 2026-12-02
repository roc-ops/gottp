// Package smhook lets gottp's own parser package read what a parse knows
// but the public API doesn't carry: the compiled template a
// gottp.CompiledTemplate holds, and, for each match of a public source map,
// the compiled group that made it and the variables whose values never
// reached the results. Package gottp sets the functions when it is
// initialized; package gottp can't be imported here (it imports this
// package), so they take its values as any.
//
// Gate 1 (parser.Gate1) uses them to tell groups apart exactly (a void and
// a data group with one name, unnamed groups) and to find dropped matches,
// without adding fields to the public source map's JSON.
package smhook

import "github.com/roc-ops/gottp/internal/compiler"

var (
	// Compiled returns the compiled template of a *gottp.CompiledTemplate,
	// or nil for another value.
	Compiled func(ct any) *compiler.CompiledTemplate
	// Match returns the compiled group that made a *gottp.MatchMapping and
	// the names of its captured variables whose values never reached the
	// results (sorted; nil when none). The group is nil for another value
	// or a match built by hand.
	Match func(m any) (group *compiler.CompiledGroup, dropped []string)
)
