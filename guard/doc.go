// Package guard is the sample guard: the check that runs whenever parser
// data leaves the machine, and blocks it while it holds unaccepted findings.
//
// A finding is a value that may identify a real network. Two layers find
// them:
//
//   - the pattern layer, over raw text and file and folder names: IPv4 and
//     IPv6 addresses, MACs (aa:bb:cc:dd:ee:ff, aa-bb-cc-dd-ee-ff,
//     aabb.ccdd.eeff, net-snmp's 0:1a:2b:3c:4d:5e, Huawei's
//     00e0-fc12-3456), email addresses, and secret lines (Netconan's rules,
//     ported to RE2, see NOTICE; and the guard's own);
//   - the field layer, through a parser's source map and its approved
//     outputs: the values of sensitive variables, by default names
//     (DefaultSensitive) and the manifest's sensitive tags.
//
// Documentation ranges, loopback, 0.0.0.0 and ::, masks and wildcard masks,
// link-local and multicast addresses are never findings.
//
// A person accepts a finding in guard.yaml (Accept, ParseFile), at the
// library root or in a parser folder; an acceptance covers its value only
// within its scope. Scan runs the guard over a library or a parser folder;
// ExportFailureReports is the only way to export failure reports, through
// the guard; CheckOutput guards the exact bytes of a command's JSON output.
// A finding never carries its value, only a masked Preview.
//
// The anonymizer (Anonymize, Anonymizer) replaces findings in samples,
// version evidence and approved outputs with consistent, same-shaped fakes
// made from a library's key by a keyed HMAC-SHA-256, self-checks the result
// (the parse and a guard re-scan), and returns the files with the originals
// and the reverse mapping apart. The key is an input and the mapping an
// output: the package stores neither.
//
// The package reads through io/fs.FS and never writes: Accept and Anonymize
// return files for their caller to write. See docs/PARSER_LIBRARY.md.
package guard
