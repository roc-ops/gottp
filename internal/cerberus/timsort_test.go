package cerberus

import (
	"encoding/json"
	"math/rand"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// The order CPython 3.12's list.sort() gives items whose "<" calls two
// items of the same key each less than the other, as Cerberus's error
// comparison does for equal paths: TestPySortOracle checks pySort against
// CPython on random lists, long enough to merge runs and gallop.

type sortItem struct{ key, id int }

func quirkyLt(x, y sortItem) bool { return x.key <= y.key }

func sortCases() [][]sortItem {
	r := rand.New(rand.NewSource(1))
	var cases [][]sortItem
	for _, n := range []int{2, 5, 63, 64, 65, 100, 130, 257, 600, 1500} {
		for _, keys := range []int{1, 3, 10, 1000} {
			c := make([]sortItem, n)
			for i := range c {
				c[i] = sortItem{key: r.Intn(keys), id: i}
			}
			cases = append(cases, c)
			// Long runs, ascending and descending, gallop.
			d := make([]sortItem, n)
			for i := range d {
				k := i
				if i%200 < 100 {
					k = n - i
				}
				d[i] = sortItem{key: k / (1 + keys%7), id: i}
			}
			cases = append(cases, d)
		}
	}
	return cases
}

func ids(c []sortItem) []int {
	out := make([]int, len(c))
	for i, x := range c {
		out[i] = x.id
	}
	return out
}

func TestPySortStable(t *testing.T) {
	// With a consistent "<" it is a stable sort.
	for _, c := range sortCases() {
		got := append([]sortItem(nil), c...)
		pySort(got, func(x, y sortItem) bool { return x.key < y.key })
		for i := 1; i < len(got); i++ {
			if got[i].key < got[i-1].key || got[i].key == got[i-1].key && got[i].id < got[i-1].id {
				t.Fatalf("n=%d: not a stable sort at %d", len(c), i)
			}
		}
	}
}

func TestPySortOracle(t *testing.T) {
	// Any CPython 3.12 (the version gottp's port follows; 3.13 changed
	// count_run): GOTTP_PYTHON's, GOTTP_YANGSON_PYTHON's, or python3 on
	// PATH (CI's). It needs no package, only the sort.
	var py string
	candidates := []string{os.Getenv("GOTTP_PYTHON"), os.Getenv("GOTTP_YANGSON_PYTHON")}
	if p, err := exec.LookPath("python3"); err == nil {
		candidates = append(candidates, p)
	}
	for _, p := range candidates {
		if p != "" && exec.Command(p, "-I", "-c", "import sys; sys.exit(sys.implementation.name != 'cpython' or sys.version_info[:2] != (3, 12))").Run() == nil {
			py = p
			break
		}
	}
	if py == "" {
		t.Skip("none of GOTTP_PYTHON, GOTTP_YANGSON_PYTHON and python3 on PATH is a CPython 3.12")
	}
	cases := sortCases()
	var keys [][]int
	for _, c := range cases {
		k := make([]int, len(c))
		for i, x := range c {
			k[i] = x.key
		}
		keys = append(keys, k)
	}
	in, _ := json.Marshal(keys)
	cmd := exec.Command(py, "-I", "-c", `import json, sys
class K:
    def __init__(self, k, i): self.k, self.i = k, i
    def __lt__(self, o): return self.k <= o.k
for keys in json.load(sys.stdin):
    l = [K(k, i) for i, k in enumerate(keys)]
    l.sort()
    print(json.dumps([x.i for x in l]))`)
	cmd.Stdin = strings.NewReader(string(in))
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for i, c := range cases {
		got := append([]sortItem(nil), c...)
		pySort(got, quirkyLt)
		var want []int
		if err := json.Unmarshal([]byte(lines[i]), &want); err != nil {
			t.Fatal(err)
		}
		g, _ := json.Marshal(ids(got))
		w, _ := json.Marshal(want)
		if string(g) != string(w) {
			t.Errorf("case %d (n=%d): order differs from CPython's", i, len(c))
		}
	}
}
