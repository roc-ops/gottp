package pyre

import (
	"fmt"
	"strings"
	"testing"
)

// benchLines returns about 10 MB of device-output lines. With mixed, one
// line in 50 has non-ASCII text (a description in French, a Kelvin sign).
func benchLines(mixed bool) []string {
	var lines []string
	size := 0
	for i := 0; size < 10<<20; i++ {
		var l string
		switch i % 5 {
		case 0:
			l = fmt.Sprintf("interface GigabitEthernet0/%d", i%48)
		case 1:
			l = fmt.Sprintf(" description uplink to core-%d port %d", i%7, i)
		case 2:
			l = fmt.Sprintf(" ip address 10.%d.%d.1 255.255.255.0", i%256, (i/256)%256)
		case 3:
			l = fmt.Sprintf(" Input rate %d bps, %d packets/sec, xxyx", i*13, i%1000)
		default:
			l = " no shutdown"
		}
		if mixed && i%50 == 7 {
			l = fmt.Sprintf(" description liaison été café-%d 25K", i)
		}
		lines = append(lines, l)
		size += len(l) + 1
	}
	return lines
}

var benchPatterns = []string{
	`^interface (\S+)`,
	`\bip address (\S+) (\S+)`,
	`(?i)description (.+)`,
	`(\d+) bps, (\d+) packets`,
	`\b\w+\b`,
	`[a-z]+-\d+`,
}

// BenchmarkMatch10MB matches each pattern on each line of 10 MB, as the
// runtime matches a template line's regex (ForText, FindStringSubmatch).
func BenchmarkMatch10MB(b *testing.B) {
	for _, mixed := range []bool{false, true} {
		lines := benchLines(mixed)
		text := strings.Join(lines, "\n")
		allASCII := IsASCII(text)
		for _, p := range benchPatterns {
			re := MustCompile(p)
			name := fmt.Sprintf("mixed=%v/%s", mixed, p)
			b.Run(name, func(b *testing.B) {
				b.SetBytes(int64(len(text)))
				for i := 0; i < b.N; i++ {
					n := 0
					for _, l := range lines {
						if re.ForText(l, allASCII).FindStringSubmatch(l) != nil {
							n++
						}
					}
				}
			})
		}
	}
}

// BenchmarkSub10MB runs Sub on each line of 10 MB.
func BenchmarkSub10MB(b *testing.B) {
	for _, mixed := range []bool{false, true} {
		lines := benchLines(mixed)
		size := 0
		for _, l := range lines {
			size += len(l) + 1
		}
		for _, c := range [][2]string{{`\s+`, " "}, {`x*`, "-"}, {`(\d+)`, `<\1>`}, {`\b`, "|"}} {
			re := MustCompile(c[0])
			b.Run(fmt.Sprintf("mixed=%v/%s", mixed, c[0]), func(b *testing.B) {
				b.SetBytes(int64(size))
				for i := 0; i < b.N; i++ {
					for _, l := range lines {
						if _, err := re.Sub(c[1], l, 0); err != nil {
							b.Fatal(err)
						}
					}
				}
			})
		}
	}
}
