package table

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

func DisplayWidth(s string) int {
	n := 0
	for _, r := range stripANSI(s) {
		n += runeWidth(r)
	}
	return n
}

func stripANSI(s string) string {
	if !strings.ContainsRune(s, 0x1b) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		i = skipANSI(s, i)
		if i == len(s) {
			break
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		b.WriteRune(r)
		i += size
	}
	return b.String()
}

// skipANSI skips complete CSI sequences, the controls used by this package.
// A truncated CSI consumes the remaining bytes, as it does in DisplayWidth.
func skipANSI(s string, i int) int {
	for strings.HasPrefix(s[i:], "\x1b[") {
		i = csiEnd(s, i)
	}
	return i
}

func csiEnd(s string, i int) int {
	i += 2
	for i < len(s) {
		c := s[i]
		i++
		if c >= '@' && c <= '~' {
			break
		}
	}
	return i
}

func isReset(sequence string) bool { return sequence == "\x1b[0m" || sequence == "\x1b[m" }

func needsReset(s string) bool {
	for {
		j := strings.LastIndex(s, "\x1b[")
		if j < 0 {
			return false
		}
		sequence := s[j:csiEnd(s, j)]
		if strings.HasSuffix(sequence, "m") {
			return !isReset(sequence)
		}
		s = s[:j]
	}
}

// nextCluster keeps combining marks, emoji modifiers, flags and joined
// emoji together. Cell counts still follow runeWidth, as in DisplayWidth.
// A leading style belongs to its next visible character.
func nextCluster(s string, i int) (first rune, end, width int) {
	i = skipANSI(s, i)
	if i == len(s) {
		return 0, i, 0
	}
	first, size := utf8.DecodeRuneInString(s[i:])
	end, width = i+size, runeWidth(first)
	const joiner = '\u200d'
	prev := first
	for end < len(s) {
		j := skipANSI(s, end)
		if j == len(s) {
			return first, j, width
		}
		r, size := utf8.DecodeRuneInString(s[j:])
		flag := isRegionalIndicator(first) && isRegionalIndicator(r) && end == i+utf8.RuneLen(first)
		modifier := r >= 0x1f3fb && r <= 0x1f3ff || r >= 0xe0020 && r <= 0xe007f
		if r != joiner && prev != joiner && !flag && !modifier && !unicode.IsMark(r) {
			// Keep a closing style on the same line as its last character.
			for end < j {
				after := csiEnd(s, end)
				if !isReset(s[end:after]) {
					break
				}
				end = after
			}
			break
		}
		width += runeWidth(r)
		end = j + size
		prev = r
	}
	return first, end, width
}

func isRegionalIndicator(r rune) bool { return r >= 0x1f1e6 && r <= 0x1f1ff }

func PadRight(s string, width int) string {
	pad := width - DisplayWidth(s)
	if pad <= 0 {
		return s
	}
	b := make([]byte, 0, len(s)+pad)
	b = append(b, s...)
	for i := 0; i < pad; i++ {
		b = append(b, ' ')
	}
	return string(b)
}

func Truncate(s string, width int) string {
	return TruncateEllipsis(s, width, "…")
}

func TruncateEllipsis(s string, width int, ell string) string {
	if width <= 0 {
		return ""
	}
	if DisplayWidth(s) <= width {
		return s
	}
	if ell == "" {
		ell = "…"
	}
	ew := DisplayWidth(ell)
	if width <= ew {
		return truncateRunes(ell, width)
	}
	return truncateRunes(s, width-ew) + ell
}

func truncateRunes(s string, width int) string {
	for i := 0; i < len(s); {
		_, end, w := nextCluster(s, i)
		if w > width {
			prefix := s[:i]
			// The omitted suffix may contain the closing SGR. Reset before the
			// ellipsis and padding so styles cannot escape into the next column.
			if needsReset(prefix) {
				return prefix + "\x1b[0m"
			}
			return prefix
		}
		width -= w
		i = end
	}
	return s
}

func PadLeft(s string, width int) string {
	pad := width - DisplayWidth(s)
	if pad <= 0 {
		return s
	}
	b := make([]byte, 0, len(s)+pad)
	for i := 0; i < pad; i++ {
		b = append(b, ' ')
	}
	b = append(b, s...)
	return string(b)
}

func Wrap(s string, width int) []string {
	s = strings.TrimRight(s, "\n")
	if width <= 0 || DisplayWidth(s) <= width {
		return []string{s}
	}
	var lines []string
	for s != "" {
		if DisplayWidth(s) <= width {
			lines = append(lines, s)
			break
		}
		chunk, rest := splitDisplay(s, width)
		if chunk == "" {
			lines = append(lines, rest)
			break
		}
		lines = append(lines, chunk)
		s = rest
	}
	return lines
}

func splitDisplay(s string, width int) (string, string) {
	n := 0
	lastSpace := 0
	lastPunct := 0
	var prev rune
	wordStart := 0
	for i := 0; i < len(s); {
		r, end, w := nextCluster(s, i)
		if isASCIIWord(r) && !isASCIIWord(prev) {
			wordStart = i
		}
		if n+w > width {
			if lastPunct > 0 {
				return strings.TrimRight(s[:lastPunct], " "), strings.TrimLeft(s[lastPunct:], " ")
			}
			if lastSpace > 0 {
				return strings.TrimRight(s[:lastSpace], " "), strings.TrimLeft(s[lastSpace:], " ")
			}
			if isASCIIWord(r) && wordStart > 0 {
				return s[:wordStart], s[wordStart:]
			}
			if i == 0 {
				i = end
			}
			return s[:i], s[i:]
		}
		n += w
		if r == ' ' {
			nxt, _ := utf8.DecodeRuneInString(s[skipANSI(s, end):])
			if prev != '·' && nxt != '·' && !isWide(nxt) {
				lastSpace = i
			}
		} else if r == '，' || r == '。' || r == '、' {
			lastPunct = end
		}
		prev = r
		i = end
	}
	return s, ""
}

func runeWidth(r rune) int {
	if r == 0 || r == '\u200b' {
		return 0
	}
	if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cc, r) {
		return 0
	}
	if isWide(r) {
		return 2
	}
	return 1
}

func isASCIIWord(r rune) bool {
	return r == '_' || r == '/' || r == '-' ||
		(r >= '0' && r <= '9') ||
		(r >= 'A' && r <= 'Z') ||
		(r >= 'a' && r <= 'z')
}

func isWide(r rune) bool {
	switch {
	case r >= 0x1100 && r <= 0x115F:
		return true
	case r == 0x2329 || r == 0x232A:
		return true
	case r >= 0x2E80 && r <= 0xA4CF && r != 0x303F:
		return true
	case r >= 0xAC00 && r <= 0xD7A3:
		return true
	case r >= 0xF900 && r <= 0xFAFF:
		return true
	case r >= 0xFE10 && r <= 0xFE19:
		return true
	case r >= 0xFE30 && r <= 0xFE6F:
		return true
	case r >= 0xFF00 && r <= 0xFF60:
		return true
	case r >= 0xFFE0 && r <= 0xFFE6:
		return true
	case r >= 0x1F300 && r <= 0x1F64F:
		return true
	case r >= 0x1F680 && r <= 0x1F6FF:
		return true
	case r >= 0x1F900 && r <= 0x1F9FF:
		return true
	case r >= 0x1FA00 && r <= 0x1FAFF:
		return true
	case r >= 0x20000 && r <= 0x3FFFD:
		return true
	default:
		return false
	}
}
