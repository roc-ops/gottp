package input

import (
	"regexp"
	"strings"
)

// pyNotSpace is Python's \S for str patterns: anything but Python's
// whitespace (str.isspace).
const pyNotSpace = `[^\t\n\v\f\r\x1c-\x1f \x{85}\p{Z}]`

// hostnameREs are TTP's gethostname regexes, tried in order; the first
// match's group 1 is the hostname. TTP ends each with .*(?=\n), the rest of
// the line followed by a newline; RE2 has no lookahead, so the newline is
// matched instead, which finds the same first match.
var hostnameREs = func() []*regexp.Regexp {
	S := pyNotSpace
	res := []string{
		`\n` + S + `{1,2}:(` + S + `+?)[>#].*\n`, // alu_sros: A:hostname>, *A:hostname#
		`\n` + S + `+:(` + S + `+)#.*\n`,         // ios_xr: RP/0/4/CPU0:hostname#
		`\n(` + S + `+)#.*\n`,                    // ios_priv: hostname#
		`\n` + S + `*@(` + S + `+)>.*\n`,         // juniper: user@hostname>
		`\n<(` + S + `+)>.*\n`,                   // huawei: <hostname>
		`\n(` + S + `+)>.*\n`,                    // ios_exec: hostname>
		`\n(` + S + `+ \(` + S + `+\)) #.*\n`,    // fortigate: hostname (Default) #
	}
	out := make([]*regexp.Regexp, len(res))
	for i, re := range res {
		out[i] = regexp.MustCompile(re)
	}
	return out
}()

// Hostname ports TTP's gethostname (ttp/variable/gethostname.py): the
// hostname from the first prompt one of hostnameREs finds in text (a
// datum's DATATEXT, "\n" + data + "\n\n"), with leading byte order mark
// characters stripped. ok is false when no prompt is found.
func Hostname(text string) (hostname string, ok bool) {
	for _, re := range hostnameREs {
		m := re.FindStringSubmatch(text)
		if m == nil {
			continue
		}
		h := m[1]
		// TTP strips each BOM with str.lstrip, which takes a set of
		// characters.
		for _, bom := range []string{"\u00ef\u00bb\u00bf", "\u00fe\u00ff", "\u00ff\u00fe", "\ufeff"} {
			h = strings.TrimLeft(h, bom)
		}
		return h, true
	}
	return "", false
}
