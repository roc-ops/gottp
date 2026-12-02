package guard

import "regexp"

// The guard's own secret-line rules, beyond the ones ported from Netconan
// (secrets.go). They are case-insensitive and catch the "name: value" and
// "name=value" forms of key-value text and JSON or YAML dumps, which
// Netconan's config-line rules don't:
//
//	Password: hunter2xyz     "password": "hunter2"     psk=…
//
// The name may go on after the keyword (password_hash), and the keyword may
// end a longer name after "_", "-" or a camelCase capital (api_token,
// snmpCommunity, md5Key), but not inside a word (monkey). Also: a password keyword in any case before its value
// (PASSWORD hunter2, with Netconan's optional level and encryption type), a
// bearer token (Authorization: Bearer …), and a PEM private key's first
// line, which says the lines after it are a key.
var guardSecretRules = compileGuardRules([]rawRule{
	{re: `(?:(?:^|[^A-Za-z0-9])(?:[A-Za-z0-9]*[_-])?(?i:password|passwd|secret|community|key|psk|token)|[a-z0-9](?:P(?i:assword|asswd|sk)|S(?i:ecret)|C(?i:ommunity)|K(?i:ey)|T(?i:oken)))[A-Za-z0-9_-]*"?\s*[:=]\s*("?[^\s"]+)`, group: 1},
	{re: `(?i)(?:^|[^-_a-z0-9])(?:password|passwd)(?: level \d+)?(?: \d+)? (\S+)`, group: 1},
	{re: `(?i)(?:^|[^a-z0-9])bearer ([A-Za-z0-9._~+/=-]+)`, group: 1},
	{re: `-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY(?: BLOCK)?-----`},
})

func compileGuardRules(rules []rawRule) [][]secretRule {
	var out [][]secretRule
	for i, r := range rules {
		out = append(out, []secretRule{{id: "guard-secret-" + itoa(i+1), re: regexp.MustCompile(r.re), group: r.group, skip: r.skip}})
	}
	return out
}
