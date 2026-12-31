package operations

import (
	"regexp"
	"slices"
	"testing"
)

func TestKeepGatewayClosed(t *testing.T) {
	if kept, placeholder := KeepGatewayClosed([]string{"sk-a"}); placeholder != "" || !slices.Equal(kept, []string{"sk-a"}) {
		t.Errorf("a list with a key changed: %v %q", kept, placeholder)
	}
	for _, empty := range [][]string{nil, {}, {"", "  "}} {
		kept, placeholder := KeepGatewayClosed(empty)
		if len(kept) != 1 || kept[0] != placeholder || !regexp.MustCompile(`^sk-cpa-closed-[0-9a-f]{32}$`).MatchString(placeholder) {
			t.Errorf("%q gave %v", empty, kept)
		}
	}
}
