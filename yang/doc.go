// Package yang validates RFC 7951 JSON instance data against a YANG
// schema context, with the YANG stack gottp's own validation uses. It
// lets a tool that gets data from NETCONF, gNMI or SNMP (RFC 6643) check
// it against the same schemas gottp's parsers are checked against,
// without a second YANG stack.
//
// # Experimental
//
// The package is experimental until gottp v1: its API and its errors'
// messages may change in any release.
//
// # The schema context
//
// NewContext builds a Context from a module set: the modules (and
// submodules) named, exactly one revision of each, as an RFC 8525 module
// set or a schema bundle's version list selects them. Each is read from
// the given fs.FS, at "<name>@<revision>.yang" (or "<name>.yang" for a
// module set entry with no revision), and nothing else is read: no other
// file, no network. Point the fs.FS at the folder holding the files (a
// schema bundle's yang folder, with fs.Sub). Two revisions of one module
// are an error, and so is a module the fs.FS lacks, a file holding another
// module, or a file whose latest revision isn't the one named.
//
// The features say which YANG features the modules support, as
// gottp.YANGModules.Features does: nil leaves if-feature unevaluated (the
// nodes under one are checked as if they existed), and any non-nil list,
// even an empty one, evaluates every if-feature against it. Unlike
// YANGModules.Features, which ignores (with a warning in each result) a
// name no loaded module defines, so one list can serve several module
// sets, NewContext refuses such a name with an error naming it: a context
// is built for one module set, and the name is a mistake in it.
//
// The context is built by the same code that builds the schema context of
// gottp's ParseWithValidation, and so of the parser library's gate 2, and
// data is checked by the same validator.
//
// # Validation
//
// Context.Validate checks one RFC 7951 JSON document: an object whose
// members are top-level data nodes, each named "<module>:<node>". Only
// JSON is accepted; converting XML (NETCONF) to RFC 7951 JSON is the
// caller's job. Validate returns a Result whose Errors each carry the
// instance path of the node at fault, the rule broken and a message. As
// in gate 2, a YANG warning (such as a member the schema doesn't define)
// is a failure: the document is valid only with no error at all.
//
// The document is checked as RFC 7951 writes it, exactly: an int64,
// uint64 or decimal64 value is a JSON string, an empty leaf's value is
// [null], a leaf-list and a list are arrays and a container an object, and
// a member of another module than its parent's (an augment's) is named
// "<module>:<name>". A JSON number for a 64-bit value, or an augment's
// member under its bare name, is an error, though gottp's validation of a
// parse's output accepts both. A decimal64 value has at most its
// fraction-digits, which a parse's output isn't held to.
//
// Leafrefs are checked (RFC 7950 9.9): a value must be of its target's
// type and, unless the leafref has require-instance false, the value of a
// node its path selects in the document, whichever module that node is
// in.
//
// Validate checks operational data: configuration and state, every node of
// the schema, with every mandatory node required. ValidateWith with
// Options.Content Config checks configuration instead: a node under config
// false is an error, and the mandatory nodes, mandatory choices and
// min-elements under config false don't apply.
//
// The instance path is the data node path from the top-level member,
// "/<module>:<node>/<child>/...", without list entry predicates: a message
// about a list entry names it by its index ("in item 2"). A member of
// another module than its parent's is named by its local name in the path.
// The message of a missing mandatory node names its path from the
// module's top too ("Required field 'interfaces/interface/state/oper' is
// missing in item 0").
//
// Each module's top-level nodes are validated together, one module at a
// time.
//
// # Known limits
//
// The validator is the one behind gate 2 and gottp's ParseWithValidation.
// The gaps with standard models roc-ops/gottp#635 tracked are fixed (G3 in
// roc-ops/gottp#634; leafrefs, RFC 7951's encodings, the config/state
// choice and the missing node's path in #635), and so are those #652
// tracked: when and must statements are decided over the whole document
// (an absolute path starts at its root, across modules, and a node the
// document doesn't hold is absent, a non-presence container existing
// empty), must statements are checked, and a union's decimal64 member
// holds a value to its fraction-digits. A document that passes is not
// proof of what this leaves unchecked:
//
//   - Defaults are not supplied. A when or must that reads an absent leaf
//     or leaf-list with a default (its own or its type's) is undecided,
//     as is one using XPath the evaluator doesn't decide (a wildcard, an
//     ancestor axis, a comparison where XPath 1.0 and yangson differ, or
//     more than 16384 nodes). An undecided when or must is never passed:
//     it gives a RuleYANGWarning error saying what isn't checked, so the
//     document isn't valid.
//
// # Messages echo data
//
// An error's message can quote values from the validated document (a
// leaf's value, a list key). A caller that shows or serves the errors
// beyond the process that validated the data, such as through a web front
// end or an MCP server, must guard them as it guards the data itself. For
// that reason gottp offers this package to Go callers only: there is no
// gottp CLI or MCP command for it.
package yang
