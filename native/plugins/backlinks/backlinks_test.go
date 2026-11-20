package backlinks

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFormatPreviewSnippet(t *testing.T) {
	if got := formatPreviewSnippet("   \n\t ", 5, 100); got != "" {
		t.Fatalf("blank text = %q, want empty", got)
	}
	short := "line 1\nline 2"
	if got := formatPreviewSnippet(short, 5, 100); got != short {
		t.Fatalf("short text = %q, want %q", got, short)
	}
	many := strings.Repeat("row\n", 15)
	got := formatPreviewSnippet(many, 4, 200)
	if !strings.HasSuffix(got, "…") || strings.Count(got, "\n") != 3 {
		t.Fatalf("line-clamped snippet = %q", got)
	}
	long := strings.Repeat("a", 120)
	got = formatPreviewSnippet(long, 10, 20)
	if len([]rune(got)) != 21 || !strings.HasSuffix(got, "…") {
		t.Fatalf("char-clamped snippet = %q", got)
	}
}

// TestMentionWindowCentresTheMatch checks that a mention on a long line is
// shown with its link in view, the text balanced on both sides, and that a
// short line and a mention near an end keep their text without cutting a
// character in half.
func TestMentionWindowCentresTheMatch(t *testing.T) {
	const width = 28
	// A line where the match sits in the middle of a long run of text.
	line := strings.Repeat("lead ", 10) + "[[the note]]" + strings.Repeat(" tail", 10)
	from := strings.Index(line, "[[the note]]")
	to := from + len("[[the note]]")
	start, end := mentionWindowOf(line, from, to, width)
	shown := []rune(line[start:end])
	if len(shown) != width {
		t.Fatalf("window = %q (%d runes), want %d", string(shown), len(shown), width)
	}
	if !strings.Contains(line[start:end], "[[the note]]") {
		t.Fatalf("window = %q, want the match inside it", line[start:end])
	}
	// Centred: as much text before the match as after it, give or take the
	// odd rune the width cannot split.
	before, after := from-start, end-to
	if before-after > 1 || after-before > 1 || before == 0 || after == 0 {
		t.Fatalf("window has %d runes before and %d after the match, want them balanced", before, after)
	}

	// A line no longer than the window comes back whole.
	short := "see [[a]] too"
	if start, end := mentionWindowOf(short, 4, 9, width); start != 0 || end != len(short) {
		t.Fatalf("short window = %q, want the whole line", short[start:end])
	}

	// A match at the line's start pins the window to the start, so there is
	// no ellipsis to lead with; one at the end does the same at the end.
	head := "[[head]]" + strings.Repeat(" x", 40)
	if start, end := mentionWindowOf(head, 0, len("[[head]]"), width); start != 0 || end-start == 0 {
		t.Fatalf("head window starts at %d, want the line's start", start)
	}
	tail := "[[tail]]"
	text := strings.Repeat("y ", 40) + tail
	from = len(text) - len(tail)
	if start, end := mentionWindowOf(text, from, len(text), width); end != len(text) || start >= from {
		t.Fatalf("tail window = %d..%d of %d, want it to end at the line's end and hold the match", start, end, len(text))
	}

	// Col counts bytes: a multibyte match is windowed on rune boundaries.
	multi := strings.Repeat("é", 60) + "[[x]]" + strings.Repeat("é", 60)
	from = strings.Index(multi, "[[x]]")
	start, end = mentionWindowOf(multi, from, from+len("[[x]]"), width)
	if !utf8.ValidString(multi[start:end]) {
		t.Fatalf("window %d..%d splits a rune of %q", start, end, multi)
	}
	if !strings.Contains(multi[start:end], "[[x]]") {
		t.Fatalf("multibyte window = %q, want the match inside it", multi[start:end])
	}
}
