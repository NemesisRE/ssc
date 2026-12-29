package tui

import (
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

func dbg(w io.Writer, what string) {
	var m uint32
	err := windows.GetConsoleMode(windows.Handle(os.Stdin.Fd()), &m)
	var n uint32
	_ = windows.GetNumberOfConsoleInputEvents(windows.Handle(os.Stdin.Fd()), &n)
	f, _ := os.OpenFile(os.Getenv("SSC_DBG"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	fmt.Fprintf(f, "%s %s: %#x %v n=%d\n", time.Now().Format("05.000"), what, m, err, n)
	f.Close()
}

func dbgWatch() func() {
	done := make(chan struct{})
	go func() {
		for i := 0; ; i++ {
			select {
			case <-done:
				return
			case <-time.After(1500 * time.Millisecond):
			}
			dbg(nil, "HANG")
			if i == 0 {
				b := make([]byte, 1<<20)
				s := string(b[:runtime.Stack(b, true)])
				for _, g := range strings.Split(s, "\n\n") {
					if strings.Contains(g, "ultraviolet") || strings.Contains(g, "bubbletea") || strings.Contains(g, "waitForEnter") || strings.Contains(g, "exec.") {
						f, _ := os.OpenFile(os.Getenv("SSC_DBG"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
						fmt.Fprintln(f, g+"\n")
						f.Close()
					}
				}
			}
		}
	}()
	return func() { close(done) }
}
