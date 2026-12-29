package e2e

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func init() {
	if os.Getenv("SSC_RACE") == "" {
		return
	}
	h := windows.Handle(os.Stdin.Fd())
	var cooked uint32
	fmt.Println("start", windows.GetConsoleMode(h, &cooked), fmt.Sprintf("%#x", cooked))
	for _, args := range [][]string{{"ssh", "-G", "x"}, {"ssh", "-V"}, {"ssh", "-o", "BatchMode=yes", "-p", "1", "127.0.0.1"}, {"ssh", "-S", "none", "-O", "check", "x"}, {"cmd", "/c", "echo"}} {
		seen := map[string]int{}
		for i := range 40 {
			_ = windows.SetConsoleMode(h, 0x3f0)
			c := exec.Command(args[0], args[1:]...)
			if err := c.Start(); err != nil {
				fmt.Println(err)
			}
			time.Sleep(time.Duration(i) * time.Millisecond)
			_ = windows.SetConsoleMode(h, cooked)
			_ = c.Wait()
			var m uint32
			_ = windows.GetConsoleMode(h, &m)
			seen[fmt.Sprintf("%#x", m)]++
		}
		fmt.Println("RACE", args, seen)
	}
	fmt.Println("RACEEND")
	os.Exit(0)
}

func TestRace(t *testing.T) {
	self, _ := os.Executable()
	c := exec.Command(self)
	c.Env = append(os.Environ(), "SSC_RACE=1")
	p, _, err := startInTerminal(c)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	b := make([]byte, 4096)
	for !strings.Contains(out.String(), "RACEEND") {
		n, err := p.Read(b)
		out.Write(b[:n])
		if err != nil {
			break
		}
	}
	t.Errorf("OUT %q", out.String())
}
