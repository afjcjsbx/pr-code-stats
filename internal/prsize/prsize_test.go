package prsize

import (
	"regexp"
	"testing"
)

func TestClassifyThresholds(t *testing.T) {
	cases := []struct {
		lines int
		want  string
	}{
		{0, "size/micro"}, // binary-only PR: no counted lines
		{1, "size/micro"},
		{10, "size/micro"},
		{11, "size/small"},
		{200, "size/small"},
		{201, "size/medium"},
		{600, "size/medium"},
		{601, "size/large"},
		{1000, "size/large"},
		{1001, "size/huge"},
		{1_000_000, "size/huge"},
	}
	for _, tc := range cases {
		if got := Classify(tc.lines).Label; got != tc.want {
			t.Errorf("Classify(%d) = %q, want %q", tc.lines, got, tc.want)
		}
	}
}

func TestSizesHaveValidMetadata(t *testing.T) {
	hex := regexp.MustCompile(`^[0-9a-f]{6}$`)
	seen := map[string]bool{}
	for _, s := range sizes {
		if seen[s.Label] {
			t.Errorf("duplicate label %q", s.Label)
		}
		seen[s.Label] = true
		if !hex.MatchString(s.Color) {
			t.Errorf("%s color %q is not six lowercase hex digits", s.Label, s.Color)
		}
		if s.Description == "" {
			t.Errorf("%s has no description", s.Label)
		}
	}
	if got, want := len(Labels()), len(sizes); got != want {
		t.Errorf("Labels() has %d entries, want %d", got, want)
	}
}

// Labels must be a copy: a caller cannot change the package's size table.
func TestLabelsIsACopy(t *testing.T) {
	got := Labels()
	got[0] = "mutated"
	if Labels()[0] != "size/micro" {
		t.Error("Labels() exposes the internal slice")
	}
}
