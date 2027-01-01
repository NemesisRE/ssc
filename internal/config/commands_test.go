package config

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestFill(t *testing.T) {
	values := map[string]string{"name": "web01", "address": "192.0.2.1", "user": `EXAMPLE\me`, "port": "22"}
	for run, want := range map[string]string{
		"code --remote ssh-remote+{{name}} /":    "code|--remote|ssh-remote+web01|/",
		`"C:\Program Files\x.exe" '{{user}}' ""`: `C:\Program Files\x.exe|EXAMPLE\me|`,
		"a sftp://{{user}}@{{address}}:{{port}}": `a|sftp://EXAMPLE\me@192.0.2.1:22`,
		"  a\tb'c d'e  ":                         "a|bc de",
	} {
		c := Command{Name: "x", Run: run}
		got, err := c.fill(values, "windows")
		if err != nil || c.Check() != nil || strings.Join(got, "|") != want {
			t.Errorf("%s: %q, %v, %v", run, got, err, c.Check())
		}
	}
	for _, c := range []struct{ run, name, system, want string }{
		{"a {{jump}}", "web01", "linux", "no value for {{jump}}"},
		{"a {{name}}", "-oProxyCommand=x", "linux", "does not hand"},
		{"a {{name}}", "x\ny", "linux", "does not hand"},
		{"a {{name}}", "x&calc", "windows", "does not hand"},
		{"a {{name}}", "x&calc", "linux", ""},
		{"a --host={{name}}", "-x", "linux", ""},
		{`a "{{name}}`, "web01", "linux", "a quote is missing"},
	} {
		values["name"] = c.name
		got, err := (Command{Name: "x", Run: c.run}).fill(values, c.system)
		if c.want == "" && (err != nil || len(got) != 2) || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%+v: %q, %v", c, got, err)
		}
	}
	for _, c := range []Command{{Name: "x", Run: `a "b`}, {Name: "x", Run: " "}, {Name: "x", Run: `"" a`}, {Name: "x", Run: "a {{host}}"}, {Name: " ", Run: "a"}, {Name: "a\u202e", Run: "a"}} {
		if c.Check() == nil {
			t.Errorf("%+v is accepted", c)
		}
	}
}

func TestCommands(t *testing.T) {
	path := file(t, "language: en # mine\ncommands:\n  - name: A\n    run: a {{name}}\n  - name: a\n    run: b\n  - name: B\n    run: a {{host}}\n")
	own, err := Load(path)
	if err == nil || len(own.Commands) != 1 || own.Commands[0].Run != "a {{name}}" {
		t.Errorf("%+v, %v", own.Commands, err)
	}

	path = file(t, "language: en # mine\n")
	change := func(old, now *Command, want ...Command) {
		t.Helper()
		if err := ChangeCommand(path, old, now); err != nil {
			t.Fatal(err)
		}
		data, _ := os.ReadFile(path)
		own, err := Load(path)
		if err != nil || !slices.Equal(own.Commands, want) || !strings.Contains(string(data), "language: en # mine") {
			t.Errorf("%v, %+v\n%s", err, own.Commands, data)
		}
	}
	a, b := Command{Name: "a", Run: `{{name}} "x y"`}, Command{Name: "b", Run: "mosh {{name}}", Terminal: true}
	change(nil, &a, a)
	change(nil, &b, a, b)
	c := Command{Name: "b", Run: "ssh {{name}}"}
	change(&b, &c, a, c)
	if err := ChangeCommand(path, &b, nil); err == nil {
		t.Error("a command is gone that somebody else has changed")
	}
	change(&a, nil, c)
	if err := ChangeCommand(path, nil, &c); err == nil {
		t.Error("the same name twice")
	}
}

func TestChangeBrokenFile(t *testing.T) {
	c := Command{Name: "a", Run: "b"}
	if err := ChangeCommand(file(t, "commands: none\n"), nil, &c); err == nil {
		t.Error("a file that ssc does not understand was changed")
	}
	if err := ChangeCommand(t.TempDir(), nil, &c); err == nil {
		t.Error("a folder is no file")
	}
}
