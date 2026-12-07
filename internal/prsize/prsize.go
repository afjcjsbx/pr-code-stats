// Package prsize classifies a pull request by how many lines it changes and maps the class
// to the GitHub label the action applies.
package prsize

// Size is one size class. MaxLines is the inclusive upper bound of changed lines (additions
// plus removals); zero means the class is open-ended.
type Size struct {
	Label       string
	Color       string // hex RGB without '#', as the GitHub API expects
	Description string
	MaxLines    int
}

// sizes are ordered from the smallest to the largest class.
var sizes = []Size{
	{"size/micro", "0e8a16", "1-10 changed lines", 10},
	{"size/small", "5eb95e", "11-200 changed lines", 200},
	{"size/medium", "fbca04", "201-600 changed lines", 600},
	{"size/large", "f28c28", "601-1000 changed lines", 1000},
	{"size/huge", "b60205", "More than 1000 changed lines", 0},
}

// Classify returns the size class for changedLines (additions plus removals). A PR that
// changes no lines, for example one that only changes binary files, is micro.
func Classify(changedLines int) Size {
	for _, s := range sizes {
		if s.MaxLines == 0 || changedLines <= s.MaxLines {
			return s
		}
	}
	return sizes[len(sizes)-1] // unreachable: the last class is open-ended
}

// Labels returns every label name managed by this package. Callers use it to remove a stale
// size label when a PR moves to another class, without touching labels they do not own.
func Labels() []string {
	out := make([]string, len(sizes))
	for i, s := range sizes {
		out[i] = s.Label
	}
	return out
}
