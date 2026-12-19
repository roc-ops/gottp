package macro

import (
	"cmp"
	"hash/maphash"
	"math"
	"slices"
	"sort"
	"strconv"

	"github.com/dop251/goja"
)

// JSON.parse's cost (#952 review r952f M2): what goja keeps of the value
// JSON.parse makes, item by item, measured on its live heap (go1.24,
// 64-bit). goja's JSON.parse reads the text with encoding/json's
// Decoder: an array is a []Value grown by append, then its object; an
// object is a goja object with a property map and a slice of its keys
// in order; a number is boxed (16 bytes) unless it is an integer goja
// and Go keep one of (-256 to 255) or -0; true, false and null are
// shared; a string is its text and its box.
const (
	jsonArray  = 592 // an array's object, with no items
	jsonObject = 208 // an object's, with no members
	jsonSlot   = 16  // an item's Value in an array, a key in an object's key slice
	jsonBoxed  = 16  // a number's box, an ASCII string's header
	jsonWide   = 32  // a UTF-16 string's header (a slice in a box)
	// An object's property map (a Go swiss map of a 16-byte key and a
	// 16-byte Value): one group of 8 slots up to 8 members, then a
	// table of groups (8 slots and 8 control bytes each) up to 7/8 full,
	// then (past 896, a full table) tables of 1024 slots (40 KiB) that
	// split in two when full (jsonTables).
	jsonGroup    = 8*32 + 8
	jsonTable    = 48
	jsonTableMax = 1024
	jsonTableUse = jsonTableMax * 7 / 8
	// goja's JSON.parse calls itself for each array or object in
	// another: past jsonDeep levels, the Go stack each level takes
	// (measured: 170 to 670 bytes, as it grows by doubling) counts too,
	// and past jsonDeepest the stack would pass Go's 1 GiB and end the
	// process (#952 review r952g S1).
	jsonDeep    = 1024
	jsonLevel   = 640
	jsonDeepest = 1 << 20
	// The scan's own bytes a level it is in, at most: a container and
	// a key (16 bytes each), twice for a slice that grows by doubling.
	jsonScanLevel = 64
	// jsonTooDeep is the cost of a text nested past jsonDeepest: more
	// than any budget.
	jsonTooDeep = 1 << 62
)

// jsonCost is the bytes goja's JSON.parse keeps for the value of the
// JSON text v (see the constants above): a scan in Go of the text's
// structure (the brackets and braces, keys, strings and numbers), not a
// parse. A text that isn't JSON costs what its parts would (a
// container it doesn't close too); JSON.parse then throws.
func jsonCost(v goja.Value) int64 { return jsonCostUpTo(v, math.MaxInt64) }

// jsonCostUpTo is jsonCost, but the scan stops once the cost passes
// limit (a budget it can't fit), so that its own stack of the
// containers it is in stays a small part of limit, and gives what it
// has (more than limit).
func jsonCostUpTo(v goja.Value, limit int64) int64 {
	s, text, ascii := jsText(v)
	c := jsonCounter{limit: limit}
	if ascii {
		for i := 0; i < len(text) && !c.stop; i++ {
			c.char(uint16(text[i]))
		}
	} else {
		for i, n := 0, s.Length(); i < n && !c.stop; i++ {
			c.char(s.CharAt(i))
		}
	}
	if c.stop {
		return max(c.total, limit+1)
	}
	c.end()
	return c.total
}

// jsonContainer is an array or object jsonCounter is in.
type jsonContainer struct {
	items  int64 // an array's items; an object's first key in keys
	object bool
	key    bool // an object's next string is a key
}

// jsonKey is a key of an object jsonCounter is in: a hash of its text,
// the text's cost and its value's. An object whose text has a key more
// than once has it once, with the last value, so its keys are counted
// when it closes (#952 review r952g S3): each key once and the last
// value of each. The largest value dropped in the text is counted once
// at its end: goja holds a key's value while it makes the next.
type jsonKey struct {
	hash      uint64
	cost, val int64
}

// push appends v to s, doubling s when it is full: append grows a
// large slice by a quarter, which made five times its size on the way,
// most of it garbage, for a text nested deep.
func push[T any](s []T, v T) []T {
	if len(s) == cap(s) {
		s = slices.Grow(s, max(len(s), 16))
	}
	return append(s, v)
}

// jsonSeed hashes keys: a seed of its own each process, so that no text
// can be made whose keys' hashes collide (and seem one key).
var jsonSeed = maphash.MakeSeed()

// jsonCounter adds up jsonCost a char at a time.
type jsonCounter struct {
	total, limit int64
	stop         bool
	stack        []jsonContainer
	depth        int // the most containers it was in at once
	keys         []jsonKey
	dropped      int64  // the largest value a repeated key dropped
	key          []byte // the key it is in, two bytes a UTF-16 unit

	// The string it is in: its length in UTF-16 units and UTF-8 bytes,
	// whether a char is past ASCII, and the escape it is in (hex is the
	// \u escape's digits left).
	inStr, isKey, esc bool
	hex               int
	code              rune
	units, bytes      int64
	wide              bool

	// The number or literal (true, false, null) it is in.
	num         []byte
	inNum, word bool
}

func (c *jsonCounter) char(ch uint16) {
	if c.inStr {
		c.strChar(ch)
		return
	}
	if c.inNum {
		if ch < 0x80 && (ch >= '0' && ch <= '9' || ch == '-' || ch == '+' || ch == '.' || ch == 'e' || ch == 'E') {
			if len(c.num) < 64 {
				c.num = append(c.num, byte(ch))
			}
			return
		}
		c.endNumber()
	}
	if c.word {
		if ch >= 'a' && ch <= 'z' {
			return
		}
		c.word = false
	}
	switch {
	case ch == '[' || ch == '{':
		c.value()
		top := jsonContainer{object: ch == '{', key: ch == '{'}
		if top.object {
			top.items = int64(len(c.keys))
		}
		c.stack = push(c.stack, top)
		if len(c.stack) > c.depth {
			c.depth = len(c.stack)
			// Each container it is in costs at least an empty array,
			// its level of the parse's stack, and the scan's. Past
			// jsonDeepest the text costs jsonTooDeep whatever follows:
			// the scan stops there, not at the end of a text nested
			// millions deep, whose stack it would build to no use with
			// no budget to stop it (ParseAlloc off: #952 round 17, CI
			// -race).
			if c.depth > jsonDeepest {
				c.total, c.stop = jsonTooDeep, true
			} else if c.total+int64(c.depth)*(jsonArray+jsonLevel+jsonScanLevel) > c.limit {
				c.stop = true
			}
		}
	case ch == ']' || ch == '}':
		c.close()
	case ch == ',':
		if n := len(c.stack); n > 0 && c.stack[n-1].object {
			c.stack[n-1].key = true
		}
	case ch == '"':
		c.inStr, c.units, c.bytes, c.wide = true, 0, 0, false
		c.isKey = false
		if n := len(c.stack); n > 0 && c.stack[n-1].object && c.stack[n-1].key {
			c.isKey = true
			c.stack[n-1].key = false
			c.key = c.key[:0]
			c.endValue(c.stack[n-1])
		} else {
			c.value()
		}
	case ch == '-' || ch >= '0' && ch <= '9':
		c.value()
		c.num, c.inNum = append(c.num[:0], byte(ch)), true
	case ch >= 'a' && ch <= 'z':
		c.value() // true, false, null: shared
		c.word = true
	}
}

// value counts an item of the array it is in (its slot is counted when
// the array closes).
func (c *jsonCounter) value() {
	if n := len(c.stack); n > 0 && !c.stack[n-1].object {
		c.stack[n-1].items++
	}
}

func (c *jsonCounter) close() {
	n := len(c.stack)
	if n == 0 {
		return
	}
	top := c.stack[n-1]
	c.stack = c.stack[:n-1]
	if top.object {
		// Its keys, each once, and the last value of each: the values
		// were counted as they were made, so a dropped one is taken off.
		c.endValue(top)
		keys := c.keys[top.items:]
		slices.SortStableFunc(keys, func(a, b jsonKey) int { return cmp.Compare(a.hash, b.hash) })
		var m int64
		for i, k := range keys {
			if i == 0 || k.hash != keys[i-1].hash {
				m++
				c.total += k.cost
			}
			if i+1 < len(keys) && k.hash == keys[i+1].hash {
				c.total -= k.val
				c.dropped = max(c.dropped, k.val)
			}
		}
		c.keys = c.keys[:top.items]
		c.total += jsonObject + jsonObjectMembers(m)
	} else {
		c.total += jsonArray + scanBlock(jsonSlot*growCap(top.items))
	}
}

func (c *jsonCounter) endNumber() {
	c.inNum = false
	if small, ok := smallInt(c.num); ok {
		if !small {
			c.total += jsonBoxed
		}
		return
	}
	f, err := strconv.ParseFloat(string(c.num), 64)
	if err == nil {
		if f == 0 || f == float64(int64(f)) && f >= -256 && f <= 255 {
			return // goja's cached ints, -0
		}
	}
	c.total += jsonBoxed
}

// end ends the text: the number it is in, and the containers it is in,
// which goja makes before it finds them unclosed (#952 review r952g
// S1); and the parse's stack past jsonDeep levels.
func (c *jsonCounter) end() {
	if c.inNum {
		c.endNumber()
	}
	if c.inStr && c.isKey {
		c.endKey()
	}
	for len(c.stack) > 0 {
		c.close()
	}
	c.total += c.dropped
	switch {
	case c.depth > jsonDeepest:
		c.total = jsonTooDeep
	case c.depth > jsonDeep:
		c.total += int64(c.depth) * jsonLevel
	}
}

// endKey counts the key it is in, as its object's when it closes; its
// value's cost is what total gains until endValue.
func (c *jsonCounter) endKey() {
	cost := jsonString(c.units, c.bytes, c.wide, true)
	if n := len(c.stack); n > 0 && c.stack[n-1].object {
		c.keys = push(c.keys, jsonKey{maphash.Bytes(jsonSeed, c.key), cost, -c.total})
		return
	}
	c.total += cost
}

// endValue ends the value of object top's last key, if it has one: at
// its next key, or when it closes.
func (c *jsonCounter) endValue(top jsonContainer) {
	if n := len(c.keys); int64(n) > top.items {
		c.keys[n-1].val += c.total
	}
}

// smallInt reports, for a number's text that is a short integer (ok),
// whether goja shares its value (small): -256 to 255.
func smallInt(b []byte) (small, ok bool) {
	i, neg := 0, false
	if len(b) > 0 && b[0] == '-' {
		i, neg = 1, true
	}
	if i == len(b) || len(b)-i > 6 {
		return false, false
	}
	n := 0
	for ; i < len(b); i++ {
		if b[i] < '0' || b[i] > '9' {
			return false, false
		}
		n = n*10 + int(b[i]-'0')
	}
	if neg {
		return n <= 256, true
	}
	return n <= 255, true
}

func (c *jsonCounter) strChar(ch uint16) {
	switch {
	case c.hex > 0:
		d := rune(-1)
		switch {
		case ch >= '0' && ch <= '9':
			d = rune(ch - '0')
		case ch >= 'a' && ch <= 'f':
			d = rune(ch-'a') + 10
		case ch >= 'A' && ch <= 'F':
			d = rune(ch-'A') + 10
		}
		if d >= 0 {
			c.code = c.code<<4 | d
		}
		if c.hex--; c.hex == 0 {
			c.unit(c.code)
		}
	case c.esc:
		c.esc = false
		// An escape is the char it stands for (#952 review r952h M1):
		// "\n" is a different key from "n".
		switch ch {
		case 'u':
			c.hex, c.code = 4, 0
		case 'b':
			c.unit('\b')
		case 'f':
			c.unit('\f')
		case 'n':
			c.unit('\n')
		case 'r':
			c.unit('\r')
		case 't':
			c.unit('\t')
		default: // '"', '\\', '/' and (not JSON) any other char.
			c.unit(rune(ch))
		}
	case ch == '\\':
		c.esc = true
	case ch == '"':
		c.inStr = false
		if c.isKey {
			c.endKey()
		} else {
			c.total += jsonString(c.units, c.bytes, c.wide, false)
		}
	default:
		c.unit(rune(ch))
	}
}

// unit counts a UTF-16 unit of a string's value: its UTF-8 bytes (half
// of a surrogate pair's 4).
func (c *jsonCounter) unit(r rune) {
	c.units++
	if c.isKey {
		c.key = append(c.key, byte(r), byte(r>>8))
	}
	switch {
	case r < 0x80:
		c.bytes++
	case r < 0x800:
		c.bytes += 2
		c.wide = true
	case r >= 0xd800 && r < 0xe000:
		c.bytes += 2
		c.wide = true
	default:
		c.bytes += 3
		c.wide = true
	}
}

// jsonString is what goja keeps of a string of units UTF-16 units
// (bytes UTF-8 bytes), wide when a char is past ASCII: a key's text
// (its box is the map's), or a value's text and box. An ASCII text is
// the Go string the decoder made (one byte, or none, is Go's own); a
// wide one is UTF-16 with a leading mark.
func jsonString(units, bytes int64, wide, key bool) int64 {
	if wide {
		data := 2 * (units + 1)
		if key {
			return sizeClass(max(16, data))
		}
		if data < 16 {
			return jsonWide + 8
		}
		return jsonWide + sizeClass(data)
	}
	var data int64
	if bytes > 1 {
		data = sizeClass(max(16, bytes))
	}
	if key || bytes == 0 {
		return data
	}
	return jsonBoxed + data
}

// jsonObjectMembers is an object's cost past jsonObject for m members:
// its key slice and its property map.
func jsonObjectMembers(m int64) int64 {
	if m == 0 {
		return 0
	}
	n := scanBlock(jsonSlot * growCap(m))
	switch {
	case m <= 8:
		return n + sizeClass(jsonGroup)
	case m <= jsonTableUse:
		slots := int64(16)
		for m*8 > slots*7 {
			slots *= 2
		}
		return n + scanBlock(slots/8*jsonGroup) + jsonTable
	}
	t := jsonTables(m)
	return n + int64(t*float64(scanBlock(jsonTableMax/8*jsonGroup)+jsonTable)) + scanBlock(8*int64(math.Ceil(t)))
}

// jsonTables is the number of full-size tables a map of m (more than
// jsonTableUse) members has, on average: a table splits in two when its
// members (a key's hash picks its table) pass jsonTableUse. Its tables
// split level by level: at the last level, of t tables, each holds about
// m/t members, give or take its square root, so some of them have split
// and some not.
func jsonTables(m int64) float64 {
	t := int64(1)
	for m > t*jsonTableUse {
		t *= 2
	}
	// t tables would hold them all; at t/2 the tables are over-full
	// but some, short of the mean, haven't split, and at t some of the
	// split ones are over-full too and have split again.
	over := func(load float64) float64 { // the share of tables of load that split
		return 0.5 * math.Erfc((jsonTableUse+0.5-load)/math.Sqrt(2*load))
	}
	half := float64(t / 2)
	parent := 1.0 // one table holds all m: it has split
	if t > 2 {
		parent = over(float64(m) / half)
	}
	child := over(float64(m) / float64(t))
	return half * (1 - parent + parent*2*(1+child))
}

// growCap is the capacity of a slice of 16-byte items that hold
// pointers (a Value, a key) that append grew to n items from none (Go's
// growslice: double up to 256, then by a quarter and 192, each grown to
// the items its block holds: scanBlock, less its header).
func growCap(n int64) int64 {
	var c int64
	for c < n {
		nc := c
		switch {
		case c+1 > 2*c:
			nc = c + 1
		case c < 256:
			nc = 2 * c
		default:
			for nc < c+1 {
				nc += (nc + 3*256) >> 2
			}
		}
		b := nc * jsonSlot
		c = (scanBlock(b) - scanHeader(b)) / jsonSlot
	}
	return c
}

// scanBlock is the bytes Go allocates for a block of n bytes that holds
// pointers: past 512 bytes, a small one has an 8-byte header first
// (runtime.roundupsize: #952 review r952g M1).
func scanBlock(n int64) int64 { return sizeClass(n + scanHeader(n)) }

// scanHeader is the header of scanBlock(n).
func scanHeader(n int64) int64 {
	if n > 512 && n <= 32768-8 {
		return 8
	}
	return 0
}

// goSizeClasses are Go's small allocation sizes (runtime/sizeclasses.go).
var goSizeClasses = [...]int64{8, 16, 24, 32, 48, 64, 80, 96, 112, 128, 144, 160, 176, 192, 208, 224, 240, 256, 288, 320, 352, 384, 416, 448, 480, 512, 576, 640, 704, 768, 896, 1024, 1152, 1280, 1408, 1536, 1792, 2048, 2304, 2688, 3072, 3200, 3456, 4096, 4864, 5376, 6144, 6528, 6784, 6912, 8192, 9472, 9728, 10240, 10880, 12288, 13568, 14336, 16384, 18432, 19072, 20480, 21760, 24576, 27264, 28672, 32768}

// sizeClass is the bytes Go allocates for n: its size class, or past
// 32 KiB whole 8 KiB pages.
func sizeClass(n int64) int64 {
	if n <= 0 {
		return 0
	}
	if n > 32768 {
		return (n + 8191) &^ 8191
	}
	return goSizeClasses[sort.Search(len(goSizeClasses), func(i int) bool { return goSizeClasses[i] >= n })]
}
