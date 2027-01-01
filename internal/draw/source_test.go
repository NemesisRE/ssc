package draw

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestSourceKinds(t *testing.T) {
	for _, c := range []struct{ file, text, want string }{
		{"/etc/nginx/nginx.conf", "user www;\n", "Nginx"},
		{"/etc/nginx/sites-available/default", "server {\n}\n", "Nginx"},
		{"/etc/apache2/sites-enabled/000-default.conf", "<VirtualHost *:80>\n", "ApacheConf"},
		{"/etc/systemd/system/app.service", "[Unit]\n", "SYSTEMD"},
		{"/etc/systemd/journald.conf", "[Journal]\n", "SYSTEMD"},
		{"/etc/ssh/sshd_config", "Port 22\n", "SSH"},
		{"/etc/ssh/sshd_config.d/10-own.conf", "Port 22\n", "SSH"},
		{"/root/.ssh/config", "Host a\n", "SSH"},
		{"/srv/docker-compose.yml.j2", "a: 1\n", "YAML"},
		{"/srv/docker-compose.yml.bak", "a: 1\n", "YAML"},
		{"/usr/local/bin/deploy", "#!/usr/bin/env python3\n", "Python"},
		{"/usr/local/bin/backup", "#!/bin/dash\n", "Bash"},
		{"/usr/local/bin/tool", "#!/usr/bin/node\n", "JavaScript"},
		{"/usr/local/bin/odd", "#!/opt/unheard\na = 1\n", ""},
		{"/home/me/.profile", "", "Bash"},
		{"/etc/haproxy/haproxy.cfg", "global\n", ""},
		{"/etc/sysctl.conf", "a = 1\n", ""},
		{"/etc/hosts", "127.0.0.1 a\n", ""},
		{"/var/log/app.log", "# x\n", ""},
	} {
		if got := NewSource(c.file, c.text); got.Kind != c.want {
			t.Errorf("%s is %q, not %q", c.file, got.Kind, c.want)
		}
	}
}

// Colours must never change what somebody reads.
func TestSourceKeepsTheText(t *testing.T) {
	Use("", "", false)
	text := "\ufeffkey: 'x'\n\tindented\r\n\x1b[31mred\n\n\"open string\nümlaut 世界 \xff\n<?php echo 1 ?>\n}}}]]\nlast"
	want := []string{"key: 'x'", "    indented", "\ufffd[31mred", "", `"open string`, "ümlaut 世界 \ufffd", "<?php echo 1 ?>", "}}}]]", "last"}
	for _, file := range []string{"a.yml", "a.sh", "a.json", "a.py", "a.ini", "a.toml", "a.xml", "Dockerfile", "a.md", "a.php", "a.conf", "a.txt", "/etc/ssh/ssh_config", "/etc/nginx/a.conf", "/etc/httpd/a.conf", "a.service"} {
		s := NewSource(file, text)
		if s.Len() != len(want) {
			t.Errorf("%s: %d lines, not %d", file, s.Len(), len(want))
			continue
		}
		for i, w := range want {
			if got := textOf(s.Line(i)); got != w {
				t.Errorf("%s, line %d: %q, not %q", file, i+1, got, w)
			}
		}
	}
	if s := NewSource("a.yml", ""); s.Len() != 0 || s.Line(0) != nil {
		t.Error("an empty file has no lines")
	}
}

func TestSourceColours(t *testing.T) {
	Use("", "", false)
	for _, c := range []struct {
		file, line, word string
		want             Piece
	}{
		{"/etc/sysctl.conf", "net.ipv4.ip_forward = 1", "net.ipv4.ip_forward", Piece{Style: Accent}},
		{"/etc/sysctl.conf", "a = yes", "yes", Piece{Style: Base.Foreground(Palette[3])}},
		{"/etc/environment", `PATH="/bin"`, `"/bin"`, Piece{Style: Good}},
		{"/etc/sysctl.conf", "; off", "; off", Piece{Style: Dim}},
		{"/etc/my.cnf", "[mysqld]", "[mysqld]", Piece{Style: keywordStyle()}},
		{"/var/log/a.log", "# no comment", "# no comment", Piece{Style: Base}},
		{"a.yml", "# comment", "# comment", Piece{Style: Dim}},
		{"a.yml", "key: 1", "key", Piece{Style: Accent}},
		{"a.py", "import os", "import", Piece{Style: keywordStyle()}},
		{"a.diff", "-old", "-old", Piece{Style: Bad}},
	} {
		found := false
		for _, p := range NewSource(c.file, c.line+"\n").Line(0) {
			if strings.TrimSpace(p.Text) == c.word {
				found = true
				if p.Style.Render("x") != c.want.Style.Render("x") {
					t.Errorf("%s: %q has the wrong look", c.file, c.word)
				}
			}
		}
		if !found {
			t.Errorf("%s: no %q in %q", c.file, c.word, c.line)
		}
	}
}

func TestSourceDiff(t *testing.T) {
	Use("", "", false)
	rows := SourceDiff("/etc/a.yml", []byte("a: 1\nb: 2\nc: 3\n"), []byte("a: 1\nb: 4\nc: 3\n"))
	var out []string
	for _, r := range rows {
		out = append(out, strings.TrimRight(ansi.Strip(RenderRow(r, 30)), " "))
	}
	if want := "1 ⋮ 1 │a: 1|2 ⋮   │b: 2|  ⋮ 2 │b: 4|3 ⋮ 3 │c: 3"; strings.Join(out, "|") != want {
		t.Errorf("%q, not %q", strings.Join(out, "|"), want)
	}
	if rows := SourceDiff("a", []byte("x\n"), []byte("x\r\n")); rows != nil {
		t.Errorf("%v", rows)
	}
}

func TestIsText(t *testing.T) {
	for text, want := range map[string]bool{"": true, "a\tb\r\n": true, "gr\xfc\xdfe aus alten Zeiten, als es noch Latin-1 gab": true, "a\x00": false, "\x01\x02\x03abc": false, "\x1b[31mlog": true} {
		if IsText([]byte(text)) != want {
			t.Errorf("%q: not %v", text, want)
		}
	}
}
