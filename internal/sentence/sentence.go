// Package sentence reflows the text of a paragraph to one sentence per line.
//
// It reads inline syntax only as far as the reflow needs it: where a sentence
// ends, and which spans a split or a join inside would break.
package sentence

import (
	"bytes"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Reflow joins lines into one run of text and splits it again after every
// sentence. A hard line break stays a line end, and so does a line end inside
// an opaque span.
func Reflow(lines [][]byte) [][]byte {
	t := newText(bytes.Join(lines, lineEnd))

	var out []byte
	for i := range t.words {
		out = append(out, t.word(i)...)
		if i < len(t.words)-1 {
			out = append(out, t.between(i)...)
		}
	}
	return bytes.Split(out, lineEnd)
}

var lineEnd = []byte("\n")

// A span is a run of the text by its byte offsets.
type span struct{ start, end int }

// text is a paragraph cut into words, with the opaque spans in it.
type text struct {
	src   []byte
	words []span
	// opaque holds the spans that are never split or joined, in order.
	opaque []span
}

func newText(src []byte) *text {
	t := &text{src: src}
	t.words = t.split()
	return t
}

func (t *text) word(i int) []byte { return t.src[t.words[i].start:t.words[i].end] }

// gap returns the whitespace between word i and the next.
func (t *text) gap(i int) []byte { return t.src[t.words[i].end:t.words[i+1].start] }

func (t *text) startsLine(i int) bool {
	return i == 0 || bytes.Contains(t.gap(i-1), lineEnd)
}

func (t *text) endsLine(i int) bool {
	return i == len(t.words)-1 || bytes.Contains(t.gap(i), lineEnd)
}

// between returns what the reflow writes between word i and the next.
func (t *text) between(i int) []byte {
	gap := t.gap(i)
	lineBreak := bytes.Contains(gap, lineEnd)
	switch {
	case lineBreak && (t.hardBreak(i) || t.dashBesideIndent(i, gap)):
		return gap
	case t.plusAloneOnLine(i), t.plusAloneOnLine(i + 1):
		return gap
	case t.endsSentence(i), lineBreak && t.keepsLineEnd(i):
		return lineEnd
	case lineBreak:
		return []byte(" ")
	default:
		return gap
	}
}

// split cuts the text into words at whitespace.
func (t *text) split() []span {
	var words []span
	i := 0
	for {
		for i < len(t.src) && isSpace(t.src[i]) {
			i++
		}
		if i == len(t.src) {
			return words
		}
		start := i
		i = t.wordEnd(i)
		words = append(words, span{start, i})
	}
}

// wordEnd returns where the word starting at i ends, and records the opaque
// spans on the way. A span is never cut, so the word runs on over any
// whitespace inside one.
func (t *text) wordEnd(i int) int {
	for i < len(t.src) && !isSpace(t.src[i]) {
		if end, ok := spanEnd(t.src, i); ok {
			t.opaque = append(t.opaque, span{i, end})
			i = end
		} else {
			i++
		}
	}
	return i
}

// hardBreak reports whether word i, at the end of a line, is the + of a hard
// line break, which Asciidoctor reads only after a space.
func (t *text) hardBreak(i int) bool {
	start := t.words[i].start
	return string(t.word(i)) == "+" && start > 0 && t.src[start-1] == ' '
}

// Joined onto the line above, a + would get the space in front that makes it
// a hard line break.
func (t *text) plusAloneOnLine(i int) bool {
	return string(t.word(i)) == "+" && t.startsLine(i) && t.endsLine(i)
}

// dashBesideIndent reports whether a -- stands on either side of the line end
// in gap, and the next line is indented. Asciidoctor makes an em dash of a --
// only next to a space or a line end, and eats one on each side. Joined, the
// indent would stay where the line end went, or the space of the join would
// make a dash of a -- that a tab kept plain.
func (t *text) dashBesideIndent(i int, gap []byte) bool {
	dash := string(t.word(i)) == "--" || string(t.word(i+1)) == "--"
	return dash && gap[len(gap)-1] != '\n'
}

// endsSentence reports whether a sentence ends after word i.
func (t *text) endsSentence(i int) bool {
	body := t.markBody(t.words[i])
	if len(body) == 0 || !startsSentence(t.word(i+1)) {
		return false
	}
	switch body[len(body)-1] {
	case '!', '?':
		return true
	case '.':
		return fullStop(body[:len(body)-1])
	default:
		return false
	}
}

// keepsLineEnd reports whether the line end after word i stays. Within a line
// only an uppercase letter after the mark tells a sentence end, but a sentence
// may start with a lowercase word, code or a macro, and end in a number or an
// abbreviation. Where the line already ends in a period, a ! or ?, or a colon,
// the break stays.
func (t *text) keepsLineEnd(i int) bool {
	body := t.markBody(t.words[i])
	return len(body) > 0 && strings.IndexByte(".!?:", body[len(body)-1]) >= 0
}

// markBody returns w without the closing quotes, brackets and markup at its
// end, so that its last byte is the mark that may end a sentence. It returns
// nothing where that byte lies in an opaque span: a mark there ends no
// sentence, so neither does the period that ends the text of a footnote or of
// a backtick span.
func (t *text) markBody(w span) []byte {
	body := bytes.TrimRight(t.src[w.start:w.end], closers)
	if len(body) == 0 || t.inOpaque(w.start+len(body)-1) {
		return nil
	}
	return body
}

func (t *text) inOpaque(i int) bool {
	for _, s := range t.opaque {
		if s.start <= i && i < s.end {
			return true
		}
	}
	return false
}

// startsSentence reports whether word starts with an uppercase letter, past
// any opening quotes, brackets and markup.
func startsSentence(word []byte) bool {
	r, _ := utf8.DecodeRune(bytes.TrimLeft(word, openers))
	return unicode.IsUpper(r)
}

// fullStop reports whether a period after before ends a sentence, rather than
// an ellipsis, an ordinal, an initial or an abbreviation.
func fullStop(before []byte) bool {
	r, _ := utf8.DecodeLastRune(before)
	if r == '.' || unicode.IsDigit(r) {
		return false
	}
	word := before[len(bytes.TrimRightFunc(before, unicode.IsLetter)):]
	return utf8.RuneCount(word) != 1 && !abbreviations[strings.ToLower(string(word))]
}

// German quotes close with “ and ‘, and guillemets point either way, «…» in
// French and »…« in German, so the two sets share them.
const (
	closers = ")]\"'”’“‘»«*_#"
	openers = "([\"'“‘„«»‚*_#`"
)

// abbreviations end in a period that ends no sentence. Only the letters before
// the final period count, so e.g. and z. B. are caught as initials.
var abbreviations = map[string]bool{
	// English
	"approx": true, "cf": true, "ch": true, "dr": true, "eq": true,
	"etc": true, "fig": true, "figs": true, "jr": true, "mr": true,
	"mrs": true, "ms": true, "no": true, "nos": true, "prof": true,
	"sec": true, "sr": true, "st": true, "vol": true, "vs": true,
	// German
	"abb": true, "abs": true, "bzgl": true, "bzw": true, "bspw": true,
	"ca": true, "evtl": true, "exkl": true, "fr": true, "ggf": true,
	"hr": true, "inkl": true, "kap": true, "nr": true, "sog": true,
	"usw": true, "vgl": true, "zzgl": true,
}

// A pair is an opaque span that opens and closes on fixed text.
type pair struct{ opener, closer string }

// pairs are tried in order, so a longer opener goes before a shorter one it
// starts with.
var pairs = []pair{
	{"+++", "+++"},
	{"++", "++"},
	{"``", "``"},
	{"<<", ">>"},
	{"((", "))"},
	{"[[", "]]"},
}

// escapable holds the chars whose opener a backslash in front of it cancels.
const escapable = "`+[<("

// spanEnd returns where the opaque span opening at i ends, if one opens there.
func spanEnd(src []byte, i int) (int, bool) {
	rest := src[i:]
	if rest[0] == '\\' && len(rest) > 1 && strings.IndexByte(escapable, rest[1]) >= 0 {
		return i + 2, true
	}
	for _, p := range pairs {
		if bytes.HasPrefix(rest, []byte(p.opener)) {
			return closeAt(src, i+len(p.opener), p.closer)
		}
	}
	for _, name := range spacedMacros {
		if bytes.HasPrefix(rest, []byte(name)) {
			return spacedMacro(src, i+len(name))
		}
	}
	for _, name := range spacedReferences {
		if bytes.HasPrefix(rest, []byte(name)) {
			return spacedReference(src, i+len(name))
		}
	}
	switch {
	case rest[0] == '+' || rest[0] == '`':
		return constrained(src, i)
	case rest[0] == '[' && i > 0 && !isSpace(src[i-1]):
		return bracket(src, i)
	default:
		return 0, false
	}
}

// closeAt returns the end of the first closer from i on.
func closeAt(src []byte, i int, closer string) (int, bool) {
	n := bytes.Index(src[i:], []byte(closer))
	if n < 0 {
		return 0, false
	}
	return i + n + len(closer), true
}

// constrained returns the end of a single + or backtick span at i. As in
// Asciidoctor, the marks stand at the edges of words and hug the text between
// them, which keeps a hard line break, a + between words and the + of x+y out.
func constrained(src []byte, i int) (int, bool) {
	mark := src[i]
	before, _ := utf8.DecodeLastRune(src[:i])
	if isWordChar(before) || i+1 >= len(src) || isSpace(src[i+1]) {
		return 0, false
	}
	for j := i + 2; j < len(src); j++ {
		after, _ := utf8.DecodeRune(src[j+1:])
		if src[j] == mark && !isSpace(src[j-1]) && !isWordChar(after) {
			return j + 1, true
		}
	}
	return 0, false
}

// spacedMacros are the inline macros whose target may hold spaces, so the
// target runs on to its attribute list and is opaque like it.
var spacedMacros = []string{"image:", "icon:", "xref:", "menu:"}

// spacedMacro returns the end of such a macro whose target starts at i. A
// target never starts with whitespace, which keeps a name in prose out.
func spacedMacro(src []byte, i int) (int, bool) {
	open := bytes.IndexByte(src[i:], '[')
	if open < 1 || isSpace(src[i]) {
		return 0, false
	}
	return bracket(src, i+open)
}

// spacedReferences open the attribute references that may hold spaces, as
// Asciidoctor's AttributeReferenceRx reads them.
var spacedReferences = []string{"{set:", "{counter:", "{counter2:"}

// spacedReference returns the end of such a reference whose text after the
// colon starts at i. That text holds at least one char, so a } right after
// the colon belongs to it.
func spacedReference(src []byte, i int) (int, bool) {
	if i == len(src) {
		return 0, false
	}
	return closeAt(src, i+1, "}")
}

// bracket returns the end of the attribute list a macro opens at i, counting
// the brackets nested in it.
func bracket(src []byte, i int) (int, bool) {
	depth := 0
	for j := i; j < len(src); j++ {
		switch src[j] {
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return j + 1, true
			}
		}
	}
	return 0, false
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' }

func isWordChar(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }
