package strategies

import (
	"github.com/provasign/fuse/internal/core"
)

// ConfigMergeResult is the output of a config (JSON/YAML/TOML) merge.
type ConfigMergeResult struct {
	Merged      string
	HasConflict bool
	Confidence  float64
}

// maxFineLines bounds the line-by-line merge, whose table has a cell for
// every pair of lines: a lock file has tens of thousands.
const maxFineLines = 4000

// ConfigMerge merges two changes of a JSON, YAML or TOML file that git's own
// merge finds in conflict, often only because they are on neighbouring
// lines.
//
// The three versions are parsed and merged as data, which says what the
// result must be and whether the two changes disagree. The result itself is
// always the authors' text, never the data written out again: that lost
// comments, order, every YAML document but the first, and the digits of a
// large number. So it is one of
//
//  1. the line-by-line merge, or the lines of both where they conflict (two
//     settings added at one place), when that parses to exactly that data;
//  2. for JSON, the text of ours with the members of theirs put in, when
//     what is around them is laid out in the usual way;
//  3. a conflict, with git's markers: when the changes disagree, when one
//     side deleted what the other changed, when a version does not parse, or
//     when neither text can be had.
func ConfigMerge(lang core.LanguageKey, base, ours, theirs string) ConfigMergeResult {
	git := GitLineMerge(base, ours, theirs)
	if !git.HasConflict {
		return ConfigMergeResult(git)
	}
	conflict := ConfigMergeResult{Merged: git.Merged, HasConflict: true}

	b, okB := parseConfig(lang, base)
	o, okO := parseConfig(lang, ours)
	t, okT := parseConfig(lang, theirs)
	if !okB || !okO || !okT {
		return conflict
	}
	want, ok := mergeNodes(b, o, t)
	if !ok {
		return conflict
	}
	right := func(text string) bool {
		got, ok := parseConfig(lang, text)
		return ok && equalNodes(got, want)
	}
	if max(lineCount(base), lineCount(ours), lineCount(theirs)) <= maxFineLines {
		if fine := LineMerge(base, ours, theirs); !fine.HasConflict && right(fine.Merged) {
			return ConfigMergeResult{Merged: fine.Merged, Confidence: 0.9}
		}
	}
	if both, ok := gitMergeFile(base, ours, theirs, "--union"); ok && right(both.Merged) {
		return ConfigMergeResult{Merged: both.Merged, Confidence: 0.9}
	}
	if lang == core.LangJSON {
		if text, ok := renderJSON(want, o, ours); ok && right(text) {
			return ConfigMergeResult{Merged: text, Confidence: 0.9}
		}
	}
	return conflict
}

func lineCount(s string) int {
	n := 1
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			n++
		}
	}
	return n
}
