package textlimit

import "testing"

func TestPrefixPreservesWebPreviewBytes(t *testing.T) {
	for _, test := range []struct {
		text  string
		limit int
		want  string
	}{
		{"a界b", 0, ""},
		{"a界b", 3, "a"},
		{"a界b", 4, "a界"},
		{"a界b", 5, "a界b"},
		{"a\xff", 2, "a\xff"},
		{"a\xffb", 2, "a"},
	} {
		if got := Prefix(test.text, test.limit); got != test.want {
			t.Errorf("Prefix(%q, %d) = %q, want %q", test.text, test.limit, got, test.want)
		}
	}
}
