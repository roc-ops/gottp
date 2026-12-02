package guard

import "regexp"

// The guard's own secret-line rules, beyond the ones ported from Netconan
// (secrets.go). They are case-insensitive and catch the "name: value" and
// "name=value" forms of key-value text and JSON or YAML dumps, which
// Netconan's config-line rules don't:
//
//	Password: hunter2xyz     "password": "hunter2"     psk=…
//
// and a password keyword in any case before its value (PASSWORD hunter2,
// with Netconan's optional level and encryption type).
var guardSecretRules = compileGuardRules([]rawRule{
	{re: `(?i)(?:^|[^a-z0-9])(?:password|passwd|secret|community|key|psk)"?\s*[:=]\s*("?[^\s"]+)`, group: 1},
	{re: `(?i)(?:^|[^-_a-z0-9])(?:password|passwd)(?: level \d+)?(?: \d+)? (\S+)`, group: 1},
})

func compileGuardRules(rules []rawRule) [][]secretRule {
	var out [][]secretRule
	for i, r := range rules {
		out = append(out, []secretRule{{id: "guard-secret-" + itoa(i+1), re: regexp.MustCompile(r.re), group: r.group, skip: r.skip}})
	}
	return out
}
