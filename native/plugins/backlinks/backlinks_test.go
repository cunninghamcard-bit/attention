package backlinks

import (
	"strings"
	"testing"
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
