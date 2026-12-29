// Package textcut holds the line and length cuts of texts; lengths count runes except Bytes.
package textcut

import "strings"

const mark = "…"

// FirstLine is the first line of the trimmed s, itself trimmed.
func FirstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")

	return strings.TrimSpace(line)
}

// OneLine joins the words of s with one space.
func OneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// Cut is the first n runes of s.
func Cut(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}

		n--
	}

	return s
}

// Ellipsis is Cut with the mark appended when s is longer than n runes.
func Ellipsis(s string, n int) string {
	if head := Cut(s, n); len(head) < len(s) {
		return head + mark
	}

	return s
}

// Fit is at most n runes of s, the mark included.
func Fit(s string, n int) string {
	if len(Cut(s, n)) == len(s) {
		return s
	}

	return Cut(s, n-1) + mark
}

// Bytes is the longest prefix of s of at most n bytes that ends on a rune boundary.
func Bytes(s string, n int) string {
	if len(s) <= n {
		return s
	}

	return strings.ToValidUTF8(s[:n], "")
}
