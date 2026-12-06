// Package library loads a parser library: a folder of self-validating
// parsers arranged by platform, then software version, then command.
//
//	library.yaml                      format_version, id, name, description, defaults
//	guard.yaml                        optional accepted findings for the whole library
//	<platform>/platform.yaml          platform, display_name, schema defaults
//	<platform>/<software_version>/<command_stem>/   a parser folder (see package parser)
//
// The manifests and platform.yaml files are the truth: every folder name must
// be the cleaned form (parser.CleanName) of its field, and the loader fails
// loudly on a mismatch, a parser filed under the wrong platform or software
// version, two names that collide after cleanup, a duplicate command stem, or
// an unexpected file. Dotfiles and *.md files are allowed anywhere.
//
// Test is the test runner: it checks every test case of the library, or of
// the folders selected, and returns the results in a fixed, sorted order.
//
// Approve and Stamp are person steps (PersonSteps), which no MCP server or
// other automated front end may offer: Approve approves a parser's or a
// sample's output and stamps the parser, and Stamp re-stamps parsers whose
// tests all pass unchanged. Both return the files to write.
//
// ExportZip builds a deterministic zip of the whole library through the
// sample guard, and returns it as data; ReadZip reads a library zip as an
// fs.FS, and ImportZip loads it and returns its files. Both are person
// steps too.
//
// Library.ParsersFor is the lookup index: the parsers of a platform and
// software version runnable with the commands a caller has captured, single-
// command and multi-input alike; (*parser.Parser).InputsFrom builds each
// one's engine inputs from the captures.
//
// The package reads through io/fs.FS and never writes. Init returns the files
// a new library needs for the caller to write.
package library
