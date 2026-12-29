package tui

import (
	"fmt"
	"io"
	"os"

	"golang.org/x/sys/windows"
)

func dbg(w io.Writer, what string) {
	var m uint32
	err := windows.GetConsoleMode(windows.Handle(os.Stdin.Fd()), &m)
	f, _ := os.OpenFile(os.Getenv("SSC_DBG"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	fmt.Fprintf(f, "%s: %#x %v\n", what, m, err)
	f.Close()
}
