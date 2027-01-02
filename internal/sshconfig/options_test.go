package sshconfig

import (
	"slices"
	"testing"
)

// ssh itself says which options it has and which values they take.
func TestKnows(t *testing.T) {
	r := Resolver{}
	if !r.Knows(t.Context(), "Compression", "no") || r.Knows(t.Context(), "NoSuchOption", "no") {
		t.Error("ssh has Compression, and no NoSuchOption")
	}
	for _, c := range Choices {
		if !r.Knows(t.Context(), c.Name, c.Values[0]) {
			continue // an older ssh, or not the one of Apple
		}
		for _, v := range c.Values {
			if !r.Knows(t.Context(), c.Name, v) {
				t.Errorf("ssh refuses %s %s", c.Name, v)
			}
		}
		if !c.Other && r.Knows(t.Context(), c.Name, "1h") {
			t.Errorf("%s takes other values, too", c.Name)
		}
	}
	if names := ChoiceNames(); !slices.Contains(names, UseKeychain) || len(names) != len(Choices) {
		t.Error(names)
	}
}
