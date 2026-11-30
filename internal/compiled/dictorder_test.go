package compiled

import (
	"fmt"
	"sync"
	"testing"
)

// TestGroupMacroTwoKeyDictOrder checks that a group macro's [{k1: v1,
// k2: v2}] saved as the first record gives {k1: k2}, as Python's
// dict.update reads the dict as its keys in order (#193), in concurrent
// parses, and that the parses leave nothing recorded.
func TestGroupMacroTwoKeyDictOrder(t *testing.T) {
	src := "<macro>\ndef m(data):\n    d = {}\n    d[data[\"k\"]] = 1\n    d[\"aa\"] = 2\n    return [d]\n</macro>\n<group name=\"g\" macro=\"m\">\nkey {{ k }}\n</group>\n"
	rt := NewRuntime(compileForMacroTest(t, src))
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			k := fmt.Sprintf("z%d", i)
			res, err := rt.Parse(map[string]string{"Default_Input": "key " + k}, nil, nil)
			if err != nil {
				t.Error(err)
				return
			}
			if got, want := fmt.Sprint(res), "[map[g:map["+k+":aa]]]"; got != want {
				t.Errorf("got %s, want %s", got, want)
			}
		}()
	}
	wg.Wait()
	n := 0
	dictOrders.Range(func(any, any) bool { n++; return true })
	if n != 0 {
		t.Errorf("%d key orders left recorded", n)
	}
}
