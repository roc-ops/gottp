package yang

import (
	"encoding/json"
	"errors"
	"io/fs"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// osFS reads the test data from disk.
type osFS struct{}

func (osFS) ReadFile(p string) ([]byte, error)       { return os.ReadFile(p) }
func (osFS) ReadDir(d string) ([]fs.DirEntry, error) { return os.ReadDir(d) }

// ysTestCase is an instance validated by validate_yangson's port and by
// yangson. want is yangson 1.6.7's outcome (TestYangsonInstanceOracle
// checks it against yangson): "valid", or the last line of yangson's
// traceback. unsupported, when set, is a substring of the error gottp
// fails with instead: an instance it can't decide as yangson does.
type ysTestCase struct {
	name        string
	model       string // "t-ys" (testdata/yangson) or "ietf" (the TTP suite's modules)
	data        string
	scope       string
	ctype       string
	xml         bool
	want        string
	wantXML     string
	unsupported string
}

const ysBase = `"x1": "v", "st": {"counter": 1}`

func ysTop(members string) string {
	if members != "" {
		members = ", " + members
	}
	return `{"t-ys:top": {` + ysBase + members + `}}`
}

var ysCases = []ysTestCase{
	{name: "base", data: ysTop(""), want: "valid"},
	{name: "empty instance", data: `{}`, want: "yangson.exceptions.SchemaError: {/} missing-data: expected 't-ys:top'"},
	{name: "not an object", data: `[1]`, want: "yangson.exceptions.RawTypeError: {} expected object"},
	{name: "unqualified top", data: `{"top": {}}`, want: "yangson.exceptions.RawMemberError: /top"},
	{name: "unknown member", data: ysTop(`"zz": 1`), want: "yangson.exceptions.RawMemberError: /t-ys:top/zz"},
	{name: "qualified inner member", data: `{"t-ys:top": {"t-ys:x1": "v", "st": {"counter": 1}}}`, want: "valid"},
	{name: "missing mandatory choice", data: `{"t-ys:top": {"st": {"counter": 1}}}`, want: "TypeError: object of type 'NoneType' has no len()"},
	{name: "missing nonconfig container", data: `{"t-ys:top": {"x1": "v"}}`, want: "yangson.exceptions.SchemaError: {/t-ys:top} missing-data: expected 'st'"},
	{name: "missing nonconfig container, config", data: `{"t-ys:top": {"x1": "v"}}`, ctype: "config", want: "valid"},
	{name: "nonconfig member in config", data: ysTop(""), ctype: "config", want: "yangson.exceptions.SchemaError: {/t-ys:top} config member-not-allowed: st"},
	{name: "config member in nonconfig", data: `{"t-ys:top": {"st": {"counter": 1}, "s": "a"}}`, ctype: "nonconfig", want: "yangson.exceptions.SchemaError: {/t-ys:top} nonconfig member-not-allowed: s"},
	{name: "nonconfig only", data: `{"t-ys:top": {"st": {"counter": 1}}}`, ctype: "nonconfig", want: "TypeError: object of type 'NoneType' has no len()"},
	{name: "nonconfig only, choice taken", data: `{"t-ys:top": {"st": {"counter": 1}, "x1": "v"}}`, ctype: "nonconfig", want: "yangson.exceptions.SchemaError: {/t-ys:top} nonconfig member-not-allowed: x1"},
	{name: "two choice cases", data: ysTop(`"a1": "x", "c3": "y"`), want: "yangson.exceptions.SchemaError: {/t-ys:top} member-not-allowed: c3"},
	{name: "choice case mandatory", data: ysTop(`"a1": "x"`), want: "valid"},
	{name: "case with mandatory", data: ysTop(`"b1": "x"`), want: "valid"},
	{name: "both mandatory choice", data: ysTop(`"x2": "x"`), want: "yangson.exceptions.SchemaError: {/t-ys:top} member-not-allowed: x2"},
	{name: "string type", data: ysTop(`"s": 1`), want: "yangson.exceptions.RawTypeError: {/t-ys:top/s} expected string value"},
	{name: "int8 range", data: ysTop(`"n8": 200`), want: "yangson.exceptions.YangTypeError: {/t-ys:top/n8} invalid-type: expected int8"},
	{name: "int8 float", data: ysTop(`"n8": 2.0`), want: "yangson.exceptions.RawTypeError: {/t-ys:top/n8} expected int8 value"},
	{name: "int8 bool", data: ysTop(`"n8": true`), want: "yangson.exceptions.RawTypeError: {/t-ys:top/n8} expected int8 value"},
	{name: "int8 string", data: ysTop(`"n8": "5"`), want: "yangson.exceptions.RawTypeError: {/t-ys:top/n8} expected int8 value"},
	{name: "uint32 negative", data: ysTop(`"u32": -1`), want: "yangson.exceptions.YangTypeError: {/t-ys:top/u32} invalid-type: expected uint32"},
	{name: "int64 string", data: ysTop(`"i64": " -12 "`), want: "valid"},
	{name: "int64 number", data: ysTop(`"i64": 12`), want: "yangson.exceptions.RawTypeError: {/t-ys:top/i64} expected int64 value"},
	{name: "int64 underscore", data: ysTop(`"i64": "1_000"`), want: "valid"},
	{name: "int64 bad", data: ysTop(`"i64": "1.5"`), want: "yangson.exceptions.RawTypeError: {/t-ys:top/i64} expected int64 value"},
	{name: "uint64 range", data: ysTop(`"u64": "-1"`), want: "yangson.exceptions.YangTypeError: {/t-ys:top/u64} invalid-type: expected uint64"},
	{name: "typedef range", data: ysTop(`"pct": 101`), want: "yangson.exceptions.YangTypeError: {/t-ys:top/pct} invalid-type: not in range"},
	{name: "typedef range ok", data: ysTop(`"pct": 100`), want: "valid"},
	{name: "length", data: ysTop(`"nm": "abcdefghi"`), want: "yangson.exceptions.YangTypeError: {/t-ys:top/nm} invalid-type: invalid length"},
	{name: "pattern", data: ysTop(`"nm": "9a"`), want: "yangson.exceptions.YangTypeError: {/t-ys:top/nm} invalid-type: pattern '[a-z][a-z0-9]*': 9a"},
	{name: "decimal ok", data: ysTop(`"d2": "1.234"`), want: "valid"},
	{name: "decimal number", data: ysTop(`"d2": 1.5`), want: "yangson.exceptions.RawTypeError: {/t-ys:top/d2} expected decimal64 value"},
	{name: "decimal range", data: ysTop(`"d2": "10.51"`), want: "yangson.exceptions.YangTypeError: {/t-ys:top/d2} invalid-type: not in range"},
	{name: "decimal rounds into range", data: ysTop(`"d2": "10.504"`), want: "valid"},
	{name: "decimal bad", data: ysTop(`"d2": "x"`), want: "yangson.exceptions.RawTypeError: {/t-ys:top/d2} expected decimal64 value"},
	{name: "decimal exponent", data: ysTop(`"d2": "1e1"`), want: "valid"},
	{name: "boolean", data: ysTop(`"b": "true"`), want: "yangson.exceptions.RawTypeError: {/t-ys:top/b} expected boolean value"},
	{name: "empty ok", data: ysTop(`"e": [null]`), want: "valid"},
	{name: "empty bad", data: ysTop(`"e": null`), want: "yangson.exceptions.RawTypeError: {/t-ys:top/e} expected empty value"},
	{name: "enum", data: ysTop(`"en": "sideways"`), want: "yangson.exceptions.YangTypeError: {/t-ys:top/en} invalid-type: expected enumeration"},
	{name: "bits ok", data: ysTop(`"bits": "x  y"`), want: "valid"},
	{name: "bits bad", data: ysTop(`"bits": "x w"`), want: "yangson.exceptions.YangTypeError: {/t-ys:top/bits} invalid-type: unknown bit w"},
	{name: "binary ok", data: ysTop(`"bin": "AQID"`), want: "valid"},
	{name: "binary bad", data: ysTop(`"bin": "AQI"`), want: "yangson.exceptions.RawTypeError: {/t-ys:top/bin} expected binary value"},
	{name: "binary length", data: ysTop(`"bin": "AQIDBAU="`), want: "yangson.exceptions.YangTypeError: {/t-ys:top/bin} invalid-type: invalid length"},
	{name: "identityref ok", data: ysTop(`"idr": "t-ys:b-id"`), want: "valid"},
	{name: "identityref unprefixed", data: ysTop(`"idr": "a-id"`), want: "valid"},
	{name: "identityref base itself", data: ysTop(`"idr": "base-id"`), want: "yangson.exceptions.YangTypeError: {/t-ys:top/idr} invalid-type: 't-ys:base-id' not derived from 't-ys:base-id'"},
	{name: "identityref other", data: ysTop(`"idr": "t-ys:other"`), want: "yangson.exceptions.YangTypeError: {/t-ys:top/idr} invalid-type: 't-ys:other' not derived from 't-ys:base-id'"},
	{name: "identityref unknown module", data: ysTop(`"idr": "zz:a-id"`), want: "yangson.exceptions.YangTypeError: {/t-ys:top/idr} invalid-type: 'zz:a-id' not derived from 't-ys:base-id'"},
	{name: "union int", data: ysTop(`"un": 5`), want: "valid"},
	{name: "union enum", data: ysTop(`"un": "auto"`), want: "valid"},
	{name: "union bad", data: ysTop(`"un": 11`), want: "yangson.exceptions.RawTypeError: {/t-ys:top/un} expected union value"},
	{name: "union string number", data: ysTop(`"un": "5"`), want: "yangson.exceptions.RawTypeError: {/t-ys:top/un} expected union value"},
	{name: "leafref ok", data: ysTop(`"lr": "a", "items": {"item": [{"name": "a"}]}`), want: "valid"},
	{name: "leafref missing", data: ysTop(`"lr": "b", "items": {"item": [{"name": "a"}]}`), want: "yangson.exceptions.SemanticError: {/t-ys:top/lr} instance-required"},
	{name: "leafref missing, syntax", data: ysTop(`"lr": "b"`), scope: "syntax", want: "valid"},
	{name: "leafref no instance required", data: ysTop(`"lr2": "zz"`), want: "valid"},
	{name: "feature leaf", data: ysTop(`"fl": "a"`), want: "valid"},
	{name: "feature off leaf", data: ysTop(`"fl2": "a"`), want: "yangson.exceptions.RawMemberError: /t-ys:top/fl2"},
	{name: "leaf-list ok", data: ysTop(`"ll": ["a", "b"]`), want: "valid"},
	{name: "leaf-list not array", data: ysTop(`"ll": "a"`), want: "yangson.exceptions.RawTypeError: {/t-ys:top/ll} expected array"},
	{name: "leaf-list repeated", data: ysTop(`"ll": ["a", "a"]`), want: "yangson.exceptions.SemanticError: {/t-ys:top/ll} repeated-leaf-list-value"},
	{name: "leaf-list too many", data: ysTop(`"ll": ["a", "b", "c", "d"]`), want: "yangson.exceptions.SemanticError: {/t-ys:top/ll} too-many-elements"},
	{name: "leaf-list entry type", data: ysTop(`"ll": ["a", 1]`), want: "yangson.exceptions.RawTypeError: {/t-ys:top/ll/1} expected string value"},
	{name: "nonconfig leaf-list repeated", data: ysTop(`"lln": [1, 1]`), want: "valid"},
	{name: "leaf-list entry range", data: ysTop(`"lln": [1, 300]`), want: "yangson.exceptions.YangTypeError: {/t-ys:top/lln[.=\"300\"]} invalid-type: expected int8"},
	{name: "presence container missing child", data: ysTop(`"pres": {}`), want: "yangson.exceptions.SchemaError: {/t-ys:top/pres} missing-data: expected 'm'"},
	{name: "presence container ok", data: ysTop(`"pres": {"m": "a"}`), want: "valid"},
	{name: "container not object", data: ysTop(`"np": "x"`), want: "yangson.exceptions.RawTypeError: {/t-ys:top/np} expected object"},
	{name: "list ok", data: ysTop(`"items": {"item": [{"name": "a", "val": 1}, {"name": "b", "val": 2}]}`), want: "valid"},
	{name: "list not array", data: ysTop(`"items": {"item": {"name": "a"}}`), want: "yangson.exceptions.RawTypeError: {/t-ys:top/items/item} expected array"},
	{name: "list entry not object", data: ysTop(`"items": {"item": ["a"]}`), want: "yangson.exceptions.RawTypeError: {/t-ys:top/items/item/0} expected object"},
	{name: "list entry member type", data: ysTop(`"items": {"item": [{"name": "a", "val": "x"}]}`), want: "yangson.exceptions.RawTypeError: {/t-ys:top/items/item=a/val} expected int32 value"},
	{name: "list entry key missing in raw path", data: ysTop(`"items": {"item": [{"val": "x"}]}`), want: "yangson.exceptions.RawTypeError: {/t-ys:top/items/item=<missing>/val} expected int32 value"},
	{name: "list key missing", data: ysTop(`"items": {"item": [{"val": 1}]}`), want: "yangson.exceptions.SchemaError: {/t-ys:top/items/item[1]} list-key-missing: name"},
	{name: "list key missing, syntax", data: ysTop(`"items": {"item": [{"val": 1}]}`), scope: "syntax", want: "yangson.exceptions.SchemaError: {/t-ys:top/items/item[1]} missing-data: expected 'name'"},
	{name: "list duplicate key", data: ysTop(`"items": {"item": [{"name": "a"}, {"name": "a"}]}`), want: "yangson.exceptions.SemanticError: {/t-ys:top/items/item} non-unique-key: 'a'"},
	{name: "list duplicate key, syntax", data: ysTop(`"items": {"item": [{"name": "a"}, {"name": "a"}]}`), scope: "syntax", want: "valid"},
	{name: "list two-key duplicate", data: ysTop(`"items": {"k2": [{"a": "x", "b": 1}, {"a": "x", "b": 1}]}`), want: "yangson.exceptions.SemanticError: {/t-ys:top/items/k2} non-unique-key: ('x', 1)"},
	{name: "list two keys route", data: ysTop(`"items": {"k2": [{"a": "x", "b": 200}]}`), want: "yangson.exceptions.YangTypeError: {/t-ys:top/items/k2[a=\"x\"][b=\"200\"]/b} invalid-type: expected int8"},
	{name: "list unique", data: ysTop(`"items": {"item": [{"name": "a", "val": 1}, {"name": "b", "val": 1}]}`), want: "yangson.exceptions.SemanticError: {/t-ys:top/items/item} data-not-unique: entry 1"},
	{name: "list unique absent", data: ysTop(`"items": {"item": [{"name": "a"}, {"name": "b"}]}`), want: "valid"},
	{name: "list too many", data: ysTop(`"items": {"item": [{"name": "a"}, {"name": "b"}, {"name": "c"}, {"name": "d"}]}`), want: "yangson.exceptions.SemanticError: {/t-ys:top/items/item} too-many-elements"},
	{name: "keyless list", data: ysTop(`"items": {"kl": [{"v": "a"}, {"v": "a"}]}`), want: "valid"},
	{name: "keyless list entry not object", data: ysTop(`"items": {"kl": [1]}`), want: "yangson.exceptions.RawTypeError: {/t-ys:top/items/kl=} expected object"},
	{name: "keyless list route", data: ysTop(`"items": {"kl": [{"v": "a"}, {"v": "a", "zz": 1}]}`), want: "yangson.exceptions.RawMemberError: /t-ys:top/items/kl=/zz"},
	{name: "when false container", data: ysTop(`"items": {"item": [{"name": "a", "w": {"q": "x"}}]}`), want: "yangson.exceptions.SchemaError: {/t-ys:top/items/item[name=\"a\"]} member-not-allowed: w"},
	{name: "when true container", data: ysTop(`"items": {"item": [{"name": "a", "kind": "special", "w": {"q": "x"}}]}`), want: "valid"},
	{name: "when mandatory leaf", data: ysTop(`"items": {"item": [{"name": "a", "kind": "wl"}]}`), want: "yangson.exceptions.SchemaError: {/t-ys:top/items/item[name=\"a\"]} missing-data: expected 'wl'"},
	{name: "must false", data: ysTop(`"items": {"item": [{"name": "a", "mustl": 3}]}`), want: "yangson.exceptions.SemanticError: {/t-ys:top/items/item[name=\"a\"]/mustl} must-violation: too small"},
	{name: "must true", data: ysTop(`"items": {"item": [{"name": "a", "mustl": 7}]}`), want: "valid"},
	{name: "must false, syntax", data: ysTop(`"items": {"item": [{"name": "a", "mustl": 3}]}`), scope: "syntax", want: "valid"},
	{name: "uses when true missing", data: ysTop(`"s": "addr"`), want: "yangson.exceptions.SchemaError: {/t-ys:top} missing-data: expected 'ip'"},
	{name: "uses when false data", data: ysTop(`"ip": "1.1.1.1"`), want: "yangson.exceptions.SchemaError: {/t-ys:top} member-not-allowed: ip"},
	{name: "uses when true ok", data: ysTop(`"s": "addr", "ip": "1.1.1.1", "plen": 24`), want: "valid"},
	{name: "augment when true missing", data: ysTop(`"s": "aug"`), want: "yangson.exceptions.SchemaError: {/t-ys:top} missing-data: expected 'aug-leaf'"},
	{name: "augment when true ok", data: ysTop(`"s": "aug", "aug-leaf": "x"`), want: "valid"},
	{name: "augment when false", data: ysTop(`"aug-leaf": "x"`), want: "yangson.exceptions.SchemaError: {/t-ys:top} member-not-allowed: aug-leaf"},
	{name: "several missing", data: ysTop(`"req": {}`), want: "yangson.exceptions.SchemaError: {/t-ys:top/req} missing-data: expected one of 'rl', 'rq2', 'rq'"},
	{name: "list min-elements", data: ysTop(`"req": {"rq": "a", "rq2": "b", "rl": []}`), want: "yangson.exceptions.SemanticError: {/t-ys:top/req/rl} too-few-elements"},
	{name: "deprecated mandatory absent", data: ysTop(""), want: "valid"},
	{name: "string null", data: ysTop(`"s": null`), want: "yangson.exceptions.RawTypeError: {/t-ys:top/s} expected string value"},
	{name: "string float", data: ysTop(`"s": 1.5`), want: "yangson.exceptions.RawTypeError: {/t-ys:top/s} expected string value"},
	{name: "leaf object", data: ysTop(`"s": {"a": 1}`), want: "yangson.exceptions.RawTypeError: {/t-ys:top/s} expected string value"},
	{name: "anydata", data: ysTop(`"any": {"x": [1, {"y": null}]}`), want: "valid"},
	{name: "identityref leaf-list route", data: ysTop(`"idl": ["a-id", "other"]`), want: `yangson.exceptions.YangTypeError: {/t-ys:top/idl[.="('other', 't-ys')"]} invalid-type: 't-ys:other' not derived from 't-ys:base-id'`},
	{name: "single-case choice in nonconfig", data: `{"t-ys:top": {"st": {"counter": 1}, "solo": "a"}}`, ctype: "nonconfig", want: "yangson.exceptions.SchemaError: {/t-ys:top} nonconfig member-not-allowed: solo"},
	{name: "when with a predicate", data: ysTop(`"wp": "a"`), want: "yangson.exceptions.SchemaError: {/t-ys:top} member-not-allowed: wp"},
	{name: "when with a predicate, true", data: ysTop(`"wp": "a", "items": {"item": [{"name": "x"}]}`), want: "valid"},
	{name: "must with an absolute path", data: ysTop(`"mabs": "a"`), want: "valid"},
	{name: "must with an absolute path, false", data: ysTop(`"mabs": "a", "ll": ["a", "b"]`), want: "yangson.exceptions.SemanticError: {/t-ys:top/mabs} must-violation"},
	{name: "must with an absolute path, syntax", data: ysTop(`"mabs": "a"`), scope: "syntax", want: "valid"},
	{name: "container when false", data: ysTop(`"wc": {"wcl": "a"}`), want: "yangson.exceptions.SchemaError: {/t-ys:top} member-not-allowed: wc"},
	{name: "container when true", data: ysTop(`"s": "wc", "wc": {"wcl": "a"}`), want: "valid"},
	{name: "int beyond int64", data: ysTop(`"u32": 123456789012345678901234567890`), want: "yangson.exceptions.YangTypeError: {/t-ys:top/u32} invalid-type: expected uint32"},
	{name: "decimal too precise", data: ysTop(`"d2": "12345678901234567890123456789"`), want: "yangson.exceptions.RawTypeError: {/t-ys:top/d2} expected decimal64 value"},
	{name: "decimal whitespace", data: ysTop(`"d2": " 1.5 "`), want: "valid"},
	{name: "decimal trailing underscore", data: ysTop(`"d2": "1_"`), want: "valid"},
	{name: "decimal underscores", data: ysTop(`"d2": "_1__0._0_"`), want: "valid"},
	{name: "decimal underscore in exponent", data: ysTop(`"d2": "1e_1"`), want: "valid"},
	{name: "decimal Arabic-Indic digits", data: ysTop(`"d2": "١٢.٥"`), want: "yangson.exceptions.YangTypeError: {/t-ys:top/d2} invalid-type: not in range"},
	{name: "decimal fullwidth digits", data: ysTop(`"d2": "\uff13"`), want: "valid"},
	{name: "decimal Unicode exponent", data: ysTop(`"d2": "1e\u0663"`), want: "yangson.exceptions.YangTypeError: {/t-ys:top/d2} invalid-type: not in range"},
	{name: "decimal Unicode spaces", data: ysTop(`"d2": "\u3000\u00a01.5\u2028"`), want: "valid"},
	{name: "decimal inner space", data: ysTop(`"d2": "_ 1"`), want: "yangson.exceptions.RawTypeError: {/t-ys:top/d2} expected decimal64 value"},
	{name: "decimal infinity", data: ysTop(`"d2": "-Infinity"`), want: "yangson.exceptions.RawTypeError: {/t-ys:top/d2} expected decimal64 value"},
	{name: "decimal sNaN", data: ysTop(`"d2": "sNaN"`), want: "yangson.exceptions.RawTypeError: {/t-ys:top/d2} expected decimal64 value"},
	{name: "decimal NaN", data: ysTop(`"d2": "NaN"`), unsupported: "is a NaN"},
	{name: "decimal zero-width space", data: ysTop(`"d2": "1\u200b"`), want: "yangson.exceptions.RawTypeError: {/t-ys:top/d2} expected decimal64 value"},
	{name: "binary with newline", data: ysTop(`"bin": "AQ\nID"`), want: "yangson.exceptions.RawTypeError: {/t-ys:top/bin} expected binary value"},
	{name: "key with unicode", data: ysTop(`"items": {"item": [{"name": "é\"x", "val": "q"}]}`), want: "yangson.exceptions.RawTypeError: {/t-ys:top/items/item=é\"x/val} expected int32 value"},
	{name: "key route json", data: ysTop(`"items": {"item": [{"name": "é\"x", "val": 1, "mustl": 1}]}`), want: `yangson.exceptions.SemanticError: {/t-ys:top/items/item[name="\u00e9\"x"]/mustl} must-violation: too small`},
	{name: "xml", data: `{"t-ys:top": {"bits": "x y", "d2": "1.5", "e": [null], "idr": "b-id", "items": {"item": [{"name": "a", "val": 1}]}, "ll": ["p", "q"], "s": "a&b", "st": {"counter": 1}, "x1": "v"}}`, xml: true, want: "valid",
		wantXML: `<content-data xmlns="urn:ietf:params:xml:ns:yang:ietf-yang-instance-data"><top xmlns="urn:t:t-ys"><bits>y x</bits><d2>1.5</d2><e /><idr xmlns:t-ys="urn:t:t-ys">t-ys:b-id</idr><items><item><name>a</name><val>1</val></item></items><ll>p</ll><ll>q</ll><s>a&amp;b</s><st><counter>1</counter></st><x1>v</x1></top></content-data>`},

	{name: "anydata xml, empty object", data: `{"t-ys:top": {"any": {}, "st": {"counter": 1}, "x1": "v"}}`, xml: true, want: "valid",
		wantXML: `<content-data xmlns="urn:ietf:params:xml:ns:yang:ietf-yang-instance-data"><top xmlns="urn:t:t-ys"><any /><st><counter>1</counter></st><x1>v</x1></top></content-data>`},
	{name: "anydata xml, scalar", data: `{"t-ys:top": {"any": "a<b", "st": {"counter": 1}, "x1": "v"}}`, xml: true, want: "valid",
		wantXML: `<content-data xmlns="urn:ietf:params:xml:ns:yang:ietf-yang-instance-data"><top xmlns="urn:t:t-ys"><any /><st><counter>1</counter></st><x1>v</x1></top></content-data>`},
	{name: "anydata xml, object", data: ysTop(`"any": {"q": 1}`), xml: true, want: "AttributeError: 'AnydataNode' object has no attribute 'get_data_child'"},
	{name: "anydata xml, array", data: ysTop(`"any": [1]`), xml: true, want: "NotImplementedError"},
	{name: "metadata", data: ysTop(`"@x1": {}`), want: "valid"},
	{name: "undefined annotation", data: ysTop(`"@x1": {"m": 1}`), want: "yangson.exceptions.UndefinedAnnotation: {/t-ys:top/x1} Undefined annotation 'm'"},

	// The TTP suite's modules (ietf-interfaces, ietf-ip).
	{name: "ietf ok", model: "ietf", data: `{"ietf-interfaces:interfaces": {"interface": [{"name": "a", "type": "iana-if-type:ethernetCsmacd", "admin-status": "up", "oper-status": "up", "if-index": 1, "statistics": {"discontinuity-time": "1970-01-01T00:00:00+00:00"}}]}}`, want: "valid"},
	{name: "ietf missing state", model: "ietf", data: `{"ietf-interfaces:interfaces": {"interface": [{"name": "a", "type": "iana-if-type:ethernetCsmacd"}]}}`, want: "yangson.exceptions.SchemaError: {/ietf-interfaces:interfaces/interface[name=\"a\"]} missing-data: expected one of 'admin-status', 'oper-status', 'if-index', 'statistics'"},
	{name: "ietf config", model: "ietf", ctype: "config", data: `{"ietf-interfaces:interfaces": {"interface": [{"name": "a", "type": "iana-if-type:ethernetCsmacd", "ietf-ip:ipv4": {"mtu": 1500, "address": [{"ip": "10.0.0.1", "prefix-length": 24}]}}]}}`, want: "valid"},
	{name: "ietf netmask feature", model: "ietf", ctype: "config", data: `{"ietf-interfaces:interfaces": {"interface": [{"name": "a", "type": "iana-if-type:ethernetCsmacd", "ietf-ip:ipv4": {"address": [{"ip": "10.0.0.1", "netmask": "255.0.0.0"}]}}]}}`, want: "valid"},
	{name: "ietf ip pattern", model: "ietf", ctype: "config", data: `{"ietf-interfaces:interfaces": {"interface": [{"name": "a", "type": "iana-if-type:ethernetCsmacd", "ietf-ip:ipv4": {"address": [{"ip": "10.0.0.300", "prefix-length": 24}]}}]}}`, want: `yangson.exceptions.YangTypeError: {/ietf-interfaces:interfaces/interface[name="a"]/ietf-ip:ipv4/address[ip="10.0.0.300"]/ip} invalid-type: pattern '(([0-9]|[1-9][0-9]|1[0-9][0-9]|2[0-4][0-9]|25[0-5])\.){3}([0-9]|[1-9][0-9]|1[0-9][0-9]|2[0-4][0-9]|25[0-5])(%[\p{N}\p{L}]+)?': 10.0.0.300`},
	{name: "ietf mtu range", model: "ietf", ctype: "config", data: `{"ietf-interfaces:interfaces": {"interface": [{"name": "a", "type": "iana-if-type:ethernetCsmacd", "ietf-ip:ipv4": {"mtu": 9}}]}}`, want: "yangson.exceptions.YangTypeError: {/ietf-interfaces:interfaces/interface[name=\"a\"]/ietf-ip:ipv4/mtu} invalid-type: not in range"},
	{name: "ietf config with state", model: "ietf", ctype: "config", data: `{"ietf-interfaces:interfaces": {"interface": [{"name": "a", "type": "iana-if-type:ethernetCsmacd", "oper-status": "up"}]}}`, want: "yangson.exceptions.SchemaError: {/ietf-interfaces:interfaces/interface[name=\"a\"]} config member-not-allowed: oper-status"},
	{name: "ietf type not derived", model: "ietf", ctype: "config", data: `{"ietf-interfaces:interfaces": {"interface": [{"name": "a", "type": "ethernetCsmacd"}]}}`, want: "yangson.exceptions.YangTypeError: {/ietf-interfaces:interfaces/interface[name=\"a\"]/type} invalid-type: 'ietf-interfaces:ethernetCsmacd' not derived from 'ietf-interfaces:interface-type'"},
	{name: "ietf xml", model: "ietf", ctype: "config", xml: true, data: `{"ietf-interfaces:interfaces": {"interface": [{"enabled": false, "ietf-ip:ipv4": {"mtu": 1500}, "name": "a", "type": "iana-if-type:ethernetCsmacd"}]}}`, want: "valid",
		wantXML: `<content-data xmlns="urn:ietf:params:xml:ns:yang:ietf-yang-instance-data"><interfaces xmlns="urn:ietf:params:xml:ns:yang:ietf-interfaces"><interface><enabled>false</enabled><ipv4 xmlns="urn:ietf:params:xml:ns:yang:ietf-ip"><mtu>1500</mtu></ipv4><name>a</name><type xmlns:iana-if-type="urn:ietf:params:xml:ns:yang:iana-if-type">iana-if-type:ethernetCsmacd</type></interface></interfaces></content-data>`},
	{name: "ietf higher-layer-if leafref", model: "ietf", data: `{"ietf-interfaces:interfaces": {"interface": [{"name": "a", "type": "iana-if-type:ethernetCsmacd", "admin-status": "up", "oper-status": "up", "if-index": 1, "statistics": {"discontinuity-time": "1970-01-01T00:00:00+00:00"}, "higher-layer-if": ["b"]}]}}`, want: "yangson.exceptions.SemanticError: {/ietf-interfaces:interfaces/interface[name=\"a\"]/higher-layer-if[.=\"b\"]} instance-required"},
}

const ietfDir = "../../test/ttpsuite/testdata/pytest/yang_modules"

func ysModel(t *testing.T, name string) *YangsonModel {
	t.Helper()
	var dir, lib string
	switch name {
	case "", "t-ys":
		dir = "testdata/yangson"
		b, err := os.ReadFile(filepath.Join(dir, "t-ys-lib.json"))
		if err != nil {
			t.Fatal(err)
		}
		lib = string(b)
	case "ietf":
		dir = ietfDir
		var err error
		if lib, err = MakeYangsonLibrary(osFS{}, dir); err != nil {
			t.Fatal(err)
		}
	}
	m, err := LoadYangsonModel(osFS{}, lib, dir)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return m
}

// ysRun validates c with gottp's port: "valid", the yangson error, or the
// unsupported error.
func ysRun(t *testing.T, m *YangsonModel, c ysTestCase) (got, xml string) {
	t.Helper()
	data := pyJSON(t, c.data)
	inst, err := m.Cook(data)
	if err == nil {
		scope := map[string]int{"": ScopeAll, "all": ScopeAll, "syntax": ScopeSyntax, "semantics": ScopeSemantics}[c.scope]
		ct, _ := ContentType(map[string]string{"": "all"}[c.ctype] + c.ctype)
		err = inst.Validate(scope, ct)
	}
	if err == nil {
		if c.xml {
			x, xerr := inst.XML()
			if xerr != nil {
				return xerr.Error(), ""
			}
			xml = x
		}
		return "valid", xml
	}
	return err.Error(), ""
}

// pyJSON reads JSON as Python's json.loads does: a number with a
// fraction or exponent is a float, any other an int.
func pyJSON(t *testing.T, text string) interface{} {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var v interface{}
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return fromNumbers(v)
}

func fromNumbers(v interface{}) interface{} {
	switch x := v.(type) {
	case json.Number:
		if strings.ContainsAny(string(x), ".eE") {
			f, _ := x.Float64()
			return f
		}
		if i, err := x.Int64(); err == nil {
			return int(i)
		}
		n, _ := new(big.Int).SetString(string(x), 10)
		return n
	case map[string]interface{}:
		for k, e := range x {
			x[k] = fromNumbers(e)
		}
	case []interface{}:
		for i, e := range x {
			x[i] = fromNumbers(e)
		}
	}
	return v
}

func TestYangsonInstance(t *testing.T) {
	models := map[string]*YangsonModel{}
	for _, c := range ysCases {
		m := models[c.model]
		if m == nil {
			m = ysModel(t, c.model)
			models[c.model] = m
		}
		got, xml := ysRun(t, m, c)
		if c.unsupported != "" {
			if !strings.Contains(got, c.unsupported) {
				t.Errorf("%s: got %q, want an unsupported error with %q", c.name, got, c.unsupported)
			}
			continue
		}
		if got != c.want {
			t.Errorf("%s:\n got  %s\n want %s", c.name, got, c.want)
		}
		if c.wantXML != "" && xml != c.wantXML {
			t.Errorf("%s: xml\n got  %s\n want %s", c.name, xml, c.wantXML)
		}
	}
}

// TestYangsonInstanceOracle checks ysCases against yangson itself: each
// case's want (and wantXML) must be what yangson 1.6.7 gives. Run it with
// GOTTP_YANGSON_PYTHON set to a Python with yangson and Python TTP.
func TestYangsonInstanceOracle(t *testing.T) {
	py := os.Getenv("GOTTP_YANGSON_PYTHON")
	if py == "" {
		t.Skip("GOTTP_YANGSON_PYTHON not set")
	}
	byModel := map[string][]ysTestCase{}
	for _, c := range ysCases {
		byModel[c.model] = append(byModel[c.model], c)
	}
	for model, cases := range byModel {
		req := map[string]interface{}{}
		switch model {
		case "", "t-ys":
			req["dir"] = "testdata/yangson"
			b, _ := os.ReadFile("testdata/yangson/t-ys-lib.json")
			req["library"] = string(b)
		case "ietf":
			req["dir"] = ietfDir
		}
		var list []map[string]interface{}
		for _, c := range cases {
			// The data as written, so Python reads 2.0 as a float and
			// keeps the members' order.
			data := json.RawMessage(c.data)
			scope, ctype := c.scope, c.ctype
			if scope == "" {
				scope = "all"
			}
			if ctype == "" {
				ctype = "all"
			}
			list = append(list, map[string]interface{}{"data": data, "scope": scope, "ctype": ctype, "xml": c.xml})
		}
		req["cases"] = list
		in, _ := json.Marshal(req)
		cmd := exec.Command(py, "-I", filepath.Join("testdata", "yangson_instance_oracle.py"))
		cmd.Stdin = strings.NewReader(string(in))
		out, err := cmd.Output()
		if err != nil {
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				t.Fatalf("oracle: %v\n%s", err, ee.Stderr)
			}
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		if len(lines) != len(cases) {
			t.Fatalf("%s: yangson gave %d results for %d cases:\n%s", model, len(lines), len(cases), out)
		}
		for i, c := range cases {
			var r struct {
				Valid bool
				Error string
				XML   string
			}
			if err := json.Unmarshal([]byte(lines[i]), &r); err != nil {
				t.Fatalf("%s: %v: %s", c.name, err, lines[i])
			}
			want := r.Error
			if r.Valid {
				want = "valid"
			}
			if c.unsupported != "" {
				t.Logf("%s: gottp is unsupported; yangson says %s", c.name, want)
				continue
			}
			if want != c.want {
				t.Errorf("%s:\n yangson %s\n case    %s", c.name, want, c.want)
			}
			if c.wantXML != "" && r.XML != c.wantXML {
				t.Errorf("%s: xml\n yangson %s\n case    %s", c.name, r.XML, c.wantXML)
			}
		}
	}
}

// ysModelCases are YANG libraries yangson's DataModel can't load, with the
// last line of its traceback (TestYangsonModelErrors checks them against
// yangson with GOTTP_YANGSON_PYTHON).
var ysModelCases = []struct {
	name, dir, library, want string
}{
	{"RFC 8525 library", "testdata/yangson", `{"ietf-yang-library:yang-library": {"module-set": []}}`,
		"yangson.exceptions.BadYangLibraryData: missing 'ietf-yang-library:modules-state'"},
	{"missing revision", "testdata/yangson", `{"ietf-yang-library:modules-state": {"module-set-id": "", "module": [{"name": "t-ys", "conformance-type": "implement"}]}}`,
		"yangson.exceptions.BadYangLibraryData: missing 'revision'"},
	{"module file missing", "testdata/yangson", `{"ietf-yang-library:modules-state": {"module-set-id": "", "module": [{"name": "t-zz", "revision": "2020-01-01", "conformance-type": "implement"}]}}`,
		"yangson.exceptions.ModuleNotFound: t-zz@2020-01-01"},
	{"wrong revision", "testdata/yangson", `{"ietf-yang-library:modules-state": {"module-set-id": "", "module": [{"name": "t-ys", "revision": "2020-01-01", "conformance-type": "implement"}]}}`,
		"yangson.exceptions.ModuleNotFound: t-ys@2020-01-01"},
	{"two implemented revisions", "testdata/yangson", `{"ietf-yang-library:modules-state": {"module-set-id": "", "module": [{"name": "t-ys", "revision": "2024-01-01", "conformance-type": "implement"}, {"name": "t-ys", "revision": "2024-01-01", "conformance-type": "implement"}]}}`,
		"yangson.exceptions.MultipleImplementedRevisions: t-ys"},
	{"feature prerequisite", "testdata/yangson", `{"ietf-yang-library:modules-state": {"module-set-id": "", "module": [{"name": "t-ys", "revision": "2024-01-01", "feature": ["fc"], "conformance-type": "implement"}]}}`,
		"yangson.exceptions.FeaturePrerequisiteError: t-ys:fc"},
	{"import not in the library", ietfDir, `{"ietf-yang-library:modules-state": {"module-set-id": "", "module": [{"name": "ietf-interfaces", "revision": "2018-02-20", "conformance-type": "implement"}]}}`,
		"yangson.exceptions.ModuleNotRegistered: ietf-yang-types"},
	// yangson's module parser (ModuleParser) and file reading. A library
	// of "" is Python TTP's _make_library of the directory.
	{"invalid escape in a double-quoted string", ysRev + "m2dq", "", `yangson.exceptions.InvalidArgument: \d+`},
	{"invalid escape in a multi-line string", ysRev + "mlesc", ysLib("e", ""), `     c\qd`},
	{"not UTF-8, made library", ysRev + "badutf8", "", "UnicodeDecodeError: 'utf-8' codec can't decode byte 0xe9 in position 60: invalid continuation byte"},
	{"not UTF-8", ysRev + "badutf8", ysLib("u", ""), "UnicodeDecodeError: 'utf-8' codec can't decode byte 0xe9 in position 60: invalid continuation byte"},
	{"module without a revision", ysRev + "norev", ysLib("n", "2020-01-01"), "AttributeError: 'NoneType' object has no attribute 'argument'"},
	{"comment before the module, made library", ysRev + "comment", "", "yangson.exceptions.UnexpectedInput: line 1, column 0: expected YANG identifier"},
	{"module without a prefix", ysRev + "noprefix", ysLib("np", ""), "yangson.exceptions.StatementNotFound: `prefix' in `module \"np\" { ... }'"},
	{"text after the module", ysRev + "trailing", ysLib("t", ""), "yangson.exceptions.UnexpectedInput: line 5, column 0: expected end of input"},
	{"unterminated string", ysRev + "unterminated", ysLib("s", ""), "yangson.exceptions.EndOfInput: line 5, column 0"},
	{"one-line module", ysRev + "oneline", ysLib("o", ""), "yangson.exceptions.UnexpectedInput: module o { namespace \"urn:o\"; prefix o; leaf x { type string §} }: expected ';', '{'"},
	{"belongs-to without a prefix", ysRev + "subnoprefix", "", "yangson.exceptions.StatementNotFound: `prefix' in `belongs-to \"sm\";'"},
}

const ysRev = "testdata/yangson-review/"

// ysLib is the library of one implemented module.
func ysLib(name, rev string) string {
	return `{"ietf-yang-library:modules-state": {"module-set-id": "", "module": [{"name": "` + name + `", "revision": "` + rev + `", "conformance-type": "implement"}]}}`
}

// ysModelUnsupported are data models yangson loads, or raises for, in a
// way gottp can't follow: LoadYangsonModel fails with an
// UnsupportedError.
var ysModelUnsupported = []struct {
	name, dir, library, want string
}{
	{"two revisions of a module", ysRev + "m4", "", "the YANG library lists module d at two revisions"},
	{"a pattern Python's re rejects", ysRev + "reerror", ysLib("r", ""), "so gottp can't tell whether yangson loads the data model"},
	{"derived range and length wider than the base's", ysRev + "wide", ysLib("w", ""), "validate_yangson: goyang, which gottp loads the YANG modules with, rejects them, where yangson may not: failed to process YANG modules: w:6:"},
	{"a choice directly in a choice", ysRev + "chch", ysLib("c", ""), "validate_yangson: goyang, which gottp loads the YANG modules with, rejects them, where yangson may not: failed to parse YANG module 'c': c:5:"},
}

func TestYangsonModelUnsupported(t *testing.T) {
	for _, c := range ysModelUnsupported {
		lib := c.library
		if lib == "" {
			b, err := os.ReadFile(filepath.Join(c.dir, "library.json"))
			if err != nil {
				t.Fatal(err)
			}
			lib = string(b)
		}
		_, err := LoadYangsonModel(osFS{}, lib, c.dir)
		var ue *UnsupportedError
		if !errors.As(err, &ue) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want an UnsupportedError with %q", c.name, err, c.want)
		}
	}
}

func TestYangsonModelErrors(t *testing.T) {
	py := os.Getenv("GOTTP_YANGSON_PYTHON")
	for _, c := range ysModelCases {
		lib, err := c.library, error(nil)
		if lib == "" {
			lib, err = MakeYangsonLibrary(osFS{}, c.dir)
		}
		if err == nil {
			_, err = LoadYangsonModel(osFS{}, lib, c.dir)
		}
		var pe *PythonError
		if !errors.As(err, &pe) || pe.Error() != c.want {
			t.Errorf("%s: got %v, want %s", c.name, err, c.want)
		}
		if py == "" {
			continue
		}
		var library interface{} = c.library
		if c.library == "" {
			library = nil
		}
		in, _ := json.Marshal(map[string]interface{}{"dir": c.dir, "library": library, "cases": []interface{}{}})
		cmd := exec.Command(py, "-I", filepath.Join("testdata", "yangson_instance_oracle.py"))
		cmd.Stdin = strings.NewReader(string(in))
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s: oracle: %v", c.name, err)
		}
		var r struct{ Model string }
		_ = json.Unmarshal(out, &r)
		if r.Model != c.want {
			t.Errorf("%s: yangson says %q, the case %q", c.name, r.Model, c.want)
		}
	}
	if _, err := MakeYangsonLibrary(osFS{}, "testdata/no-such-dir"); err == nil || err.Error() != "FileNotFoundError: [Errno 2] No such file or directory: 'testdata/no-such-dir'" {
		t.Errorf("MakeYangsonLibrary of a missing directory: %v", err)
	}
}

// TestMakeYangsonLibrary: the library made from the TTP suite's modules is
// Python TTP's (_make_library), modules and all.
func TestMakeYangsonLibrary(t *testing.T) {
	got, err := MakeYangsonLibrary(osFS{}, ietfDir)
	if err != nil {
		t.Fatal(err)
	}
	var lib map[string]map[string]interface{}
	if err := json.Unmarshal([]byte(got), &lib); err != nil {
		t.Fatal(err)
	}
	mods := lib["ietf-yang-library:modules-state"]["module"].([]interface{})
	want := map[string]string{
		"iana-if-type": "implement", "ietf-inet-types": "import", "ietf-interfaces": "implement",
		"ietf-ip": "implement", "ietf-yang-types": "import",
	}
	if len(mods) != len(want) {
		t.Fatalf("got %d modules, want %d: %s", len(mods), len(want), got)
	}
	for _, m := range mods {
		mm := m.(map[string]interface{})
		if want[mm["name"].(string)] != mm["conformance-type"] {
			t.Errorf("module %v: conformance-type %v", mm["name"], mm["conformance-type"])
		}
	}
	for _, m := range mods {
		mm := m.(map[string]interface{})
		if mm["name"] == "ietf-interfaces" {
			if f, _ := json.Marshal(mm["feature"]); string(f) != `["arbitrary-names","pre-provisioning","if-mib"]` {
				t.Errorf("ietf-interfaces' features: %s", f)
			}
		}
	}
}

// gapDir writes files into a new directory.
func gapDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// gapValidate validates doc against the model of dir, with the library
// MakeYangsonLibraryWith makes: "valid", or the error.
func gapValidate(t *testing.T, dir, doc string, opts YangsonOptions) string {
	t.Helper()
	lib, err := MakeYangsonLibraryWith(osFS{}, dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	m, err := LoadYangsonModelWith(osFS{}, lib, dir, opts)
	if err != nil {
		return err.Error()
	}
	got, _ := ysRun(t, m, ysTestCase{data: doc})
	return got
}

// conformance is the conformance-type the library gives each module.
func conformance(t *testing.T, lib string) map[string]string {
	t.Helper()
	var l struct {
		MS struct {
			Module []struct {
				Name string `json:"name"`
				CT   string `json:"conformance-type"`
			} `json:"module"`
		} `json:"ietf-yang-library:modules-state"`
	}
	if err := json.Unmarshal([]byte(lib), &l); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, m := range l.MS.Module {
		out[m.Name] = m.CT
	}
	return out
}

var rfc7950 = YangsonOptions{RFC7950: true}

// #631 G1: TTP's _make_library lists a module whose only top-level data comes
// from uses import-only; with RFC7950 it is implemented.
func TestYangsonLibraryModuleWithOnlyTopUses(t *testing.T) {
	dir := gapDir(t, map[string]string{
		"m.yang": `module m {
  yang-version 1.1; namespace "urn:example:m"; prefix m;
  grouping top { container top { leaf a { type string; } } }
  uses top;
}`,
		"t.yang": `module t {
  yang-version 1.1; namespace "urn:example:t"; prefix t;
  grouping g { leaf x { type string; } }
}`,
		// A module whose data is all in a submodule, and a submodule
		// without data (OpenConfig's BGP and others are written so).
		"s.yang": `module s {
  yang-version 1.1; namespace "urn:example:s"; prefix s;
  include s-data; include s-groupings;
}`,
		"s-data.yang": `submodule s-data {
  yang-version 1.1; belongs-to s { prefix s; }
  include s-groupings;
  uses s-top;
}`,
		"s-groupings.yang": `submodule s-groupings {
  yang-version 1.1; belongs-to s { prefix s; }
  grouping s-top { container stop { leaf b { type string; } } }
}`,
	})
	ttp, err := MakeYangsonLibrary(osFS{}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := conformance(t, ttp); got["m"] != "import" || got["t"] != "import" || got["s"] != "import" {
		t.Errorf("TTP's library: %v, want m, s and t import-only (TTP's _make_library)", got)
	}
	if got := gapValidate(t, dir, `{"m:top": {"a": "x"}}`, YangsonOptions{}); got != "yangson.exceptions.RawMemberError: /m:top" {
		t.Errorf("TTP's library: %s", got)
	}
	std, err := MakeYangsonLibraryWith(osFS{}, dir, rfc7950)
	if err != nil {
		t.Fatal(err)
	}
	if got := conformance(t, std); got["m"] != "implement" || got["t"] != "import" || got["s"] != "implement" {
		t.Errorf("RFC 7950 library: %v, want m and s implemented, t import-only", got)
	}
	for _, c := range []struct{ doc, want string }{
		{`{"m:top": {"a": "x"}}`, "valid"},
		{`{"s:stop": {"b": "x"}}`, "valid"},
		{`{"m:top": {"zz": "x"}}`, "yangson.exceptions.RawMemberError: /m:top/zz"},
	} {
		if got := gapValidate(t, dir, c.doc, rfc7950); got != c.want {
			t.Errorf("RFC 7950 %s: got %s, want %s", c.doc, got, c.want)
		}
	}
}
