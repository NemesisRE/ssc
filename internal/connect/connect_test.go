package connect

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	for args, want := range map[string]call{
		"web01":                         {host: "web01"},
		"-p 2222 me@web01 uptime -F x":  {host: "me@web01"},
		"-4vAp2222 web01":               {host: "web01"},
		"web01 -F other ls":             {host: "web01", config: "other"},
		"-Fother -- web01":              {host: "web01", config: "other", ended: true},
		"-vF other web01":               {host: "web01", config: "other"},
		"-J gate web01":                 {host: "web01", proxy: true},
		"-o ProxyCommand=none web01":    {host: "web01", proxy: true},
		"-O exit gate":                  {host: "gate", special: true},
		"-V":                            {special: true},
		"-L 80:localhost:80 -N web01":   {host: "web01"},
		"-l root -i key web01 -- -O ls": {host: "web01", ended: true},
		"-o User=x -tt web01 sudo -i":   {host: "web01"},
		"-W web01:22 gate":              {host: "gate", special: true},
	} {
		if got := parse(strings.Fields(args)); got != want {
			t.Errorf("%q: got %+v, want %+v", args, got, want)
		}
	}
}

func TestHostOf(t *testing.T) {
	for dest, want := range map[string]string{
		"web01": "web01", "me@web01": "web01", "me@corp@web01": "web01",
		"ssh://me@web01:22": "web01", "ssh://web01/": "web01", "ssh://[2001:db8::1]:22": "2001:db8::1", "2001:db8::1": "2001:db8::1",
	} {
		if got := hostOf(dest); got != want {
			t.Errorf("%q: got %q, want %q", dest, got, want)
		}
	}
}
