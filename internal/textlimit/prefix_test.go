package textlimit

import "testing"

func TestPrefixPreservesUntrimmedBytes(t *testing.T) {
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

func TestValidPrefixValidatesEvenWhenTextFits(t *testing.T) {
	if got := ValidPrefix("a\xffb", 8); got != "a" {
		t.Errorf("ValidPrefix returned %q, want %q", got, "a")
	}
	if got := ValidPrefix("a界b", 3); got != "a" {
		t.Errorf("ValidPrefix returned %q, want %q", got, "a")
	}
}
