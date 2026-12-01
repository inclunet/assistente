package textutil

import "unicode/utf8"

// ExcerptBytes preserva as extremidades do texto e contabiliza o marcador no limite em bytes.
func ExcerptBytes(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	const marker = "\n... [truncated] ...\n"
	if limit < len(marker)+2 {
		if limit >= len("…") {
			return "…"
		}
		return ""
	}
	available := limit - len(marker)
	headEnd := (available + 1) / 2
	tailStart := len(s) - available/2
	for headEnd > 0 && !utf8.RuneStart(s[headEnd]) {
		headEnd--
	}
	for tailStart < len(s) && !utf8.RuneStart(s[tailStart]) {
		tailStart++
	}
	return s[:headEnd] + marker + s[tailStart:]
}
