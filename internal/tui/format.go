package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// grouped writes digits in groups of three separated by a space.
func grouped(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + " " + s[i:]
	}
	return s
}

// unitSize uses K/M/G/T with at most three significant digits.
func unitSize(n int64) string {
	if n < 1024 {
		return strconv.FormatInt(n, 10) + " B"
	}
	v, units := float64(n)/1024, "KMGTPE"
	i := 0
	for v >= 999.5 && i < len(units)-1 {
		v /= 1024
		i++
	}
	format := "%.0f"
	switch {
	case v < 9.995:
		format = "%.2f"
	case v < 99.95:
		format = "%.1f"
	}
	s := fmt.Sprintf(format, v)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s + " " + string(units[i]) + "B"
}

// columnSize prefers exact grouped bytes when they fit.
func columnSize(n int64, width int) string {
	if s := grouped(n); len(s) <= width {
		return s
	}
	return unitSize(n)
}

func dateText(t time.Time, iso bool) string {
	switch {
	case t.IsZero():
		return ""
	case iso:
		return t.Format("2006-01-02")
	default:
		return t.Format("02.01.06")
	}
}

func timeText(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format("15:04")
}

// extension includes compound ones such as .tar.gz; dotfiles have none.
func extension(name string) string {
	i := strings.LastIndexByte(name, '.')
	if i <= 0 {
		return ""
	}
	if j := strings.LastIndexByte(name[:i], '.'); j > 0 && strings.EqualFold(name[j:i], ".tar") {
		i = j
	}
	return name[i:]
}

// head returns the longest prefix of at most width cells.
func head(s string, width int) string {
	used := 0
	for i, r := range s {
		if used += runeWidth(r); used > width {
			return s[:i]
		}
	}
	return s
}

// tail returns the longest suffix of at most width cells.
func tail(s string, width int) string {
	r := []rune(s)
	used, i := 0, len(r)
	for i > 0 && used+runeWidth(r[i-1]) <= width {
		i--
		used += runeWidth(r[i])
	}
	return string(r[i:])
}

// fitName cuts the middle of the stem and keeps the extension.
func fitName(name string, width int, ellipsis rune) string {
	name = printable(name)
	if textWidth(name) <= width {
		return name
	}
	ext := extension(name)
	keep := width - 1 - textWidth(ext)
	if keep < 2 {
		return head(name, width-1) + string(ellipsis)
	}
	stem := name[:len(name)-len(ext)]
	front := head(stem, (keep+1)/2)
	return front + string(ellipsis) + tail(stem[len(front):], keep-textWidth(front)) + ext
}

// shortenPath drops leading segments so that the last ones stay visible.
func shortenPath(p string, width int, ellipsis rune) string {
	if textWidth(p) <= width {
		return p
	}
	rest := tail(p, width-1)
	if i := strings.IndexAny(rest, `/\`); i > 0 {
		rest = rest[i:]
	}
	return string(ellipsis) + rest
}

func etaText(remaining int64, speed float64) string {
	if speed < 1 || remaining <= 0 {
		return "-:--"
	}
	s := int64(float64(remaining)/speed + 0.5)
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}
