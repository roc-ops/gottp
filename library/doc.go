// Package library loads a parser library: a folder of self-validating
// parsers arranged by platform, then command (ADR 0005).
//
//	library.yaml                      format_version, id, name, description, defaults
//	guard.yaml                        optional accepted findings for the whole library
//	<platform>/platform.yaml          platform, display_name, schema defaults
//	<platform>/versions/<software_version>.yaml
//	                                  the version list: per command, its template and revision
//	<platform>/commands/<command_stem>/
//	    command.yaml                  the command, sensitive tags, each sample's metadata
//	    templates.yaml, templates/<n>.ttp
//	    schema.yaml, schema/<n>.yang  numbered schema revisions, published ones recorded
//	    samples/<software_version>/, expected/<software_version>/, evidence/<software_version>/
//
// Load puts each software version's parser together in memory from its
// version list, as a parser folder (see package parser), and checks it like
// one: Library.View holds those folders, at the parser ids
// "<platform>/<software_version>/<command_stem>", and Library.RealPath maps
// a path in them back to the library's own file. The files are the truth:
// every folder name must be the cleaned form (parser.CleanName) of its field,
// and the loader fails loudly on a mismatch, a list naming a template or
// revision that doesn't exist, samples for a software version whose list
// names no template for the command, a published revision that changed, two
// names that collide after cleanup, or an unexpected file. Dotfiles and *.md
// files are allowed anywhere.
//
// Writeback maps files written to the view (a parser's manifest, template,
// samples) to the library's own files, under the shared-change rule; it is
// how the steps below write. A template is addressed by platform + command
// + number (TemplateRef): WriteTemplate writes one, ApproveTemplate
// approves every software version that uses it.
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
