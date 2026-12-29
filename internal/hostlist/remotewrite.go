package hostlist

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/xdg"
)

// Exit codes of the script below.
const (
	exitLocked     = 41
	exitNoAccess   = 42
	exitIncomplete = 45
	exitChanged    = 46
)

// complete is the last line of what ssc sends. If the connection breaks before,
// the file stays as it is.
const complete = "# ssc: complete"

// saveScript replaces a file in a single connection, which needs a single login.
// It shows the file, waits for the new one and puts it in place. Two safeguards
// take the part of Git: a lock against others who use ssc, and a comparison with
// the state at the start against everybody else. The old file stays beside the new
// one as .bak.
//
// The shell itself creates the lock (set -C). mkdir is no lock everywhere: the one
// of Ubuntu 26.04 (uutils 0.8) reports success if somebody else is as fast.
//
// It must be one line without an exclamation mark, or csh as a login shell would
// not pass it on.
var saveScript = strings.Join([]string{
	`f=$1`,
	`if [ -L "$f" ]; then f=$(readlink -f -- "$f") || exit 42; fi`,
	`w=$f.lock`,
	`(set -C; : > "$w") 2>/dev/null || { [ -w "$(dirname -- "$f")" ] && exit 41; exit 42; }`,
	`d=$w.d`,
	`trap 'rm -rf -- "$d"; rm -f -- "$w"' EXIT`,
	`trap 'exit 45' HUP INT TERM`,
	`rm -rf -- "$d"; mkdir -- "$d" || exit 42`, // a lost connection may have left one
	`n=-1`,
	`if [ -e "$f" ]; then [ -w "$f" ] && cp -p -- "$f" "$d/old" && n=$(wc -c < "$d/old") || exit 42; fi`,
	`echo "ssc-list $((n))"`,
	`if [ -e "$d/old" ]; then cat -- "$d/old"; fi`,
	`cat > "$d/in" || exit 42`,
	`[ "$(tail -n 1 "$d/in")" = "` + complete + `" ] || exit 45`,
	`if [ -e "$d/old" ]; then cmp -s -- "$f" "$d/old" || exit 46; cp -p -- "$f" "$d/new" || exit 42; elif [ -e "$f" ]; then exit 46; fi`,
	`sed '$d' "$d/in" > "$d/new" || exit 42`,
	`if [ -e "$d/old" ]; then cp -p -- "$d/old" "$f.bak" || exit 42; fi`,
	`mv -f -- "$d/new" "$f" || exit 42`,
}, "; ")

// publishRemote saves a change on the other computer. ssh may ask for a login on
// the terminal, its input is needed for the list.
func (s Source) publishRemote(ctx context.Context, e Edit, errOut io.Writer) error {
	if err := s.Check(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	args := append(s.Resolver.Args(s.SSH, sshOptions...), "exec sh -c "+quote(saveScript)+" ssc "+quote(s.remotePath()))
	cmd := exec.CommandContext(ctx, s.Resolver.Program(), args...) //nolint:gosec // no shell here, the host follows "--"
	cmd.Stderr = errOut
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	data, wrong := s.answer(in, bufio.NewReader(out), e)
	_ = in.Close()
	_, _ = io.Copy(io.Discard, out)
	err = cmd.Wait()
	if wrong != nil && !errors.Is(wrong, io.ErrUnexpectedEOF) {
		return wrong // the script has given up without the new text
	}
	if err != nil || wrong != nil {
		return s.notSaved(err)
	}
	return xdg.WriteFile(s.remoteFile(), data)
}

// answer reads the current text and sends the changed one.
func (s Source) answer(in io.Writer, out *bufio.Reader, e Edit) ([]byte, error) {
	size := 0
	for lines := 0; ; lines++ { // the shell over there may greet first
		line, err := out.ReadString('\n')
		if err != nil || lines > 1000 {
			return nil, io.ErrUnexpectedEOF
		}
		if _, err := fmt.Sscanf(line, "ssc-list %d\n", &size); err == nil {
			break
		}
	}
	data := []byte(newList)
	if size > maxFile {
		return nil, errors.New(i18n.T("The file is too large."))
	}
	if size >= 0 {
		data = make([]byte, size)
		if _, err := io.ReadFull(out, data); err != nil {
			return nil, io.ErrUnexpectedEOF
		}
	}
	data, err := e.Apply(data)
	if err != nil {
		return nil, err
	}
	if !strings.HasSuffix(string(data), "\n") {
		data = append(data, '\n')
	}
	if _, err := io.WriteString(in, string(data)+complete+"\n"); err != nil {
		return nil, io.ErrUnexpectedEOF
	}
	return data, nil
}

func (s Source) notSaved(err error) error {
	code := -1
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		code = exit.ExitCode()
	}
	switch code {
	case exitLocked:
		return errors.New(i18n.Tf("Somebody else is saving the list on %s right now, please try again. If this stays, delete %s there.", s.SSH, s.Path+".lock"))
	case exitNoAccess:
		return errors.New(i18n.Tf("You may not write %s on %s. ssc needs access to the file and its folder.", s.Path, s.SSH))
	case exitChanged:
		return errors.New(i18n.T("Somebody else has changed the list in the meantime, please save again."))
	case exitIncomplete:
		return errors.New(i18n.T("The connection ended too early, the list has not changed."))
	}
	return errors.New(i18n.Tf("ssh could not save the list on %s.", s.SSH))
}
