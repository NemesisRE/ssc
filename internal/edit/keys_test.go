package edit

import "testing"

// ssh tries every IdentityFile, so the form shows all of them and changes only what it shows.
func TestSeveralKeyFiles(t *testing.T) {
	const head = "Host web01\n  HostName 192.0.2.7\n"
	const both = head + "  IdentityFile /k/a\n  IdentityFile /k/b\n"
	for name, c := range map[string]struct {
		change func(*Entry)
		want   string
	}{
		"other option": {func(v *Entry) { v.User = "x" }, both + "  User x\n"},
		"first":        {func(v *Entry) { v.Key = "/k/c" }, head + "  IdentityFile /k/c\n  IdentityFile /k/b\n"},
		"no first":     {func(v *Entry) { v.Key = "" }, head + "  IdentityFile /k/b\n"},
		"no second":    {func(v *Entry) { v.More = "" }, head + "  IdentityFile /k/a\n"},
		"none":         {func(v *Entry) { v.Key, v.More = "", "" }, head},
		"swapped":      {func(v *Entry) { v.Key, v.More = "/k/b", "IdentityFile /k/a" }, head + "  IdentityFile /k/b\n  IdentityFile /k/a\n"},
		"third":        {func(v *Entry) { v.More += "; IdentityFile /k/c" }, both + "  IdentityFile /k/c\n"},
	} {
		t.Run(name, func(t *testing.T) {
			e, file := setup(t)
			put(t, file, both)
			e = editor(t, e.Path)
			h, _ := e.host(t, "web01")
			v, err := e.Read(ctx, e.Blocks(h)[0])
			if err != nil || v.Key != "/k/a" || v.More != "IdentityFile /k/b" {
				t.Fatalf("read %+v, %v", v, err)
			}
			c.change(&v)
			p, err := e.EditHost(ctx, h, e.Blocks(h)[0], v)
			e.must(t, p, err)
			if got := get(t, file); got != c.want {
				t.Errorf("got\n%s", got)
			}
		})
	}
}

func TestSeveralKeyFilesOfManyHosts(t *testing.T) {
	const a, b = "Host web01\n  HostName 192.0.2.7\n", "Host web02\n  HostName 192.0.2.8\n"
	const keys = "  IdentityFile /k/a\n  IdentityFile /k/b\n"
	for name, c := range map[string]struct {
		settings []Setting
		keys     string
	}{
		"first": {[]Setting{{"IdentityFile", "/k/c"}}, "  IdentityFile /k/c\n  IdentityFile /k/b\n"},
		"both":  {[]Setting{{"IdentityFile", ""}, {MoreKey, "IdentityFile /k/c"}}, "  IdentityFile /k/c\n"},
		"none":  {[]Setting{{"IdentityFile", ""}, {MoreKey, ""}}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			e, file := setup(t)
			put(t, file, a+keys+b+keys)
			e = editor(t, e.Path)
			p, _, err := e.EditHosts(ctx, e.hosts(t, "web01", "web02"), c.settings)
			e.must(t, p, err)
			if got := get(t, file); got != a+c.keys+b+c.keys {
				t.Errorf("got\n%s", got)
			}
		})
	}
}
