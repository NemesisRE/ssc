package fleet

import (
	"bytes"
	"crypto/sha256"
	"hash"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/i18n"
)

// keepBytes limits what stays in memory of the beginning and of the end of an output.
const keepBytes = 64 << 10

// Output is what a command has written, ready for the screen.
type Output struct {
	// Text has no characters that a terminal would obey.
	Text string
	// Sum is of everything that the command has written, also what Text leaves out.
	Sum [sha256.Size]byte
}

// collector keeps the beginning and the end of an output, and a sum of all of it.
type collector struct {
	head, tail []byte
	size       int
	sum        hash.Hash
}

func (c *collector) Write(p []byte) (int, error) {
	if c.sum == nil {
		c.sum = sha256.New()
	}
	c.sum.Write(p)
	c.size += len(p)
	rest := p
	if room := keepBytes - len(c.head); room > 0 {
		n := min(room, len(rest))
		c.head, rest = append(c.head, rest[:n]...), rest[n:]
	}
	c.tail = append(c.tail, rest[max(0, len(rest)-keepBytes):]...)
	if len(c.tail) > 2*keepBytes {
		c.tail = append([]byte(nil), c.tail[len(c.tail)-keepBytes:]...)
	}
	return len(p), nil
}

// Said makes the messages of a program ready for the screen.
func Said(raw []byte) Output {
	var c collector
	_, _ = c.Write(raw)
	return c.output()
}

func (c *collector) output() Output {
	var out Output
	if c.sum != nil {
		c.sum.Sum(out.Sum[:0])
	}
	tail := c.tail[max(0, len(c.tail)-keepBytes):]
	left := c.size - len(c.head) - len(tail)
	if left == 0 {
		out.Text = clean(append(bytes.Clone(c.head), tail...))
		return out
	}
	// Do not begin or end within a character.
	head := c.head
	for len(head) > 0 && !utf8.RuneStart(head[len(head)-1]) {
		head = head[:len(head)-1]
	}
	if len(head) > 0 && head[len(head)-1] >= utf8.RuneSelf {
		head = head[:len(head)-1]
	}
	for len(tail) > 0 && !utf8.RuneStart(tail[0]) {
		tail = tail[1:]
	}
	out.Text = clean(head) + "\n" + i18n.Tf("[… %d KiB left out …]", (left+1023)/1024) + "\n" + clean(tail)
	return out
}

// colours are the sequences that programs use for looks. They do not carry any text.
var colours = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b[()][0-9A-Za-z]`)

// Clean makes an output safe that was saved in a file.
func Clean(text string) string { return clean([]byte(text)) }

// clean makes an output safe for the screen. What a terminal would obey becomes visible,
// so that no host can hide a part of its answer or change what others have said.
func clean(raw []byte) string {
	text := strings.ToValidUTF8(string(raw), "\ufffd")
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\u00a0", " ").Replace(colours.ReplaceAllString(text, ""))
	text = strings.ReplaceAll(hostlist.Visible(text), "<U+FFFD>", "\ufffd")
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(expandTabs(l), " ")
	}
	return strings.Join(lines, "\n")
}

func expandTabs(line string) string {
	if !strings.Contains(line, "\t") {
		return line
	}
	var out strings.Builder
	at := 0
	for i, part := range strings.Split(line, "\t") {
		if i > 0 {
			gap := 8 - at%8
			out.WriteString(strings.Repeat(" ", gap))
			at += gap
		}
		out.WriteString(part)
		at += ansi.StringWidth(part)
	}
	return out.String()
}
