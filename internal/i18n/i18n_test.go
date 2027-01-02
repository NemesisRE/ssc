package i18n

import (
	"cmp"
	"encoding/json"
	"testing"
)

func TestCount(t *testing.T) {
	t.Cleanup(func() { SetLanguage("en") })
	count := func(n int) string { return Count(n, "%d host created", "%d hosts created", n) }
	for lang, want := range map[string][3]string{
		"en": {"0 hosts created", "1 host created", "2 hosts created"},
		"de": {"0 Hosts angelegt", "1 Host angelegt", "2 Hosts angelegt"},
	} {
		SetLanguage(lang)
		if got := [3]string{count(0), count(1), count(2)}; got != want {
			t.Errorf("%s: %q", lang, got)
		}
	}
	// A language with more forms.
	var many text
	if err := json.Unmarshal([]byte(`{"one": "%d узел", "few": "%d узла", "many": "%d узлов", "other": "%d узла"}`), &many); err != nil {
		t.Fatal(err)
	}
	current = language{code: "ru", texts: map[string]text{"%d hosts created": many}}
	for n, want := range map[int]string{1: "1 узел", 21: "21 узел", 3: "3 узла", 5: "5 узлов", 11: "11 узлов"} {
		if got := count(n); got != want {
			t.Errorf("ru: %q, want %q", got, want)
		}
	}
}

// TestUntranslated expects English where somebody is not done with a translation yet.
func TestUntranslated(t *testing.T) {
	t.Cleanup(func() { SetLanguage("en") })
	current = language{code: "pl", texts: parse([]byte(`{
		"no answer": "",
		"%d hosts": {"one": "", "few": "%d hosty", "many": "", "other": ""},
		"%d files": {"one": "", "few": "", "many": "", "other": ""}
	}`))}
	for got, want := range map[string]string{
		T("no answer"):                     "no answer",
		Count(3, "%d host", "%d hosts", 3): "3 hosty",
		Count(5, "%d host", "%d hosts", 5): "5 hosts",
		Count(1, "%d file", "%d files", 1): "1 file",
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	if parse([]byte("{")) != nil {
		t.Error("a broken file has no texts")
	}
}

func TestSystem(t *testing.T) {
	t.Cleanup(func() { SetLanguage("en") })
	const message = "Nothing was changed. open /etc/x: permission denied"
	SetLanguage("en")
	if got := System(message); got != message {
		t.Errorf("en: %q", got)
	}
	SetLanguage("de")
	for in, want := range map[string]string{
		message:                                "Nothing was changed. /etc/x: keine Berechtigung",
		"open /nix: no such file or directory": "/nix: Datei oder Ordner gibt es nicht",
		"dial tcp 192.0.2.1:22: connection refused":                      "dial tcp 192.0.2.1:22: Verbindung abgelehnt",
		`open C:\Users\me\x: The system cannot find the file specified.`: `C:\Users\me\x: Datei oder Ordner gibt es nicht`,
		`rename C:\a C:\b: Access is denied.`:                            `C:\a C:\b: keine Berechtigung`,
		"me@host: Permission denied (publickey).":                        "me@host: Permission denied (publickey).",
	} {
		if got := System(in); got != want {
			t.Errorf("%q: got %q", in, got)
		}
	}
	if err := error(Error("no answer")); err.Error() != "keine Antwort" {
		t.Errorf("got %q", err)
	}
}

func TestPseudo(t *testing.T) {
	Pseudo(true)
	defer Pseudo(false)
	if got := Tf("%d of %q", 1, "a") + Count(2, "%d a", "%d b", 2); got != `1 ｏｆ "a"2 ｂ` {
		t.Errorf("got %q", got)
	}
}

func TestMatch(t *testing.T) {
	all := []string{"de", "en", "pt-BR", "ru", "sr", "sr-Latn", "zh", "zh-Hant"}
	for _, c := range []struct {
		lang, want string
		available  []string
	}{
		{"de_DE.UTF-8", "de", all},
		{"de-AT", "de", all},
		{"DE", "de", all},
		{"de_DE@euro", "de", all},
		{"en_GB.UTF-8", "en", all},
		{"pt", "pt-BR", all},
		{"pt_BR.UTF-8", "pt-BR", []string{"en", "pt", "pt-BR"}},
		{"pt_PT.UTF-8", "pt-BR", all}, // better than English
		{"pt_PT.UTF-8", "pt-PT", []string{"en", "pt-BR", "pt-PT"}},
		{"zh_CN.UTF-8", "zh", all},
		{"zh_TW.UTF-8", "zh-Hant", all},
		{"zh-Hant-HK", "zh-Hant", all},
		{"sr_RS.UTF-8", "sr", all},
		{"sr_RS.UTF-8@latin", "sr-Latn", all},
		{"sr_RS@cyrillic", "sr", all},
		{"zh_TW", "", []string{"en", "zh"}}, // another script
		{"hy_AM", "", all},                  // similar for the matcher, but not the same language
		{"fr", "", all},
		{"C.UTF-8", "", all},
		{"../de", "", all},
		{"", "", all},
	} {
		got, ok := match(c.lang, c.available)
		if want := cmp.Or(c.want, "en"); got != want || ok != (c.want != "") {
			t.Errorf("%q: %q, %v, want %q", c.lang, got, ok, want)
		}
	}
	if load("en") != nil {
		t.Error("English has no file")
	}
}

func TestUse(t *testing.T) {
	t.Cleanup(func() { SetLanguage("en") })
	for _, c := range []struct{ env, system, setting, want string }{
		{"", "de_DE.UTF-8", "", "Deutsch"},
		{"", "de_DE.UTF-8", "en", "English"},
		{"", "en_US.UTF-8", "de", "Deutsch"},
		{"en", "de_DE.UTF-8", "de", "English"},
	} {
		t.Setenv("SSC_LANG", c.env)
		t.Setenv("LC_ALL", c.system)
		if Use(c.setting); T(english) != c.want {
			t.Errorf("%+v: got %s", c, T(english))
		}
	}
	if Name("de") != "Deutsch" || Name("en") != "English" {
		t.Error("wrong name of a language")
	}
}
