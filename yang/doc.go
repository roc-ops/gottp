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
// The instance path is the data node path from the top-level member,
// "/<module>:<node>/<child>/...", without list entry predicates: a message
// about a list entry names it by its index ("in item 2"). A member of
// another module than its parent's, "<module>:<name>" in RFC 7951, is
// matched by its local name.
//
// Each module's top-level nodes are validated together, one module at a
// time, so a when or must expression that reads another module's data
// sees none of it.
//
// # Known limits
//
// The validator is the one behind gate 2 and gottp's ParseWithValidation,
// and has gaps with standard models (roc-ops/gottp#635). A document that
// passes is not proof of what these leave unchecked:
//
//   - Leafrefs are not checked (G7): a leafref that points at no node is
//     accepted. OpenConfig list keys are leafrefs.
//   - There is no config/state choice (G9): data holding only config fails
//     on a mandatory leaf under config false, such as OpenConfig's state.
//
// The package covers these gaps of #635 itself:
//
//   - G3 (fixed in roc-ops/gottp#634, in the validator): a when or must
//     that compares an identityref with a literal written with a prefix
//     ('ianaift:ethernetCsmacd') compares the identities, the prefix
//     resolved in the expression's module, as RFC 7950 says (yangson
//     compares the strings, which never match).
//   - G4: an int64 or uint64 value in RFC 7951's string form is the
//     integer it spells.
//   - G5: a module-qualified member ("<module>:<name>", of a module of the
//     context) is matched by its local name and its subtree validated. The
//     error path names it by its local name. A member qualified with a
//     module outside the context is a warning, so a failure.
//   - G10: the message of a missing node doesn't name its path, but the
//     error's Path does.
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
