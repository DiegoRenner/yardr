package agents

import "testing"

func TestInputMark(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, input, line string
		mark              rune
		rest              string
		ok                bool
	}{
		{"one mark", "❯", "❯ text", '❯', " text", true},
		{"another kind's mark", "❯", "› text", 0, "› text", false},
		{"the first of two", "┃❯", "┃ text", '┃', " text", true},
		{"the second of two", "┃❯", "❯", '❯', "", true},
		{"neither of two", "┃❯", "│ text", 0, "│ text", false},
		{"a mark that is not first on the line", "┃❯", " ❯ text", 0, " ❯ text", false},
		{"a file that names none", "", "❯ text", 0, "❯ text", false},
		{"an empty line", "┃❯", "", 0, "", false},
		{"a byte that is no text", "┃❯", "\xff┃", 0, "\xff┃", false},
	} {
		if mark, rest, ok := InputMark(c.input, c.line); mark != c.mark || rest != c.rest || ok != c.ok {
			t.Errorf("%s: InputMark(%q, %q) = %q, %q, %v; want %q, %q, %v", c.name, c.input, c.line, mark, rest, ok, c.mark, c.rest, c.ok)
		}
	}
}
