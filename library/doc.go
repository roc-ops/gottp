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
// The package reads through io/fs.FS and never writes. Init returns the files
// a new library needs for the caller to write.
package library
