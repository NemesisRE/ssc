// Package hold keeps the login to a jump host open where OpenSSH cannot do it,
// which is on Windows. A second ssc process logs in, moves to the background and
// passes connections on, like the master process of OpenSSH's ControlMaster.
//
// Other processes of the same user reach it by a named pipe. They ask for a
// connection from the jump host to an address, or for a session on it, see Server.
package hold

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// The requests, each on one line. The answer is a line too: answerOK or the
// reason why not. After connect and session, the connection itself follows.
const (
	requestCheck   = "check"
	requestExit    = "exit"
	requestRoom    = "room"
	requestAnswer  = "answer"
	requestSession = "session"
	requestConnect = "connect "
	answerOK       = "ok"
	maxLine        = 1024
	requestTimeout = 5 * time.Second
)

// Serve passes connections on until the login ends, somebody calls Exit, or ctx
// is done.
func Serve(ctx context.Context, s *Server, l net.Listener) {
	client := s.client
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		_ = client.Wait()
		cancel()
	}()
	go keepAlive(ctx, client, cancel)
	go func() {
		<-ctx.Done()
		_ = l.Close()
		_ = client.Close()
	}()
	for {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			defer func() { _ = conn.Close() }()
			// Whoever asked for the end waits until conn is closed. By then, nobody must
			// reach the login any more.
			s.answer(conn, func() {
				_ = l.Close()
				_ = client.Close()
				cancel()
			})
		}()
	}
}

// keepAlive notices a dead network, for example after the computer slept.
func keepAlive(ctx context.Context, client *ssh.Client, dead func()) {
	const every = 30 * time.Second
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
		alive := make(chan error, 1)
		go func() {
			_, _, err := client.SendRequest("keepalive@openssh.com", true, nil)
			alive <- err
		}()
		select {
		case err := <-alive:
			if err != nil {
				dead()
				return
			}
		case <-time.After(every):
			dead()
			return
		}
	}
}

func (s *Server) answer(conn net.Conn, exit func()) {
	_ = conn.SetReadDeadline(time.Now().Add(requestTimeout))
	request, err := readLine(conn)
	if err != nil {
		return
	}
	_ = conn.SetReadDeadline(time.Time{})
	address, connect := strings.CutPrefix(request, requestConnect)
	switch {
	case request == requestCheck:
		_, _ = fmt.Fprintln(conn, answerOK)
	case request == requestExit:
		_, _ = fmt.Fprintln(conn, answerOK)
		exit()
	case request == requestRoom:
		if err := s.room(); err != nil {
			_, _ = fmt.Fprintln(conn, oneLine(err))
			return
		}
		_, _ = fmt.Fprintln(conn, answerOK)
	case request == requestAnswer: // the caller decides how long to wait
		if _, _, err := s.client.SendRequest("keepalive@openssh.com", true, nil); err != nil {
			_, _ = fmt.Fprintln(conn, oneLine(err))
			return
		}
		_, _ = fmt.Fprintln(conn, answerOK)
	case request == requestSession:
		if _, err := fmt.Fprintln(conn, answerOK); err == nil {
			s.serve(conn)
		}
	case connect:
		target, err := s.client.Dial("tcp", address)
		if err != nil {
			_, _ = fmt.Fprintln(conn, oneLine(err))
			return
		}
		defer func() { _ = target.Close() }()
		if _, err := fmt.Fprintln(conn, answerOK); err != nil {
			return
		}
		join(target, conn, conn)
	}
}

func oneLine(err error) string { return strings.Join(strings.Fields(err.Error()), " ") }

// join copies both ways until the target has nothing more to say.
func join(target net.Conn, in io.Reader, out io.Writer) {
	go func() {
		_, _ = io.Copy(target, in)
		if half, ok := target.(interface{ CloseWrite() error }); ok {
			_ = half.CloseWrite()
			return
		}
		_ = target.Close()
	}()
	_, _ = io.Copy(out, target)
}

// readLine reads no byte too many: what follows belongs to the connection.
func readLine(r io.Reader) (string, error) {
	var line []byte
	for b := make([]byte, 1); len(line) < maxLine; {
		if _, err := io.ReadFull(r, b); err != nil {
			return "", err
		}
		if b[0] == '\n' {
			return strings.TrimSuffix(string(line), "\r"), nil
		}
		line = append(line, b[0])
	}
	return "", bufio.ErrTooLong
}

func ask(ctx context.Context, name, request string) (net.Conn, error) {
	conn, err := dial(ctx, name)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	reply := ""
	if _, err = fmt.Fprintln(conn, request); err == nil {
		reply, err = readLine(conn)
	}
	switch {
	case ctx.Err() != nil:
		err = ctx.Err()
	case err == nil && reply != answerOK:
		err = errors.New(reply)
	case err == nil:
		return conn, nil
	}
	_ = conn.Close()
	return nil, err
}

func brief(ctx context.Context, name, request string) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	conn, err := ask(ctx, name, request)
	if err != nil {
		return err
	}
	return conn.Close()
}

// Alive reports whether a login is held under this name.
func Alive(ctx context.Context, name string) bool { return brief(ctx, name, requestCheck) == nil }

// Silent reports whether a login is held, but the jump host gives no answer in time. A process
// of an older ssc does not know the question and is not silent.
func Silent(ctx context.Context, name string, patience time.Duration) bool {
	limit, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	conn, err := ask(limit, name, requestAnswer)
	if err == nil {
		_ = conn.Close()
	}
	return err != nil && limit.Err() != nil && ctx.Err() == nil
}

// Exit ends the login and every connection through it. It returns when they have ended.
func Exit(ctx context.Context, name string) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	conn, err := ask(ctx, name, requestExit)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	_, _ = io.Copy(io.Discard, conn) // open until then, whether the server closes it or ends
	return ctx.Err()
}

// Dial connects to an address as seen from the jump host.
func Dial(ctx context.Context, name, address string) (net.Conn, error) {
	return ask(ctx, name, requestConnect+address)
}

// Proxy is what ssh runs as its ProxyCommand.
func Proxy(ctx context.Context, name, address string, in io.Reader, out io.Writer) error {
	return proxy(ctx, name, requestConnect+address, in, out)
}

func proxy(ctx context.Context, name, request string, in io.Reader, out io.Writer) error {
	conn, err := ask(ctx, name, request)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	join(conn, in, out)
	return nil
}
