package guard

// The secret-line rules below are ported to Go's RE2 from Netconan
// (https://github.com/intentionet/netconan, commit 0b05e94,
// netconan/default_pwd_regexes.py and netconan/sensitive_item_removal.py),
// Copyright 2018 Intentionet, licensed under the Apache License, Version 2.0
// (LICENSE-netconan in this folder). Netconan took its password and community
// rules from RANCID; that notice, which applies to them, follows and is kept
// in NOTICE in this folder:
//
// Copyright (c) 1997-2017 by Henry Kilmer and John Heasley
// All rights reserved.
//
// This code is derived from software contributed to and maintained by
// Henry Kilmer, John Heasley, Andrew Partan,
// Pete Whiting, Austin Schutz, and Andrew Fort.
//
// Redistribution and use in source and binary forms, with or without
// modification, are permitted provided that the following conditions
// are met:
// 1. Redistributions of source code must retain the above copyright
//    notice, this list of conditions and the following disclaimer.
// 2. Redistributions in binary form must reproduce the above copyright
//    notice, this list of conditions and the following disclaimer in the
//    documentation and/or other materials provided with the distribution.
// 3. Neither the name of RANCID nor the names of its
//    contributors may be used to endorse or promote products derived from
//    this software without specific prior written permission.
//
// THIS SOFTWARE IS PROVIDED BY Henry Kilmer, John Heasley AND CONTRIBUTORS
// ``AS IS'' AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED
// TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR
// PURPOSE ARE DISCLAIMED.  IN NO EVENT SHALL THE COMPANY OR CONTRIBUTORS
// BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR
// CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF
// SUBSTITUTE GOODS OR SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS
// INTERRUPTION) HOWEVER CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN
// CONTRACT, STRICT LIABILITY, OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE)
// ARISING IN ANY WAY OUT OF THE USE OF THIS SOFTWARE, EVEN IF ADVISED OF THE
// POSSIBILITY OF SUCH DAMAGE.
//
// How the port differs from Netconan's Python:
//
//   - Netconan puts a lookbehind before every rule: the rule starts at the
//     beginning of the line or after a character outside [-_a-zA-Z0-9]
//     (optionally followed by one space). RE2 has no lookbehind, so the port
//     consumes that character in a non-capturing group (allowedPrefix); the
//     capture groups keep their numbers.
//   - Rules written as a lookbehind followed by the value ((?<=snmp-community
//     )(\S+)) consume the lookbehind text instead. Netconan's prefix
//     lookbehind is always true after them (they end in a space, '"' or '>'),
//     so they are ported without it.
//   - isis password: the trailing lookahead (?=( level-\d)?) can always
//     match the empty string, so it is dropped.
//   - set community: the negative lookahead that skips BGP communities is a
//     check on the text from the value onwards (bgpCommunityRe) instead.
//   - Netconan skips a value in its 5.6k reserved-word list (config keywords
//     such as "encryption"). The guard has no such list: it would rather
//     flag a keyword, which a person can accept, than miss a secret.
//
// Netconan replaces the value; the guard reports it. A rule Netconan can only
// drop the line for (a nil group) reports the whole match as the value.

import (
	"regexp"
	"sort"
	"strings"
)

// secretRule is one ported rule: the regex and the number of the group that
// holds the secret, or 0 when the rule only says the line holds one.
type secretRule struct {
	id    string
	re    *regexp.Regexp
	group int
	// skip rejects a match from the text at the value onwards.
	skip func(rest string) bool
}

// allowedPrefix replaces Netconan's _ALLOWED_REGEX_PREFIX lookbehind.
const allowedPrefix = `(?:^ ?|[^-_a-zA-Z\d] ?)`

// bgpCommunityRe is Netconan's _IGNORED_COMMUNITIES, anchored at the value:
// a value that looks like a BGP community is not an SNMP community.
var bgpCommunityRe = regexp.MustCompile(`^(?:\d+|\S+ additive|(?:peeras|\$\w+|\d+):(?:peeras|\$\w+|\d+)|\([\S ]+\)|gshut|internet|local-AS|no-advertise|no-export|none)(?:\s|$)`)

type rawRule struct {
	re     string
	group  int
	prefix bool // put allowedPrefix before it
	skip   func(string) bool
}

// secretGroups are Netconan's rule groups, in its order (aws_regexes,
// default_pwd_line_regexes, default_com_line_regexes,
// extra_password_regexes). Within a group every rule runs; the first group
// with a match ends the search, as in Netconan.
var secretGroups = compileSecretGroups([][]rawRule{
	// aws_regexes
	{{re: `<pre_shared_key>(.{32})</pre_shared_key`, group: 1}},
	{{re: `PreSharedKey": "(.{32})`, group: 1}},
	// default_pwd_line_regexes
	{{re: `(?P<prefix>set (password|pksecret)( ENC)? )(\S+)`, group: 4, prefix: true}},
	{{re: `(?P<prefix>(password|passwd)( level \d+)?( \d+)? )(\S+)`, group: 5, prefix: true}},
	{{re: `(?P<prefix>username( \S+)+ (password|secret)( \d| sha512)? )(\S+)`, group: 5, prefix: true}},
	{{re: `(?P<prefix>(enable )?secret( \d)? )(\S+)`, group: 4, prefix: true}},
	{{re: `(?P<prefix>ip ftp password( \d)? )(\S+)`, group: 3, prefix: true}},
	{{re: `(?P<prefix>ip ospf authentication-key( \d)? )(\S+)`, group: 3, prefix: true}},
	{{re: `(?P<prefix>ip ospf message-digest-key \d+ md5( \d)? )(\S+)`, group: 3, prefix: true}},
	{{re: `(?P<prefix>authentication text )(\S+)`, group: 2, prefix: true}},
	{{re: `(?P<prefix>isis password )(\S+)`, group: 2, prefix: true}},
	{{re: `(?P<prefix>(domain-password|area-password) )(\S+)`, group: 3, prefix: true}},
	{{re: `(?P<prefix>ip ospf message-digest-key \d+ md5( \d)? )(\S+)`, group: 3, prefix: true}},
	{{re: `(?P<prefix>standby( \d*)? authentication( text| md5 key-string( \d)?)? )(\S+)`, group: 5, prefix: true}},
	{{re: `(?P<prefix>l2tp tunnel( \S+)? password( \d)? )(\S+)`, group: 4, prefix: true}},
	{{re: `(?P<prefix>digest secret( \d)? )(\S+)`, group: 3, prefix: true}},
	{{re: `(?P<prefix>ppp .* hostname )(\S+)`, group: 2, prefix: true}},
	{{re: `(?P<prefix>ppp .* password( \d)? )(\S+)`, group: 3, prefix: true}},
	{{re: `(?P<prefix>pre-shared-key( address( ipv6)?| hostname) \S+ key( \d)? )(\S+)`, group: 5, prefix: true}},
	{{re: `(?P<prefix>(ikev2 )?(local|remote)-authentication pre-shared-key )(\S+)`, group: 4, prefix: true}},
	{{re: `(?P<prefix>(\S )*pre-shared-key( remote| local)?( hex| hexadecimal| ascii-text| \d)? )(\S+)`, group: 5, prefix: true}},
	{{re: `(?P<prefix>(tacacs|radius)-server (\S+ )*key( \d)? )(\S+)`, group: 5, prefix: true}},
	{{re: `(?P<prefix>key( \d| hexadecimal)? )(\S{3,})`, group: 3, prefix: true}},
	{{re: `(?P<prefix>ntp authentication-key \d+ md5 )(\S+)`, group: 2, prefix: true}},
	{{re: `(?P<prefix>syscon( password| address \S+) )(\S+)`, group: 3, prefix: true}},
	{
		{re: `(?P<prefix>snmp-server user( \S+)+ (auth (md5|sha)) )(\S+)`, group: 5, prefix: true},
		{re: `(?P<prefix>snmp-server user( \S+)+ priv( 3des| aes( \d+)?| des)? )(\S+)`, group: 5, prefix: true},
	},
	{{re: `(?P<prefix>(crypto )?isakmp key( \d)? )(\S+)`, group: 4, prefix: true}},
	{{re: `(?P<prefix>set session-key (in|out)bound ah \d+ )(\S+)`, group: 3, prefix: true}},
	{
		{re: `(?P<prefix>set session-key (in|out)bound esp \d+ cipher? )(\S+)`, group: 3, prefix: true},
		{re: `(?P<prefix>set session-key (in|out)bound esp \d+(( cipher \S+)? authenticator) )(\S+)`, group: 5, prefix: true},
	},
	{{re: `(?P<prefix>(hello-)?authentication-key )([^;]+)`, group: 3, prefix: true}},
	{{re: `(cable shared-secret) (.*)`, prefix: true}},
	{{re: `(wpa-psk ascii|hex \d) (.*)`, prefix: true}},
	{{re: `(ldap-login-password) \S+(.*)`, prefix: true}},
	{{re: `((ikev1 )?(pre-shared-key (ascii-text |hexadecimal )?|key (ascii-text |hexadecimal )|failover key )).*(.*)`, prefix: true}},
	{{re: `(vpdn username (\S+) password)(.*)`, prefix: true}},
	{{re: `(key-string \d?)(.*)`, prefix: true}},
	{{re: `(message-digest-key \d+ md5 (7|encrypted)) (.*)`, prefix: true}},
	{{re: `(.*?neighbor.*?) (\S*) password (.*)`, prefix: true}},
	{{re: `(wlccp \S+ username (\S+)( .*)? password( \d)?) (\S+)(.*)`, prefix: true}},
	{{re: `(\S* )*md5 \d+ key [^ ;]+(.*)`, prefix: true}},
	{{re: `(\S* )*(secret|simple-password) [^ ;]+(.*)`, prefix: true}},
	{{re: `(\S* )*encrypted-password [^ ;]+(.*)`, prefix: true}},
	{{re: `(\S* )*ssh-(rsa|dsa) "(.*)`, prefix: true}},
	{{re: `(\S* )*((pre-shared-|)key (ascii-text|hexadecimal)) [^ ;]+(.*)`, prefix: true}},
	// default_com_line_regexes
	{{re: `(?P<prefix>(snmp-server (\S+ )*community)( [08])? )(\S+)`, group: 5, prefix: true}},
	{{re: `(?P<prefix>snmp-server host (\S+)( informs| traps| version (?:1|2c|3 \S+)| vrf \S+)* )(\S+)`, group: 4, prefix: true}},
	{{re: `(?P<prefix>(\S* )*snmp( \S+)* (community|trap-group) )([^ ;]+)`, group: 5, prefix: true}},
	// extra_password_regexes
	{{re: `encrypted-password (\S+)`}},
	{{re: `key "([^"]+)`, group: 1}},
	{{re: `key-hash sha256 (\S+)`, group: 1}},
	{{re: `set community (\S+)`, group: 1, skip: bgpCommunityRe.MatchString}},
	{{re: `snmp-server mib community-map ([^ :]+)`, group: 1}},
	{{re: `snmp-community (\S+)`, group: 1}},
	{{re: `("?\$9\$[^\s;"]+)`, group: 1, prefix: true}},
	{{re: `("?\$1\$[^\s;"]+)`, group: 1, prefix: true}},
})

func compileSecretGroups(groups [][]rawRule) [][]secretRule {
	out := make([][]secretRule, len(groups))
	for i, g := range groups {
		for j, r := range g {
			src := r.re
			if r.prefix {
				src = allowedPrefix + src
			}
			id := "secret-" + itoa(i+1)
			if len(g) > 1 {
				id += string(rune('a' + j))
			}
			out[i] = append(out[i], secretRule{id: id, re: regexp.MustCompile(src), group: r.group, skip: r.skip})
		}
	}
	return out
}

func itoa(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}

// Text Netconan allows around a secret, which is not part of it.
var (
	enclosingHead = []string{`\'`, `\"`, "'", `"`, " ", "[", "{"}
	enclosingTail = []string{`\'`, `\"`, "'", `"`, " ", "]", "}", ";", ","}
)

// unenclose strips the quotes and brackets around a value, as Netconan's
// _extract_enclosing_text does, and returns how many bytes it took from the
// front.
func unenclose(v string) (string, int) {
	head := 0
	for {
		before := v
		for _, h := range enclosingHead {
			if strings.HasPrefix(v, h) {
				v = v[len(h):]
				head += len(h)
			}
		}
		for _, t := range enclosingTail {
			v = strings.TrimSuffix(v, t)
		}
		if v == before {
			return v, head
		}
	}
}

// secretHits finds the secrets in one line with the ported rules and the
// guard's own (guardSecretRules). As in
// Netconan, runs of whitespace are read as one space; columns are mapped
// back to the line as written. With templateVars (a template's text), a
// placeholder ({{ … }}) is template syntax, not a secret
// (templateSecretHits).
func secretHits(line string, templateVars bool) []hit {
	if templateVars {
		return templateSecretHits(line)
	}
	return scanSecrets(line, false)
}

// scanSecrets runs the rules over one line. With skipVars, a value holding
// "{{" is (part of) a template variable and is dropped.
func scanSecrets(line string, skipVars bool) []hit {
	// Collapse whitespace, remembering where each byte came from.
	var b strings.Builder
	var origin []int
	inSpace := true // drops leading whitespace
	for i := 0; i < len(line); i++ {
		c := line[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\v' || c == '\f' {
			if !inSpace {
				b.WriteByte(' ')
				origin = append(origin, i)
			}
			inSpace = true
			continue
		}
		inSpace = false
		b.WriteByte(c)
		origin = append(origin, i)
	}
	text := strings.TrimSuffix(b.String(), " ")
	if text == "" {
		return nil
	}
	var out []hit
	var whole []hit // hits of rules that only say the line holds a secret
	for _, g := range append(secretGroups, guardSecretRules...) {
		for _, r := range g {
			for _, m := range r.re.FindAllStringSubmatchIndex(text, -1) {
				s, e := m[0], m[1]
				if r.group > 0 {
					s, e = m[2*r.group], m[2*r.group+1]
					if s < 0 {
						continue
					}
				} else {
					// The whole match, without the allowed prefix.
					for s < e && !isAlnum(text[s]) && text[s] != '$' && text[s] != '"' {
						s++
					}
				}
				if r.skip != nil && r.skip(text[s:]) {
					continue
				}
				raw := text[s:e]
				lead := len(raw) - len(strings.TrimLeft(raw, " "))
				v, head := unenclose(strings.TrimSpace(raw))
				if v == "" || (skipVars && strings.Contains(v, "{{")) {
					continue
				}
				col := s + lead + head
				h := hit{col: origin[col], value: v, kind: KindSecret, rule: r.id}
				if r.group == 0 {
					h.end = origin[col+len(v)-1] + 1
					whole = append(whole, h)
				} else {
					out = append(out, h)
				}
			}
		}
	}
	// Every rule group runs (Netconan stops at the first group with a
	// match), so every secret on a line is found. A whole-match hit is
	// dropped when a rule found a value inside it: the value is the
	// secret, and the line is covered.
	// Whole-match hits that overlap each other on the line are one
	// finding: the first, widened to cover the others.
	sort.SliceStable(whole, func(i, j int) bool { return whole[i].col < whole[j].col })
	var merged []hit
	for _, w := range whole {
		if n := len(merged); n > 0 && w.col < merged[n-1].end {
			if w.end > merged[n-1].end {
				m := &merged[n-1]
				m.value = line[m.col:w.end]
				m.end = w.end
			}
			continue
		}
		merged = append(merged, w)
	}
	for _, w := range merged {
		covered := false
		for _, h := range out {
			covered = covered || (h.col >= w.col && h.col < w.end)
		}
		if !covered {
			w.end = 0
			out = append(out, w)
		}
	}
	return out
}
