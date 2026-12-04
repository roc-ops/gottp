package guard

import (
	"math/rand/v2"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"unicode/utf8"
)

// randWord is a random string of n characters from an alphabet of ASCII
// letters in both cases, punctuation, and characters that fold to ASCII
// ones (U+212A, U+017F) or to each other (é, É).
func randWord(rng *rand.Rand, n int, ascii bool) string {
	alpha := []string{"a", "A", "k", "K", "s", "S", "-", ".", "1", "é", "É", "K", "ſ", " ", "\n"}
	var b strings.Builder
	for range n {
		c := alpha[rng.IntN(len(alpha))]
		for ascii && c[0] >= 0x80 {
			c = alpha[rng.IntN(len(alpha))]
		}
		b.WriteString(c)
	}
	return b.String()
}

// #550: the value index finds what one search per value finds: in any
// case as foldText does, or byte for byte as strings.Index does,
// overlapping matches included, values shorter than a 4-byte stretch,
// non-ASCII values, and texts holding a character that folds to an ASCII
// letter.
func TestValueIndexMatchesOneByOne(t *testing.T) {
	rng := rand.New(rand.NewPCG(550, 1))
	type m struct{ v, s, e int }
	for trial := range 400 {
		text := randWord(rng, rng.IntN(300), trial%3 != 0)
		var vals []string
		seen := map[string]bool{}
		for range 1 + rng.IntN(20) {
			var v string
			if len(text) > 0 && rng.IntN(2) == 0 {
				i := rng.IntN(len(text))
				v = text[i:min(len(text), i+1+rng.IntN(9))]
				if rng.IntN(2) == 0 {
					v = asciiLower(v)
				}
				if !utf8.ValidString(v) {
					continue
				}
			} else {
				v = randWord(rng, 1+rng.IntN(7), rng.IntN(4) != 0)
			}
			if !seen[v] {
				seen[v] = true
				vals = append(vals, v)
			}
		}
		for _, fold := range []bool{true, false} {
			var got, want []m
			newValueIndex(vals, fold).each(text, func(v, s, e int) { got = append(got, m{v, s, e}) })
			ft := newFoldText(text)
			for i, v := range vals {
				if fold {
					for _, x := range ft.matches(v) {
						want = append(want, m{i, x[0], x[1]})
					}
					continue
				}
				for from := 0; ; {
					j := strings.Index(text[from:], v)
					if j < 0 {
						break
					}
					want = append(want, m{i, from + j, from + j + len(v)})
					from += j + 1
				}
			}
			less := func(a, b m) int {
				if a.v != b.v {
					return a.v - b.v
				}
				return a.s - b.s
			}
			slices.SortFunc(got, less)
			slices.SortFunc(want, less)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("fold %v text %q values %q:\ngot  %v\nwant %v", fold, text, vals, got, want)
			}
		}
	}
}

// oldRewrite is rewrite as it was before #550, one search per original:
// the reference the indexed rewrite must agree with.
func (r *anonRun) oldRewrite(text string, at []occ) (string, map[string]bool, []string) {
	var occs []occ
	for _, o := range at {
		if f, ok := r.mapping[o.orig]; ok {
			o.rep, o.exact = f, true
			occs = append(occs, o)
		}
	}
	ft := newFoldText(text)
	for _, o := range r.originals {
		if !byValue(o) {
			continue
		}
		fake := r.mapping[o]
		for _, m := range ft.matches(o) {
			if !bounded(text, m[0], m[1]) {
				continue
			}
			seg := text[m[0]:m[1]]
			if seg == o {
				occs = append(occs, occ{start: m[0], end: m[1], orig: o, rep: fake, exact: true})
			} else {
				occs = append(occs, occ{start: m[0], end: m[1], orig: o, rep: caseLike(seg, fake)})
			}
		}
	}
	sort.SliceStable(occs, func(i, j int) bool {
		if occs[i].start != occs[j].start {
			return occs[i].start < occs[j].start
		}
		if occs[i].end != occs[j].end {
			return occs[i].end > occs[j].end
		}
		return occs[i].exact && !occs[j].exact
	})
	used := map[string]bool{}
	var b strings.Builder
	var keptSpans [][2]int
	pos := 0
	keep := func(to int) {
		if to > pos {
			keptSpans = append(keptSpans, [2]int{b.Len(), b.Len() + to - pos})
			b.WriteString(text[pos:to])
		}
	}
	for _, o := range occs {
		if o.start < pos {
			continue
		}
		keep(o.start)
		b.WriteString(o.rep)
		used[o.orig] = true
		pos = o.end
	}
	keep(len(text))
	out := b.String()
	var left []string
	for _, o := range r.originals {
		if !byValue(o) {
			continue
		}
		glued := GlueChecked(r.kinds[o], o)
		for _, k := range keptSpans {
			hit := false
			for _, m := range newFoldText(out[k[0]:k[1]]).matches(o) {
				if glued || bounded(out, k[0]+m[0], k[0]+m[1]) {
					hit = true
					break
				}
			}
			if hit {
				left = append(left, o)
				break
			}
		}
	}
	return out, used, left
}

// #550: the indexed rewrite returns what the one-search-per-original
// rewrite returned, for random texts and originals: overlapping originals,
// originals differing only in case, short and all-digit ones (by place
// only), fakes that unglue or glue a neighbour, and non-ASCII text.
func TestRewriteMatchesOldRewrite(t *testing.T) {
	rng := rand.New(rand.NewPCG(550, 2))
	kinds := []string{KindHostname, KindDescription, KindUsername, KindIPv4, KindASN}
	for trial := range 500 {
		text := randWord(rng, rng.IntN(200), trial%4 != 0)
		r := &anonRun{mapping: map[string]string{}, kinds: map[string]string{}}
		for range 1 + rng.IntN(12) {
			var v string
			if len(text) > 0 && rng.IntN(3) != 0 {
				i := rng.IntN(len(text))
				v = text[i:min(len(text), i+1+rng.IntN(8))]
				if rng.IntN(3) == 0 {
					v = strings.ToUpper(v)
				}
			} else {
				v = randWord(rng, 1+rng.IntN(7), rng.IntN(3) != 0)
			}
			if rng.IntN(8) == 0 {
				v = "1234"[:1+rng.IntN(4)]
			}
			if !utf8.ValidString(v) || r.mapping[v] != "" {
				continue
			}
			// Now and then the value in two cases, both originals: a copy
			// in a third case ties between them.
			vs := []string{v}
			if rng.IntN(3) == 0 {
				vs = append(vs, titleCase(strings.ToLower(v)))
			}
			for _, v := range vs {
				if r.mapping[v] != "" {
					continue
				}
				r.mapping[v] = []string{"x", "", "zq-9", "Qwerty", "ab"}[rng.IntN(5)] + randWord(rng, rng.IntN(5), true)
				r.kinds[v] = kinds[rng.IntN(len(kinds))]
				r.originals = append(r.originals, v)
			}
		}
		sort.SliceStable(r.originals, func(i, j int) bool {
			a, b := r.originals[i], r.originals[j]
			if len(a) != len(b) {
				return len(a) > len(b)
			}
			return a < b
		})
		// Some places, as the pattern or field layer gives them.
		var at []occ
		for _, o := range r.originals {
			if i := strings.Index(text, o); i >= 0 && rng.IntN(2) == 0 {
				at = append(at, occ{start: i, end: i + len(o), orig: o, exact: true})
			}
		}
		sort.Slice(at, func(i, j int) bool { return at[i].start < at[j].start })
		r.idx = nil
		gotOut, gotUsed, gotLeft := r.rewrite(text, at)
		wantOut, wantUsed, wantLeft := r.oldRewrite(text, at)
		if gotOut != wantOut || !reflect.DeepEqual(gotUsed, wantUsed) || !reflect.DeepEqual(gotLeft, wantLeft) {
			t.Fatalf("text %q originals %q mapping %q at %v:\ngot  %q %v %q\nwant %q %v %q",
				text, r.originals, r.mapping, at, gotOut, gotUsed, gotLeft, wantOut, wantUsed, wantLeft)
		}
	}
}

// The Kelvin sign (U+212A) and long s (U+017F) fold to ASCII k and s, so an
// ASCII value must still be found where the text writes them (#551 review).
func TestValueIndexFoldsKelvinAndLongS(t *testing.T) {
	for _, c := range []struct{ text, value string }{
		{"x Kaka y", "kaka"},
		{"x KAKA y", "kaka"},
		{"x maſſe y", "masse"},
	} {
		want := len(newFoldText(c.text).matches(c.value))
		got := 0
		newValueIndex([]string{c.value}, true).each(c.text, func(int, int, int) { got++ })
		if want == 0 || got != want {
			t.Errorf("%q in %q: index found %d, fold search %d", c.value, c.text, got, want)
		}
	}
}
