package agents

import (
	"strings"
	"unicode/utf8"
)

// InputMark finds the mark of a harness's input at the start of line: input
// is `marks.input` of the harness's file, which names a rune for each way
// the harness draws its input. Copilot CLI draws two: the plain prompt "❯"
// between two rules, and, where it knows its terminal's colours, a rail
// whose bar "┃" begins every row of the input. Every other kind has one
// rune. rest is line without the mark. The pane's reader (herdr) and the
// dispatcher's reading of an error line both ask here, so that a line
// begins the input in one sense.
func InputMark(input, line string) (mark rune, rest string, ok bool) {
	mark, size := utf8.DecodeRuneInString(line)
	if size == 0 || mark == utf8.RuneError || !strings.ContainsRune(input, mark) {
		return 0, line, false
	}
	return mark, line[size:], true
}
