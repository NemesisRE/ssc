package control

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// State tells what is behind a control socket.
type State int

// The states of a connection.
const (
	Open   State = iota
	Silent       // something is there, but it does not answer
	Dead         // only the file is left, for example after a crash
)

// Known is a socket that a host of the config would use.
type Known struct {
	Name     string // what to pass to ssh
	Socket   string
	Settings sshconfig.Settings
	Tunnel   bool // started by ssc for the forwards of the host
}

// Connection is a shared connection, whoever has started it.
type Connection struct {
	Socket string // empty if ssc holds the connection itself, as on Windows
	Names  []string
	Known  Known // the first host it belongs to, without a name if there is none
	Tunnel bool
	State  State
	PID    int
	Since  time.Time

	// Command is how the process was started, if it still says so.
	Command string
	Details Details
}

// Details are what ssh tells about a connection from version 10.3 on. The
// process that keeps the connection must be that new as well.
type Details struct {
	Known    bool
	Peer     string // address and port
	Traffic  string
	Sessions []string
}

// Known lists the sockets that belong to the hosts of a survey.
func (m *Manager) Known(s *sshconfig.Survey) []Known {
	var out []Known
	for i, h := range s.Hosts {
		out = append(out, Known{Name: h.Name, Socket: s.Settings[i].ControlPath, Settings: s.Settings[i]})
		if len(s.Settings[i].Forwards) > 0 {
			out = append(out, Known{Name: h.Name, Socket: m.socket(h.Name), Settings: s.Settings[i], Tunnel: true})
		}
	}
	for _, b := range s.Bastions {
		for _, n := range b.Names() {
			out = append(out, Known{Name: n, Socket: b.Settings.ControlPath, Settings: b.Settings})
		}
	}
	return out
}

// Connections finds the shared connections that are open, and what is left of
// old ones. Besides the sockets of known hosts it looks for others that are named
// in the same way. guess is asked for the hosts of sockets that nobody knows.
func (m *Manager) Connections(ctx context.Context, known []Known, guess func() []Known) []Connection {
	if m.Children {
		return nil
	}
	found := map[string]*Connection{}
	var order []string
	add := func(socket string) *Connection {
		if c := found[socket]; c != nil {
			return c
		}
		info, err := os.Lstat(socket)
		if err != nil || info.Mode().Type() != fs.ModeSocket {
			return nil
		}
		c := &Connection{Socket: socket, Since: info.ModTime(), Tunnel: filepath.Dir(socket) == filepath.Clean(m.Dir)}
		found[socket] = c
		order = append(order, socket)
		return c
	}
	name := func(list []Known) {
		for _, k := range list {
			if k.Socket == "" {
				continue
			}
			if c := add(k.Socket); c != nil && !slices.ContainsFunc(c.Names, func(n string) bool { return strings.EqualFold(n, k.Name) }) {
				if c.Names = append(c.Names, k.Name); len(c.Names) == 1 {
					c.Known = k
				}
			}
		}
	}
	name(known)
	sure := map[string]bool{} // even a dead one was made by ssh
	for socket := range found {
		sure[socket] = true
	}
	for socket, byHash := range m.similar(known) {
		if add(socket) != nil && byHash {
			sure[socket] = true
		}
	}

	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	for _, c := range found {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			m.look(ctx, c)
		})
	}
	wg.Wait()

	var out []Connection
	unknown := false
	for _, socket := range order {
		c := found[socket]
		if c.State != Open && !sure[socket] {
			delete(found, socket) // may belong to another program
			continue
		}
		unknown = unknown || len(c.Names) == 0 && !c.Tunnel
	}
	if unknown && guess != nil {
		name(slices.DeleteFunc(guess(), func(k Known) bool { return found[k.Socket] == nil }))
	}
	for _, socket := range order {
		if c := found[socket]; c != nil {
			out = append(out, *c)
		}
	}
	return out
}

var hash = regexp.MustCompile(`[0-9a-f]{40}`) // what ssh makes of %C

// similar finds files that are named like the sockets of known hosts, but for
// other hosts, users or ports. The value tells whether the name has a hash,
// which no other program would have.
func (m *Manager) similar(known []Known) map[string]bool {
	type pattern struct {
		re     *regexp.Regexp
		byHash bool
	}
	dirs := map[string]map[string]pattern{}
	for _, k := range known {
		if k.Socket == "" || k.Tunnel {
			continue
		}
		dir, base := filepath.Split(k.Socket)
		text, byHash := regexp.QuoteMeta(base), hash.MatchString(base)
		if byHash {
			text = hash.ReplaceAllLiteralString(text, hash.String())
		} else {
			for _, v := range []string{k.Settings.HostName, k.Name, k.Settings.User, k.Settings.Port} {
				if v != "" {
					text = regexp.MustCompile(`(^|[^A-Za-z0-9])`+regexp.QuoteMeta(regexp.QuoteMeta(v))+`($|[^A-Za-z0-9])`).ReplaceAllString(text, "${1}\x00${2}")
				}
			}
			text = strings.ReplaceAll(text, "\x00", ".+")
		}
		if dirs[dir] == nil {
			dirs[dir] = map[string]pattern{}
		}
		if _, ok := dirs[dir][text]; !ok {
			if re, err := regexp.Compile("^(?:" + text + ")$"); err == nil {
				dirs[dir][text] = pattern{re, byHash}
			}
		}
	}
	if m.Dir != "" { // tunnels, also those of hosts that are gone
		dirs[m.Dir+string(filepath.Separator)] = map[string]pattern{"": {regexp.MustCompile(`^[0-9a-f]{16}$`), true}}
	}
	out := map[string]bool{}
	for dir, patterns := range dirs {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if e.Type() != fs.ModeSocket {
				continue
			}
			for _, p := range patterns {
				if p.re.MatchString(e.Name()) {
					path := filepath.Clean(filepath.Join(dir, e.Name()))
					out[path] = out[path] || p.byHash
				}
			}
		}
	}
	return out
}

var masterPID = regexp.MustCompile(`pid=([0-9]+)`)

// look fills in what is behind the socket.
func (m *Manager) look(ctx context.Context, c *Connection) {
	out, err := m.ask(ctx, "check", c.Socket)
	if err != nil {
		c.State = Silent
		if refused(ctx, c.Socket) {
			c.State = Dead
		}
		return
	}
	if found := masterPID.FindStringSubmatch(out); found != nil {
		c.PID, _ = strconv.Atoi(found[1])
	}
	c.Command = m.commandOf(ctx, c.PID, c.Since)
	c.Details = m.details(ctx, c.Socket)
}

// refused reports that no process listens at a socket any more.
func refused(ctx context.Context, socket string) bool {
	d := net.Dialer{Timeout: commandTimeout}
	conn, err := d.DialContext(ctx, "unix", socket)
	if err == nil {
		_ = conn.Close()
	}
	return errors.Is(err, syscall.ECONNREFUSED)
}

// ask sends a request to a socket without reading any config: that could start
// programs, and the socket is all that ssh needs.
func (m *Manager) ask(ctx context.Context, what, socket string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	r := sshconfig.Resolver{SSH: m.SSH.SSH, Config: "none"}
	out, err := exec.CommandContext(ctx, r.Program(), r.Args("socket", "-S", escape(socket), "-O", what)...).CombinedOutput() //nolint:gosec // no shell
	text := strings.TrimSpace(string(out))
	if err != nil && text != "" {
		err = errors.New(text)
	}
	return text, err
}

// started remembers the command of a process, which does not change.
type started struct {
	pid   int
	since time.Time
}

func (m *Manager) commandOf(ctx context.Context, pid int, since time.Time) string {
	if pid == 0 {
		return ""
	}
	key := started{pid, since}
	m.mu.Lock()
	command, ok := m.commands[key]
	m.mu.Unlock()
	if ok {
		return command
	}
	out, err := exec.CommandContext(ctx, "ps", "-ww", "-o", "args=", "-p", strconv.Itoa(pid)).Output() //nolint:gosec // a number
	if err != nil {
		return ""
	}
	// With ControlPersist, ssh replaces its command by "ssh: <socket> [mux]".
	if command = strings.TrimSpace(string(out)); strings.HasPrefix(command, "ssh: ") {
		command = ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.commands == nil {
		m.commands = map[started]string{}
	}
	m.commands[key] = command
	return command
}

// details asks for more, if this ssh knows the requests.
func (m *Manager) details(ctx context.Context, socket string) Details {
	m.mu.Lock()
	old := m.noDetails
	m.mu.Unlock()
	if old {
		return Details{}
	}
	info, err := m.ask(ctx, "conninfo", socket)
	if err != nil {
		if strings.Contains(err.Error(), "Invalid multiplex command") {
			m.mu.Lock()
			m.noDetails = true
			m.mu.Unlock()
		}
		return Details{}
	}
	channels, err := m.ask(ctx, "channels", socket)
	if err != nil {
		return Details{}
	}
	return parseDetails(info, channels)
}

var channel = regexp.MustCompile(`^#[0-9]+ (.*?) \(`)

func parseDetails(info, channels string) Details {
	d := Details{Known: true}
	for line := range strings.Lines(info) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch key {
		case "tcp":
			_, d.Peer, _ = strings.Cut(value, " -> ")
		case "traffic":
			// "9 pkts 118 blks 3.2KB in, 5 pkts 65 blks 2.6KB out"
			var parts []string
			for part := range strings.SplitSeq(value, ", ") {
				words := strings.Fields(part)
				parts = append(parts, strings.Join(words[max(0, len(words)-2):], " "))
			}
			d.Traffic = strings.Join(parts, ", ")
		}
	}
	for line := range strings.Lines(channels) {
		// The question itself needs a channel as well.
		if found := channel.FindStringSubmatch(strings.TrimSpace(line)); found != nil && found[1] != "mux-control" {
			d.Sessions = append(d.Sessions, found[1])
		}
	}
	return d
}

// Finish lets a connection end with its last session. No new session can use it,
// and ssh can no longer be asked about it.
func (m *Manager) Finish(ctx context.Context, c Connection) error {
	_, err := m.ask(ctx, "stop", c.Socket)
	return err
}

// Disconnect ends a connection and everything that runs through it.
func (m *Manager) Disconnect(ctx context.Context, c Connection) error {
	if m.Children {
		if c.Tunnel {
			return m.CloseTunnel(ctx, c.Known.Name)
		}
		return m.CloseBastion(ctx, sshconfig.Bastion{Dest: c.Known.Name, Settings: c.Known.Settings})
	}
	_, err := m.ask(ctx, "exit", c.Socket)
	return err
}

// Remove deletes the file of a dead connection, unless it is alive again.
func (m *Manager) Remove(ctx context.Context, c Connection) error {
	if !refused(ctx, c.Socket) {
		return i18n.Error("the connection is in use again")
	}
	return os.Remove(c.Socket)
}

// Destination returns the host in the command of a connection, or "".
func (c Connection) Destination() string {
	words := strings.Fields(c.Command)
	for i := 1; i < len(words); i++ {
		w := words[i]
		switch {
		case w == "--":
			if i+1 < len(words) {
				return words[i+1]
			}
			return ""
		case !strings.HasPrefix(w, "-"):
			return w
		}
		// An option that takes a value ends the word, or the value is next.
		if at := strings.IndexAny(w[1:], "BbcDEeFIiJLlmOoPpQRSWw"); at >= 0 && at == len(w)-2 {
			i++
		}
	}
	return ""
}
