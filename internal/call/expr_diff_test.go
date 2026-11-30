package call_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/internal/call"
	_ "github.com/roc-ops/gottp/internal/pymethod" // str methods and format specs
)

// exprCase is a call's options, evaluated by gottp and by Python TTP's
// get_attributes. unsupported marks an expression Python evaluates and
// gottp refuses (a compile error that says so); bare marks one Python
// fails on that gottp keeps as text with a note (a bare word).
type exprCase struct {
	options     string
	unsupported bool
	bare        bool
}

var exprCases = []exprCase{
	// #272's examples
	{options: `tablefmt=f'grid'`}, {options: `floatfmt='.'+'2f'`}, {options: `**{'tablefmt':'grid'}`},
	{options: `g if 1 else g`}, {options: `g if 0 else h`},
	// literals and names
	{options: `1, -2, 3.5, 'a', "b", True, None, x, TRUE, none, False`},
	{options: `0x1F, 0o17, 0b101, 1_000, 1e3, .5, 5., 1E-3, 0_0, 00`},
	{options: `'a' 'b' "c"`}, {options: `r'\d+' + '\t'`}, {options: `'\x41\u00e9\101'`},
	{options: `2**64, -2**63, 10**30 + 1`},
	{options: `[1, 2], (3, 4), (5,), (), {'a': 1}, []`},
	// arithmetic
	{options: `1+2, 7-10, 3*4, 7/2, 7//2, -7//2, 7%3, -7%3, 7%-3, 2**10, 2**-1, 1/3`},
	{options: `7.5//2, -7.5//2, -7.5%2, 7.5%-2, 0.1+0.2, 1e308*10, -1e308*10, 2.0**0.5, 1/7*7`},
	{options: `True+True, True*3, -True, ~5, ~True, +False, 5&3, 5^3, 6>>1, 1<<10, True&False, True^True`},
	{options: `10**20/3, 2**53+1.0, (2**53+1)/1, 3.0**2, 9**0.5, (-8)**2, (-2.0)**3, 0**0, 0.0**0`},
	{options: `1e300**2`}, {options: `1/0`}, {options: `1//0`}, {options: `1%0`}, {options: `1.5/0`}, {options: `1.5//0.0`, bare: true}, {options: `1.5%0`}, {options: `0**-1`},
	{options: `10**400/1`}, {options: `1<<-1`}, {options: `(-8)**0.5`, unsupported: true},
	// sequences and strings
	{options: `'ab'*3, 3*'ab', 'ab'*-1, [1]*2, (1,)*2, [1]+[2], (1,)+(2,), 'a'+'b'`},
	{options: `'a'+1`}, {options: `[1]+(1,)`}, {options: `'a'*1.5`}, {options: `'a'-'b'`}, {options: `-'a'`},
	{options: `'abc'[0], 'abc'[-1], 'abc'[1:], 'abc'[::-1], 'abcdef'[1:5:2], 'abc'[5:], 'héllo'[1], [1,2,3][1:], (1,2,3)[::2], {'a':1}['a']`},
	{options: `'abcdef'[-2:], 'abcdef'[:-2], 'abcdef'[10:-10:-1], 'abcdef'[-100:100], [1,2,3][True]`},
	{options: `'abc'[5]`}, {options: `'abc'[1.0]`}, {options: `{}['a']`}, {options: `[][0]`}, {options: `'a'[::0]`}, {options: `1[0]`}, {options: `{[1]:2}`},
	// comparisons and boolean operators
	{options: `1<2, 2<1, 1<2<3, 1<3<2, 1==1.0, 'a'<'b', [1,2]<[1,3], (1,)<(1,2), 1!=2, 'a' in 'abc', 1 in [1,2], 'k' in {'k':1}, 3 not in (1,2)`},
	{options: `None is None, None is not None, True is True, x is None, 1 == True, 2**63 == 2.0**63, 0.1 == 1/10, float_nan != 1`},
	{options: `1 and 2, 0 and 2, 0 or '', '' or 'x', not 1, not '', [] or [1], None or 0`},
	{options: `1 < 'a'`}, {options: `1 in 2`}, {options: `1 in 'a'`}, {options: `[1] < (1,)`}, {options: `1 is 1`, unsupported: true},
	// conditional
	{options: `'a' if x else 'b', 'a' if '' else 'b', 1 if 0 else 2 if 0 else 3`},
	{options: `1 if 1 else 1/0`}, {options: `0 and 1/0, 1 or 1/0`},
	// f-strings
	{options: `f'{x}', f'{1+1}', f'{"a"!r}', f'{x!r:>6}', f'{3.14159:.2f}', f'{42:05d}', f'{{}}', f'a{1}b{2}c'`},
	{options: `f'{1,2}', f'{[1, "a"]}', f'{ {"k": 1} }', f'{None}', f'{True}', f'{1.0}', f'{x=}', f'{1 + 1 = }', f'{x = !s}'`},
	{options: `f'{"é"!a}', f'{12:{3}}', f'{255:#x}', f'{0.25:%}', f'{"ab":*^7}', f'{True:>5}', rf'\d{x}', f"{'q'}"`},
	{options: `f'{None:>3}'`}, {options: `f'{(1,2):>3}'`}, {options: `f'{x:d}'`}, {options: `f'{x'`}, {options: `f'}'`},
	// unpacking
	{options: `*[1, 2], *'ab', k=3`}, {options: `1, *(2, 3), **{'a': 4}, b=5`}, {options: `**{'a': 1}, **{'b': 2}`},
	{options: `[*[1], *(2,)], {**{'a': 1}, 'b': 2}, {'a': 1, 'a': 2}, {1: 'x', True: 'y'}[1]`},
	{options: `*1`}, {options: `**1`}, {options: `**{1: 2}`}, {options: `a=1, **{'a': 2}`}, {options: `[*1]`}, {options: `{**1}`},
	// str methods
	{options: `x.upper(), 'a,b'.split(','), '-'.join(['a', 'b']), 'abc'.startswith(('x', 'a')), ' a '.strip(), '{}-{}'.format(1, 'b'), 'abc'.find('c'), 'a'.zfill(3)`},
	{options: `'a b'.split(maxsplit=0), 'AbC'.lower().upper(), 'x'.replace('x', 'y', 1), 'ab'.center(6, '*')`},
	{options: `'abc'.index('z')`}, {options: `a.b`, bare: true}, {options: `'a'.nosuch()`}, {options: `'a'.upper`, unsupported: true}, {options: `'a,b'.partition(',')`, unsupported: true},
	{options: `len('x')`}, {options: `x(1)`},
	// bare words gottp keeps as text
	{options: `auto-decision`, bare: true}, {options: `10.0.0.1`, bare: true}, {options: `a b`, bare: true}, {options: `N/A`, bare: true},
	// Python expressions gottp doesn't evaluate
	{options: `lambda: 1`, unsupported: true}, {options: `[i for i in 'ab']`, unsupported: true}, {options: `[{1, 2}]`, unsupported: true},
	{options: `re`, unsupported: true}, {options: `__name__`, unsupported: true}, {options: `(1).real`, unsupported: true},
	{options: `x := 1`, unsupported: true}, {options: `'%s' % x`, unsupported: true}, {options: `...`, unsupported: true}, {options: `1j`, unsupported: true},
	{options: `(1).bit_length()`, unsupported: true},
	// syntax errors
	{options: `1 +`}, {options: `01`}, {options: `1abc`}, {options: `a ; b`}, {options: `'\x4'`}, {options: `f'{}'`},
}

type exprResult struct {
	Error  bool       `json:"error"`
	Args   []string   `json:"args"`
	Tuples []bool     `json:"tuples"`
	Kwargs [][]string `json:"kwargs"`
}

const exprGolden = "testdata/expr_cases.json"

// TestExprMatchesPython evaluates every case's options with gottp and
// compares them with Python TTP 0.10.1's get_attributes, recorded in
// testdata/expr_cases.json. With GOTTP_PYTHON (Python 3.12 with TTP
// 0.10.1) the recording is checked against Python first; with
// GOTTP_RECORD=1 too, it is rewritten.
func TestExprMatchesPython(t *testing.T) {
	options := make([]string, len(exprCases))
	for i, c := range exprCases {
		options[i] = c.options
	}
	var want []exprResult
	if py := os.Getenv("GOTTP_PYTHON"); py != "" {
		in, _ := json.Marshal(options)
		cmd := exec.Command(py, "-I", "testdata/exprcases.py")
		cmd.Stdin = bytes.NewReader(in)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("exprcases.py: %v\n%s", err, stderr.String())
		}
		if err := json.Unmarshal(out, &want); err != nil {
			t.Fatal(err)
		}
		recorded := map[string]exprResult{}
		if data, err := os.ReadFile(exprGolden); err == nil {
			_ = json.Unmarshal(data, &recorded)
		}
		fresh := map[string]exprResult{}
		for i, o := range options {
			fresh[o] = want[i]
		}
		freshJSON, _ := json.MarshalIndent(fresh, "", " ")
		recJSON, _ := json.MarshalIndent(recorded, "", " ")
		if !bytes.Equal(freshJSON, recJSON) {
			if os.Getenv("GOTTP_RECORD") == "" {
				t.Fatalf("%s is stale: rerun with GOTTP_RECORD=1", exprGolden)
			}
			if err := os.WriteFile(exprGolden, append(freshJSON, '\n'), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	} else {
		data, err := os.ReadFile(exprGolden)
		if err != nil {
			t.Fatal(err)
		}
		recorded := map[string]exprResult{}
		if err := json.Unmarshal(data, &recorded); err != nil {
			t.Fatal(err)
		}
		for _, o := range options {
			r, ok := recorded[o]
			if !ok {
				t.Fatalf("%s has no result for %q: record it with GOTTP_PYTHON and GOTTP_RECORD=1", exprGolden, o)
			}
			want = append(want, r)
		}
	}
	for i, c := range exprCases {
		w := want[i]
		cl, err := call.Parse("f(" + c.options + ")")
		switch {
		case c.unsupported:
			if w.Error {
				t.Errorf("%s: marked unsupported, but Python fails on it", c.options)
			}
			if err == nil || !strings.Contains(err.Error(), "doesn't evaluate") {
				t.Errorf("%s: want gottp's \"doesn't evaluate\" error, got %v", c.options, err)
			}
		case c.bare:
			if !w.Error {
				t.Errorf("%s: marked bare, but Python evaluates it: %v", c.options, w)
			}
			if err != nil || len(cl.Notes) == 0 {
				t.Errorf("%s: want the raw text with a note, got err %v", c.options, err)
			}
		case w.Error:
			if err == nil {
				t.Errorf("%s: Python fails, gottp gives %v %v (notes %v)", c.options, cl.Args, cl.Kwargs, cl.Notes)
			}
		default:
			if err != nil {
				t.Errorf("%s: Python gives %v, gottp fails: %v", c.options, w, err)
				continue
			}
			got := exprResult{Args: []string{}, Tuples: []bool{}, Kwargs: [][]string{}}
			for j, a := range cl.Args {
				got.Args = append(got.Args, call.Repr(a))
				got.Tuples = append(got.Tuples, cl.IsTuple(j))
			}
			for _, kw := range cl.Kwargs {
				got.Kwargs = append(got.Kwargs, []string{kw.Key, call.Repr(kw.Value)})
			}
			gj, _ := json.Marshal(got)
			wj, _ := json.Marshal(exprResult{Args: nonNil(w.Args), Tuples: nonNilB(w.Tuples), Kwargs: nonNilKV(w.Kwargs)})
			if !bytes.Equal(gj, wj) {
				t.Errorf("%s:\n  python: %s\n  gottp:  %s", c.options, wj, gj)
			}
		}
	}
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func nonNilB(s []bool) []bool {
	if s == nil {
		return []bool{}
	}
	return s
}

func nonNilKV(s [][]string) [][]string {
	if s == nil {
		return [][]string{}
	}
	return s
}

// TestExprBounds: expressions whose results would be huge fail instead of
// allocating them.
func TestExprBounds(t *testing.T) {
	for _, options := range []string{
		`''.join(['a'*10**6]*10**6)`, `'a'.center(10**9)`, `'a'.ljust(2**40)`, `f'{1:>1000000000}'`,
		`[('a'*10**6)]*10**6`, `f'{[("a"*10**6)]*10**6}'`, `'\t'.expandtabs(10**9)`, `('a'*10**6).replace('', 'x'*10**6)`,
		`'a'*10**7`, `2**10**6`, `1<<10**6`, `[1]*10**7`,
	} {
		_, err := call.Parse("f(" + options + ")")
		if err == nil || !strings.Contains(err.Error(), "too large") && !strings.Contains(err.Error(), "over") {
			t.Errorf("%s: error %v, want a size error", options, err)
		}
	}
}
