package config

import (
	"os"
	"testing"
)

func TestChangeTags(t *testing.T) {
	suggested := func(path string) error { return RenameSuggestedTag(path, "env::LIVE", "ENV::prod") }
	production := func(path string) error { return AddProductionTag(path, "ENV::live") }
	const comment = "# Hosts with one of these tags need an extra yes among several.\n"
	for _, c := range []struct {
		name, text, want string
		change           func(string) error
	}{
		{"one line", "suggested_tags: [\"ENV::live\", web] # mine\ntheme: cards\n", "suggested_tags: [\"ENV::prod\", \"web\"] # mine\ntheme: cards\n", suggested},
		{"lines", "suggested_tags:\n  # first\n  - ENV::live # the real one\n  - web\n", "suggested_tags:\n  # first\n  - ENV::prod # the real one\n  - web\n", suggested},
		{"both there", "suggested_tags: [ENV::live, ENV::prod]\n", "suggested_tags: [\"ENV::prod\"]\n", suggested},
		{"both there in lines", "suggested_tags:\n  - ENV::live\n  - ENV::prod\n", "suggested_tags:\n  - ENV::prod\n", suggested},
		{"another one", "suggested_tags: [web]\n", "suggested_tags: [web]\n", suggested},
		{"not set", "theme: cards\n", "theme: cards\n", suggested},
		{"the default stays", "theme: cards", "theme: cards\n" + comment + "production_tags: [\"ENV::prod\", \"ENV::live\"]\n", production},
		{"production in one line", "production_tags: ['a] b']\n", "", production}, // better not touched than wrong
		{"production in lines", "production_tags:\n  - critical\ntheme: cards\n", "production_tags:\n  - critical\n  - ENV::live\ntheme: cards\n", production},
		{"over several lines", "production_tags: [critical,\n  other]\n", "", production},
		{"broken", "theme: [\n", "", production},
	} {
		path := file(t, c.text)
		err := c.change(path)
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Fatal(readErr)
		}
		want := c.want
		if want == "" {
			want = c.text
		}
		if (err != nil) != (c.want == "") || string(data) != want {
			t.Errorf("%s: %v\n%s\nwant\n%s", c.name, err, data, want)
		}
	}
}
