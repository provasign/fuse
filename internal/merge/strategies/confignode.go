package strategies

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"gopkg.in/yaml.v3"

	"github.com/provasign/fuse/internal/core"
)

// node is a value of a config file with nothing about it lost that means
// something: a number has its digits, a YAML value its tag and anchor.
type node struct {
	kind  nodeKind
	value string // of a scalar, with its type
	mark  string // YAML: tag and anchor of a mapping or a sequence
	keys  []string
	kids  map[string]*node
	list  []*node
	// raw is the text of a JSON value, "" when it is made of both sides.
	raw string
}

type nodeKind int

const (
	scalarNode nodeKind = iota
	mapNode
	listNode
)

// documents marks the list of a YAML file's documents.
const documents = "documents"

func parseConfig(lang core.LanguageKey, text string) (*node, bool) {
	switch lang {
	case core.LangJSON:
		return parseJSON(text)
	case core.LangYAML:
		return parseYAML(text)
	case core.LangTOML:
		var v map[string]any
		if err := toml.Unmarshal([]byte(text), &v); err != nil {
			return nil, false
		}
		return plainNode(v), true
	}
	return nil, false
}

// parseYAML reads every document of a file, as a list.
func parseYAML(text string) (*node, bool) {
	docs := &node{kind: listNode, mark: documents}
	dec := yaml.NewDecoder(strings.NewReader(text))
	for {
		var doc yaml.Node
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			return docs, true
		}
		if err != nil {
			return nil, false
		}
		n, ok := yamlNode(&doc)
		if !ok {
			return nil, false
		}
		docs.list = append(docs.list, n)
	}
}

func yamlNode(y *yaml.Node) (*node, bool) {
	mark := y.ShortTag()
	if y.Anchor != "" {
		mark += " &" + y.Anchor
	}
	switch y.Kind {
	case yaml.DocumentNode:
		if len(y.Content) != 1 {
			return nil, false
		}
		return yamlNode(y.Content[0])
	case yaml.AliasNode:
		return &node{value: "*" + y.Value}, true
	case yaml.ScalarNode:
		return &node{value: mark + " " + y.Value}, true
	case yaml.SequenceNode:
		n := &node{kind: listNode, mark: mark}
		for _, c := range y.Content {
			k, ok := yamlNode(c)
			if !ok {
				return nil, false
			}
			n.list = append(n.list, k)
		}
		return n, true
	case yaml.MappingNode:
		n := &node{kind: mapNode, mark: mark, kids: map[string]*node{}}
		for i := 0; i+1 < len(y.Content); i += 2 {
			key := y.Content[i]
			v, ok := yamlNode(y.Content[i+1])
			if !ok || key.Kind != yaml.ScalarNode || !n.add(key.ShortTag()+" "+key.Value, v) {
				return nil, false
			}
		}
		return n, true
	}
	return nil, false
}

// add puts a member in a mapping. false when it has one of that name.
func (n *node) add(key string, v *node) bool {
	if _, twice := n.kids[key]; twice {
		return false
	}
	n.keys = append(n.keys, key)
	n.kids[key] = v
	return true
}

// plainNode is a decoded TOML value.
func plainNode(v any) *node {
	switch v := v.(type) {
	case map[string]any:
		n := &node{kind: mapNode, kids: map[string]*node{}}
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			n.add(k, plainNode(v[k]))
		}
		return n
	case []any:
		n := &node{kind: listNode}
		for _, x := range v {
			n.list = append(n.list, plainNode(x))
		}
		return n
	}
	return &node{value: fmt.Sprintf("%T %v", v, v)}
}

func equalNodes(a, b *node) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.kind != b.kind || a.value != b.value || a.mark != b.mark || len(a.keys) != len(b.keys) || len(a.list) != len(b.list) {
		return false
	}
	for k, v := range a.kids {
		if w, ok := b.kids[k]; !ok || !equalNodes(v, w) {
			return false
		}
	}
	for i := range a.list {
		if !equalNodes(a.list[i], b.list[i]) {
			return false
		}
	}
	return true
}

// mergeNodes merges two changes of a value; nil is a value that is not
// there. false when they disagree, which they also do when one deleted what
// the other changed.
func mergeNodes(base, ours, theirs *node) (*node, bool) {
	switch {
	case equalNodes(ours, theirs), equalNodes(base, theirs):
		return ours, true
	case equalNodes(base, ours):
		return theirs, true
	case ours == nil || theirs == nil || ours.kind != theirs.kind || ours.mark != theirs.mark:
		return nil, false
	case ours.kind == listNode:
		return mergeDocuments(base, ours, theirs)
	case ours.kind != mapNode:
		return nil, false
	}
	if base != nil && base.kind != mapNode {
		return nil, false
	}
	out := &node{kind: mapNode, mark: ours.mark, kids: map[string]*node{}}
	was := func(k string) *node {
		if base == nil {
			return nil
		}
		return base.kids[k]
	}
	for _, k := range mergedKeys(ours.keys, theirs.keys) {
		v, ok := mergeNodes(was(k), ours.kids[k], theirs.kids[k])
		if !ok {
			return nil, false
		}
		if v != nil {
			out.add(k, v)
		}
	}
	return out, true
}

// mergeDocuments merges a YAML file's documents one by one, when neither
// side added, removed or moved any. What two changes of any other list are
// together, nobody can say: that is a conflict.
func mergeDocuments(base, ours, theirs *node) (*node, bool) {
	if base == nil || ours.mark != documents || moved(base, ours) || moved(base, theirs) || len(base.list) != len(ours.list) || len(base.list) != len(theirs.list) {
		return nil, false
	}
	out := &node{kind: listNode, mark: ours.mark}
	for i := range base.list {
		v, ok := mergeNodes(base.list[i], ours.list[i], theirs.list[i])
		if !ok || v == nil {
			return nil, false
		}
		out.list = append(out.list, v)
	}
	return out, true
}

// moved reports whether a changed list has a member where base has another.
func moved(base, side *node) bool {
	for i, v := range side.list {
		if i < len(base.list) && equalNodes(v, base.list[i]) {
			continue
		}
		for _, w := range base.list {
			if equalNodes(v, w) {
				return true
			}
		}
	}
	return false
}

// mergedKeys are the keys of ours in their order, with those only theirs
// has where theirs has them: after the same neighbour.
func mergedKeys(ours, theirs []string) []string {
	have := map[string]bool{}
	for _, k := range ours {
		have[k] = true
	}
	out := append([]string(nil), ours...)
	at := func(key string) int {
		for i, k := range out {
			if k == key {
				return i
			}
		}
		return -1
	}
	for i, k := range theirs {
		if have[k] {
			continue
		}
		have[k] = true
		to := 0
		if i > 0 {
			to = at(theirs[i-1]) + 1
		}
		out = append(out[:to], append([]string{k}, out[to:]...)...)
	}
	return out
}

// --- JSON, with its text ------------------------------------------------

func parseJSON(text string) (*node, bool) {
	if !json.Valid([]byte(text)) {
		return nil, false
	}
	p := &jsonReader{s: text}
	p.space()
	n, ok := p.read()
	return n, ok
}

// jsonReader reads JSON known to be valid.
type jsonReader struct {
	s string
	i int
}

func (p *jsonReader) space() {
	for p.i < len(p.s) && strings.IndexByte(" \t\r\n,:", p.s[p.i]) >= 0 {
		p.i++
	}
}

func (p *jsonReader) read() (*node, bool) {
	from := p.i
	var n *node
	switch c := p.s[p.i]; c {
	case '{', '[':
		p.i++
		if n = (&node{kind: listNode}); c == '{' {
			n = &node{kind: mapNode, kids: map[string]*node{}}
		}
		for p.space(); p.s[p.i] != '}' && p.s[p.i] != ']'; p.space() {
			key := ""
			if c == '{' {
				key = p.token()
				p.space()
			}
			v, ok := p.read()
			if !ok || c == '{' && !n.add(key, v) {
				return nil, false
			}
			if c == '[' {
				n.list = append(n.list, v)
			}
		}
		p.i++
	default:
		n = &node{value: p.token()}
	}
	n.raw = p.s[from:p.i]
	return n, true
}

// token is a string or a bare word, as written.
func (p *jsonReader) token() string {
	from := p.i
	if p.s[p.i] == '"' {
		for p.i++; p.s[p.i] != '"'; p.i++ {
			if p.s[p.i] == '\\' {
				p.i++
			}
		}
		p.i++
		return p.s[from:p.i]
	}
	for p.i < len(p.s) && strings.IndexByte(" \t\r\n,:]}", p.s[p.i]) < 0 {
		p.i++
	}
	return p.s[from:p.i]
}

// jsonLayout is how the members of an object are set out.
type jsonLayout struct {
	indent    string // of one level, "" for all on one line
	comma     string // between two on one line
	colon     string
	lineBreak string
}

// renderJSON writes a merged value. What one side has whole is that side's
// own text; only an object with members of both is written anew. false when
// ours is laid out in no usual way, seen by writing the same objects of
// ours: they must come out as they are.
func renderJSON(merged, ours *node, text string) (string, bool) {
	body := strings.TrimSpace(text)
	at := strings.Index(text, body)
	layouts := []jsonLayout{{comma: ", ", colon: ": "}, {comma: ",", colon: ":"}, {comma: ",", colon: ": "}}
	if nl := strings.IndexByte(body, '\n'); nl >= 0 {
		line, brk := body[nl+1:], "\n"
		if nl > 0 && body[nl-1] == '\r' {
			brk = "\r\n"
		}
		if indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]; indent != "" {
			layouts = append(layouts, jsonLayout{indent: indent, colon: ": ", lineBreak: brk})
		}
	}
	again := reopened(ours, merged)
	for _, l := range layouts {
		var same, out bytes.Buffer
		if l.write(&same, again, 0) && same.String() == body && l.write(&out, merged, 0) {
			return text[:at] + out.String() + text[at+len(body):], true
		}
	}
	return "", false
}

// reopened is ours with the objects that merged has members of both sides
// in to be written anew.
func reopened(ours, merged *node) *node {
	if ours == nil || merged == nil || merged.raw != "" || ours.kind != merged.kind {
		return ours
	}
	out := &node{kind: ours.kind, keys: ours.keys, kids: map[string]*node{}}
	for k, v := range ours.kids {
		out.kids[k] = reopened(v, merged.kids[k])
	}
	return out
}

func (l jsonLayout) write(b *bytes.Buffer, n *node, depth int) bool {
	if n.raw != "" {
		b.WriteString(n.raw)
		return true
	}
	if n.kind != mapNode || len(n.keys) == 0 {
		return false
	}
	b.WriteByte('{')
	for i, k := range n.keys {
		switch {
		case l.indent != "":
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(l.lineBreak + strings.Repeat(l.indent, depth+1))
		case i > 0:
			b.WriteString(l.comma)
		}
		b.WriteString(k + l.colon)
		if !l.write(b, n.kids[k], depth+1) {
			return false
		}
	}
	if l.indent != "" {
		b.WriteString(l.lineBreak + strings.Repeat(l.indent, depth))
	}
	b.WriteByte('}')
	return true
}
