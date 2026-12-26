package strategies

import (
	"testing"

	"github.com/provasign/fuse/internal/core"
)

func TestSymbolsToMap(t *testing.T) {
	syms := []core.SymbolData{
		{QualifiedName: "A"}, {QualifiedName: "B"}, {QualifiedName: "A"},
	}
	m := SymbolsToMap(syms)
	if len(m) != 2 {
		t.Errorf("got %d, want 2", len(m))
	}
	if _, ok := m["A"]; !ok {
		t.Error("missing A")
	}
}

func TestGroupOrder(t *testing.T) {
	cases := []struct {
		g    string
		want int
	}{
		{"stdlib", 0},
		{"external", 1},
		{"relative", 2},
		{"other", 3},
	}
	for _, c := range cases {
		if got := groupOrder(c.g); got != c.want {
			t.Errorf("%s got %d want %d", c.g, got, c.want)
		}
	}
}
