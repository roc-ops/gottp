package returners

import (
	"fmt"
	"strings"
	"time"
)

// Strftime is Python's time.strftime(format, t) in the C locale, as TTP
// formats an output's filename. Python calls the platform's strftime, so
// what it writes differs between platforms; gottp writes what it writes
// on macOS (FreeBSD's strftime), on every platform:
//
//   - every directive of macOS's strftime(3): %a %A %b %B %c %C %d %D %e
//     %F %g %G %h %H %I %j %k %l %m %M %n %p %r %R %s %S %t %T %u %U %v
//     %V %w %W %x %X %y %Y %z %Z %+ %%, in the C locale;
//   - the flags "-" (no padding), "_" (pad with spaces) and "0" (pad with
//     zeros) before a numeric directive (%-d), and the E and O modifiers,
//     which change nothing in the C locale (%Ey is %y);
//   - a directive it doesn't know, such as %Q or %f, is written as the
//     character after the % (and its flag and modifier): "Q", as macOS
//     writes it (glibc, on Linux, writes "%Q"), and a "%" at the end of
//     the format is written as it is.
func Strftime(format string, t time.Time) string {
	var b strings.Builder
	for i := 0; i < len(format); i++ {
		c := format[i]
		if c != '%' {
			b.WriteByte(c)
			continue
		}
		if i+1 >= len(format) {
			b.WriteByte('%')
			break
		}
		i++
		var flag byte
		if strings.IndexByte("-_0", format[i]) >= 0 {
			flag = format[i]
			if i+1 >= len(format) {
				b.WriteByte(flag)
				break
			}
			i++
		}
		if format[i] == 'E' || format[i] == 'O' {
			if i+1 >= len(format) {
				b.WriteByte(format[i])
				break
			}
			i++
		}
		b.WriteString(padStrftime(strftimeDirective(format[i], t), format[i], flag))
	}
	return b.String()
}

// strftimeWidths are the numeric directives' widths, which the "-", "_"
// and "0" flags change the padding of.
var strftimeWidths = map[byte]int{
	'C': 2, 'd': 2, 'e': 2, 'g': 2, 'H': 2, 'I': 2, 'j': 3, 'k': 2, 'l': 2,
	'm': 2, 'M': 2, 'S': 2, 'U': 2, 'V': 2, 'W': 2, 'y': 2,
}

// padStrftime pads s, what directive d wrote, as flag asks. %z's flag
// pads its hhmm, as a number of width 4.
func padStrftime(s string, d, flag byte) string {
	if flag == 0 {
		return s
	}
	if d == 'z' && len(s) > 1 {
		return s[:1] + padNumber(s[1:], 4, flag)
	}
	if width, ok := strftimeWidths[d]; ok {
		return padNumber(s, width, flag)
	}
	return s
}

// padNumber pads the number s to width: with spaces for the "_" flag,
// with zeros for "0", and not at all for "-".
func padNumber(s string, width int, flag byte) string {
	digits := strings.TrimLeft(s, " 0")
	if digits == "" {
		digits = "0"
	}
	switch flag {
	case '_':
		return strings.Repeat(" ", max(width-len(digits), 0)) + digits
	case '0':
		return strings.Repeat("0", max(width-len(digits), 0)) + digits
	}
	return digits
}

func strftimeDirective(d byte, t time.Time) string {
	hour12 := t.Hour() % 12
	if hour12 == 0 {
		hour12 = 12
	}
	switch d {
	case 'a':
		return t.Format("Mon")
	case 'A':
		return t.Format("Monday")
	case 'b', 'h':
		return t.Format("Jan")
	case 'B':
		return t.Format("January")
	case 'c':
		return Strftime("%a %b %e %H:%M:%S %Y", t)
	case 'C':
		return fmt.Sprintf("%02d", t.Year()/100)
	case 'd':
		return fmt.Sprintf("%02d", t.Day())
	case 'D':
		return Strftime("%m/%d/%y", t)
	case 'e':
		return fmt.Sprintf("%2d", t.Day())
	case 'F':
		return Strftime("%Y-%m-%d", t)
	case 'G':
		y, _ := t.ISOWeek()
		return fmt.Sprintf("%d", y)
	case 'g':
		y, _ := t.ISOWeek()
		return fmt.Sprintf("%02d", y%100)
	case 'H':
		return fmt.Sprintf("%02d", t.Hour())
	case 'I':
		return fmt.Sprintf("%02d", hour12)
	case 'j':
		return fmt.Sprintf("%03d", t.YearDay())
	case 'k':
		return fmt.Sprintf("%2d", t.Hour())
	case 'l':
		return fmt.Sprintf("%2d", hour12)
	case 'm':
		return fmt.Sprintf("%02d", int(t.Month()))
	case 'M':
		return fmt.Sprintf("%02d", t.Minute())
	case 'n':
		return "\n"
	case 'p':
		if t.Hour() < 12 {
			return "AM"
		}
		return "PM"
	case 'r':
		return Strftime("%I:%M:%S %p", t)
	case 'R':
		return Strftime("%H:%M", t)
	case 's':
		return fmt.Sprintf("%d", t.Unix())
	case 'S':
		return fmt.Sprintf("%02d", t.Second())
	case 't':
		return "\t"
	case 'T', 'X':
		return Strftime("%H:%M:%S", t)
	case 'u':
		wd := int(t.Weekday())
		if wd == 0 {
			wd = 7
		}
		return fmt.Sprintf("%d", wd)
	case 'U':
		return fmt.Sprintf("%02d", (t.YearDay()+6-int(t.Weekday()))/7)
	case 'V':
		_, w := t.ISOWeek()
		return fmt.Sprintf("%02d", w)
	case 'v':
		return Strftime("%e-%b-%Y", t)
	case 'w':
		return fmt.Sprintf("%d", int(t.Weekday()))
	case 'W':
		return fmt.Sprintf("%02d", (t.YearDay()+6-(int(t.Weekday())+6)%7)/7)
	case 'x':
		return Strftime("%m/%d/%y", t)
	case 'y':
		return fmt.Sprintf("%02d", t.Year()%100)
	case 'Y':
		return fmt.Sprintf("%d", t.Year())
	case 'z':
		return t.Format("-0700")
	case 'Z':
		return t.Format("MST")
	case '+':
		return Strftime("%a %b %e %H:%M:%S %Z %Y", t)
	case '%':
		return "%"
	}
	return string(d)
}
