package strategies

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/provasign/fuse/internal/core"
)

// A clean merge of a config file is the authors' text. Written out again
// from its data it had lost comments, order, documents and digits.
func TestConfigMergeKeepsTheText(t *testing.T) {
	for name, c := range map[string]struct {
		lang                     core.LanguageKey
		base, ours, theirs, want string // want "" for a conflict
	}{
		"yaml, neighbouring lines": {core.LangYAML,
			"# why\non: push\njobs:\n  b: 1 # one\n  a: 1\n", "# why\non: push\njobs:\n  b: 2 # one\n  a: 1\n", "# why\non: push\njobs:\n  b: 1 # one\n  a: 2\n",
			"# why\non: push\njobs:\n  b: 2 # one\n  a: 2\n"},
		"yaml, every document": {core.LangYAML,
			"kind: A\nn: 1\nm: 1\n---\nkind: B\n", "kind: A\nn: 2\nm: 1\n---\nkind: B\n", "kind: A\nn: 1\nm: 2\n---\nkind: B\n",
			"kind: A\nn: 2\nm: 2\n---\nkind: B\n"},
		"yaml, both add at the end":     {core.LangYAML, "a: 1 # one\n", "a: 1 # one\nb: 2 # two\n", "a: 1 # one\nc: 3 # three\n", "a: 1 # one\nb: 2 # two\nc: 3 # three\n"},
		"yaml, deleted and changed":     {core.LangYAML, "a: 1\ngate:\n  run: v1\n", "a: 2\n", "a: 1\ngate:\n  run: v2\n", ""},
		"yaml, changed and deleted":     {core.LangYAML, "a: 1\ngate:\n  run: v1\n", "a: 1\ngate:\n  run: v2\n", "a: 2\n", ""},
		"yaml, one value twice":         {core.LangYAML, "a: 1\n", "a: 2 # why\n", "a: 3\n", ""},
		"yaml, the tag is the change":   {core.LangYAML, "a: x\n", "a: !Ref x\n", "a: !Sub x\n", ""},
		"yaml, both add to a list":      {core.LangYAML, "l: [a]\n", "l: [a, b]\n", "l: [a, c]\n", ""},
		"yaml, steps moved and changed": {core.LangYAML, "- {n: a, v: 1}\n- {n: b, v: 1}\n", "- {n: b, v: 1}\n- {n: a, v: 1}\n", "- {n: a, v: 2}\n- {n: b, v: 1}\n", ""},
		"json, order, digits and signs": {core.LangJSON,
			"{\n  \"z\": \"a?b&c\",\n  \"id\": 12345678901234567890,\n  \"deps\": {\n    \"b\": \"1\",\n    \"a\": \"1\"\n  }\n}\n",
			"{\n  \"z\": \"a?b&c\",\n  \"id\": 12345678901234567890,\n  \"deps\": {\n    \"b\": \"2\",\n    \"a\": \"1\"\n  }\n}\n",
			"{\n  \"z\": \"a?b&c\",\n  \"id\": 12345678901234567890,\n  \"deps\": {\n    \"b\": \"1\",\n    \"a\": \"2\"\n  }\n}\n",
			"{\n  \"z\": \"a?b&c\",\n  \"id\": 12345678901234567890,\n  \"deps\": {\n    \"b\": \"2\",\n    \"a\": \"2\"\n  }\n}\n"},
		"json, both add at the end": {core.LangJSON,
			"{\n  \"files\": [\"dist\"],\n  \"deps\": {\n    \"a\": \"1\"\n  }\n}\n",
			"{\n  \"files\": [\"dist\"],\n  \"deps\": {\n    \"a\": \"1\",\n    \"b\": \"1\"\n  }\n}\n",
			"{\n  \"files\": [\"dist\"],\n  \"deps\": {\n    \"a\": \"1\",\n    \"c\": \"1\"\n  }\n}\n",
			"{\n  \"files\": [\"dist\"],\n  \"deps\": {\n    \"a\": \"1\",\n    \"c\": \"1\",\n    \"b\": \"1\"\n  }\n}\n"},
		"json, tabs, no last line end": {core.LangJSON,
			"{\n\t\"a\": 1\n}", "{\n\t\"a\": 1,\n\t\"b\": 2\n}", "{\n\t\"a\": 1,\n\t\"c\": {\n\t\t\"d\": 3\n\t}\n}", "{\n\t\"a\": 1,\n\t\"c\": {\n\t\t\"d\": 3\n\t},\n\t\"b\": 2\n}"},
		"json, laid out by hand":    {core.LangJSON, "{\n  \"a\":   1\n}\n", "{\n  \"a\":   1,\n  \"b\": 2\n}\n", "{\n  \"a\":   1,\n  \"c\": 3\n}\n", "{\n  \"a\":   1,\n  \"c\": 3,\n  \"b\": 2\n}\n?"},
		"json, deleted and changed": {core.LangJSON, `{"a":1,"b":2}`, `{"a":1}`, `{"a":1,"b":99}`, ""},
		"json, changed and deleted": {core.LangJSON, `{"a":1,"b":2}`, `{"a":1,"b":99}`, `{"a":1}`, ""},
		"json, one name twice":      {core.LangJSON, `{"a":1}`, `{"a":1,"a":2}`, `{"a":1,"b":2}`, ""},
		"json with comments":        {core.LangJSON, "{\n  // c\n  \"a\": 1\n}\n", "{\n  // c\n  \"a\": 2\n}\n", "{\n  // c\n  \"a\": 3\n}\n", ""},
		"toml, neighbouring lines": {core.LangTOML,
			"# c\n[s]\nport = 1 # p\nlog = 1\n", "# c\n[s]\nport = 2 # p\nlog = 1\n", "# c\n[s]\nport = 1 # p\nlog = 2\n", "# c\n[s]\nport = 2 # p\nlog = 2\n"},
		"toml, deleted and changed": {core.LangTOML, "a = 1\nb = 1\n", "a = 1\n", "a = 1\nb = 2\n", ""},
	} {
		r := ConfigMerge(c.lang, c.base, c.ours, c.theirs)
		if strings.HasSuffix(c.want, "?") { // clean and this, or a conflict
			c.want = strings.TrimSuffix(c.want, "?")
			if r.HasConflict {
				c.want = ""
			}
		}
		switch {
		case c.want == "" && (!r.HasConflict || !strings.Contains(r.Merged, "<<<<<<<")):
			t.Errorf("%s: want a conflict with git's markers, got\n%s", name, r.Merged)
		case c.want != "" && (r.HasConflict || r.Merged != c.want):
			t.Errorf("%s: got (conflict %v)\n%s\nwant\n%s", name, r.HasConflict, r.Merged, c.want)
		}
	}
}

// Whatever two changes are: a clean merge has every change of both sides
// and nothing else, and one that is not possible is a conflict.
func TestConfigMergeOfAnyChanges(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	clean, conflicts := 0, 0
	for i := 0; i < 600; i++ {
		base := map[string]int{}
		var order []string
		for k := 0; k < 2+rnd.Intn(5); k++ {
			name := string(rune('a' + k))
			base[name], order = 1, append(order, name)
		}
		change := func(tag int) (map[string]int, []string) {
			side, names := map[string]int{}, []string{}
			for _, k := range order {
				switch rnd.Intn(6) {
				case 0: // deleted
				case 1:
					side[k], names = tag, append(names, k)
				default:
					side[k], names = base[k], append(names, k)
				}
				if rnd.Intn(8) == 0 {
					n := fmt.Sprintf("%s%d", k, tag+rnd.Intn(2)*(9-tag)) // now and then one both add
					side[n], names = tag, append(names, n)
				}
			}
			return side, names
		}
		ours, on := change(2)
		theirs, tn := change(3)
		want, agree := map[string]int{}, true
		for _, side := range []map[string]int{base, ours, theirs} {
			for k := range side {
				b, hasB := base[k]
				o, hasO := ours[k]
				h, hasT := theirs[k]
				switch {
				case hasO == hasT && o == h, hasB == hasT && b == h:
					if hasO {
						want[k] = o
					}
				case hasB == hasO && b == o:
					if hasT {
						want[k] = h
					}
				default:
					agree = false
				}
			}
		}
		for _, lang := range []core.LanguageKey{core.LangJSON, core.LangYAML} {
			r := ConfigMerge(lang, configText(lang, base, order), configText(lang, ours, on), configText(lang, theirs, tn))
			if r.HasConflict {
				conflicts++
				continue
			}
			clean++
			if !agree {
				t.Fatalf("%v: a clean merge of changes that disagree\nbase %v\nours %v\ntheirs %v\n%s", lang, base, ours, theirs, r.Merged)
			}
			got, ok := parseConfig(lang, r.Merged)
			exp, _ := parseConfig(lang, configText(lang, want, sortedNames(want)))
			if !ok || !equalNodes(got, exp) {
				t.Fatalf("%v: base %v\nours %v\ntheirs %v\ngot\n%s", lang, base, ours, theirs, r.Merged)
			}
		}
	}
	if clean < 200 || conflicts < 200 {
		t.Errorf("%d clean, %d conflicts: the changes tried are one-sided", clean, conflicts)
	}
}

func sortedNames(m map[string]int) []string {
	var out []string
	for c := 'a'; c <= 'z'; c++ {
		for k := range m {
			if strings.HasPrefix(k, string(c)) {
				out = append(out, k)
			}
		}
	}
	return out
}

func configText(lang core.LanguageKey, m map[string]int, names []string) string {
	var lines []string
	for _, k := range names {
		if lang == core.LangJSON {
			lines = append(lines, fmt.Sprintf("  %q: %d", k, m[k]))
		} else {
			lines = append(lines, fmt.Sprintf("%s: %d", k, m[k]))
		}
	}
	if lang == core.LangJSON {
		if len(lines) == 0 {
			return "{}\n"
		}
		return "{\n" + strings.Join(lines, ",\n") + "\n}\n"
	}
	return strings.Join(lines, "\n") + "\n"
}
