package control

import (
	"context"
	"crypto/sha1" //nolint:gosec // what ssh makes of %C
	"encoding/hex"
	"errors"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// Process is what the system tells about the process that keeps a connection.
type Process struct {
	User   string
	Parent string // the program that started it, empty if it has ended
	// Folder is where the command was started. ssh stays there in the background.
	Folder string
}

// Origin tells who is at the other end of a connection, without a login.
type Origin struct {
	// Service is a public server for git repositories, such as GitHub.
	Service string
	// Host is the name of a service that currently has the address of the connection.
	Host string
	// Names are the ones that DNS has for the address.
	Names []string
	// Confirmed means that the first of them leads back to the address. Otherwise whoever
	// owns the address may claim anything.
	Confirmed bool
	// Nameless means that DNS has answered, but has no name.
	Nameless bool
}

// Resolver asks DNS. It is net.DefaultResolver, except in tests.
type Resolver interface {
	LookupAddr(ctx context.Context, addr string) ([]string, error)
	LookupHost(ctx context.Context, host string) ([]string, error)
}

type service struct{ name, host string }

var services = []service{
	{"GitHub", "github.com"},
	{"GitHub", "ssh.github.com"},
	{"GitLab", "gitlab.com"},
	{"GitLab", "altssh.gitlab.com"},
	{"Bitbucket", "bitbucket.org"},
	{"Bitbucket", "altssh.bitbucket.org"},
	{"Codeberg", "codeberg.org"},
	{"SourceHut", "git.sr.ht"},
	{"Azure DevOps", "ssh.dev.azure.com"},
	{"AUR", "aur.archlinux.org"},
}

// ServiceNames returns what git passes to ssh for the services that ssc knows.
func ServiceNames() []string {
	out := make([]string, len(services))
	for i, s := range services {
		out[i] = "git@" + s.host
	}
	return out
}

// serviceOf returns the service that a host belongs to, or "".
func serviceOf(host string) string {
	host = strings.ToLower(host)
	for _, s := range services {
		if host == s.host || strings.HasSuffix(host, "."+s.host) {
			return s.name
		}
	}
	return ""
}

// Hashed reports whether the name of the socket hides where the connection leads to.
func (c Connection) Hashed() bool { return hash.MatchString(filepath.Base(c.Socket)) }

// otherLogins finds out whether a socket belongs to a known host, but to another user or
// port. Its name has a hash of them, and asking ssh for each combination would take too long.
func otherLogins(known []Known, unknown []*Connection) []Known {
	if len(unknown) == 0 {
		return nil
	}
	local, err := os.Hostname()
	if err != nil {
		return nil
	}
	users := []string{"git", "root"}
	for _, k := range known {
		if u := k.Settings.User; u != "" && !slices.Contains(users, u) {
			users = append(users, u)
		}
	}
	sockets, ports := map[string]bool{}, map[string]bool{}
	for _, c := range unknown {
		sockets[c.Socket] = true
		if _, port, err := net.SplitHostPort(c.Details.Peer); err == nil {
			ports[port] = true
		}
	}
	var out []Known
	for _, k := range known {
		s := k.Settings
		old := hash.FindString(filepath.Base(k.Socket))
		if old == "" || k.Tunnel {
			continue
		}
		sum := func(user, port, jump string) string {
			h := sha1.Sum([]byte(local + s.HostName + port + user + jump)) //nolint:gosec // see above
			return hex.EncodeToString(h[:])
		}
		// Only if this is how this ssh makes its hash. Older ones leave out the jump host.
		jump := ""
		if sum(s.User, s.Port, jump) != old {
			if jump = s.ProxyJump; sum(s.User, s.Port, jump) != old {
				continue
			}
		}
		dir, base := filepath.Split(k.Socket)
		for _, user := range users {
			for _, port := range append([]string{s.Port}, sortedKeys(ports)...) {
				socket := filepath.Join(dir, strings.ReplaceAll(base, old, sum(user, port, jump)))
				if !sockets[socket] {
					continue
				}
				other := k
				other.Socket, other.Settings.User, other.Settings.Port = socket, user, port
				other.Settings.Forwards = nil
				other.Name = user + "@" + k.Name[strings.LastIndex(k.Name, "@")+1:]
				out = append(out, other)
			}
		}
	}
	return out
}

func sortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// about is what stays the same for as long as a process runs.
type about struct {
	command     string
	process     Process
	local, peer string
}

var tcpLine = regexp.MustCompile(`(?m)^n(\S+)->(\S+)$`)

// aboutProcess asks the system about a process once.
func (m *Manager) aboutProcess(ctx context.Context, pid int, since time.Time) about {
	if pid == 0 {
		return about{}
	}
	key := started{pid, since}
	m.mu.Lock()
	known, ok := m.processes[key]
	m.mu.Unlock()
	if ok {
		return known
	}
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	run := func(name string, args ...string) string {
		out, _ := exec.CommandContext(ctx, name, args...).Output() //nolint:gosec // no shell, and only numbers vary
		return strings.TrimSpace(string(out))                      // lsof fails if it has nothing to say
	}
	id := strconv.Itoa(pid)
	a := about{command: run("ps", "-ww", "-o", "args=", "-p", id)}
	if a.command == "" {
		return about{} // try again
	}
	// With ControlPersist, ssh replaces its command by "ssh: <socket> [mux]".
	if strings.HasPrefix(a.command, "ssh: ") {
		a.command = ""
	}
	a.process.User = run("ps", "-o", "user=", "-p", id)
	// In the background, the first process of the system takes the place of the parent.
	if parent, err := strconv.Atoi(run("ps", "-o", "ppid=", "-p", id)); err == nil && parent > 1 {
		if name := run("ps", "-o", "comm=", "-p", strconv.Itoa(parent)); name != "" {
			a.process.Parent = strings.TrimPrefix(filepath.Base(name), "-") // a login shell is "-zsh"
		}
	}
	// Linux has the folder as a link, macOS always has lsof.
	if folder, err := os.Readlink("/proc/" + id + "/cwd"); err == nil {
		a.process.Folder = folder
	} else if _, folder, ok := strings.Cut(run("lsof", "-nP", "-a", "-p", id, "-d", "cwd", "-Fn"), "\nn"); ok {
		a.process.Folder = folder
	}
	if found := tcpLine.FindStringSubmatch(run("lsof", "-nP", "-a", "-p", id, "-i", "TCP", "-Fn")); found != nil {
		a.local, a.peer = found[1], found[2]
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.processes == nil {
		m.processes = map[started]about{}
	}
	m.processes[key] = a
	return a
}

// answer is what DNS says about one address or name. It is there once done is closed.
type answer struct {
	done      chan struct{}
	at        time.Time
	values    []string
	confirmed bool
	nameless  bool // the address has no name, as opposed to a server that does not answer
}

const (
	dnsTimeout = 5 * time.Second
	dnsWait    = time.Second // after that, the next look has the answer
	dnsKeep    = 10 * time.Minute
)

// lookUp asks DNS in the background, and not again for a while.
func (m *Manager) lookUp(ctx context.Context, what string, ask func(context.Context, *answer)) *answer {
	m.mu.Lock()
	defer m.mu.Unlock()
	if a := m.dns[what]; a != nil && time.Since(a.at) < dnsKeep {
		return a
	}
	a := &answer{done: make(chan struct{}), at: time.Now()}
	if m.dns == nil {
		m.dns = map[string]*answer{}
	}
	m.dns[what] = a
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dnsTimeout)
		defer cancel()
		defer close(a.done)
		ask(ctx, a)
	}()
	return a
}

// origins fills in who is at the other end of the connections.
func (m *Manager) origins(ctx context.Context, list []Connection) {
	dns := m.DNS
	if dns == nil {
		dns = net.DefaultResolver
	}
	late := time.NewTimer(dnsWait)
	defer late.Stop()
	over := false
	ready := func(a *answer) bool {
		if !over {
			select {
			case <-a.done:
			case <-late.C:
				over = true
			}
		}
		select {
		case <-a.done:
			return true
		default:
			return false
		}
	}

	names, hosts := make([]*answer, len(list)), make([]*answer, len(services))
	for i, c := range list {
		ip := c.Address()
		if !ip.IsValid() {
			continue
		}
		names[i] = m.lookUp(ctx, ip.String(), func(ctx context.Context, a *answer) { a.namesOf(ctx, dns, ip) })
		if len(c.Names) == 0 && c.Destination() == "" && !ip.IsPrivate() && !ip.IsLoopback() {
			for j, s := range services {
				hosts[j] = m.lookUp(ctx, s.host, func(ctx context.Context, a *answer) {
					a.values, _ = dns.LookupHost(ctx, s.host)
				})
			}
		}
	}
	for i := range list {
		c := &list[i]
		c.Origin.Service = serviceOf(c.Known.Settings.HostName)
		if names[i] == nil {
			continue
		}
		if ready(names[i]) {
			c.Origin.Names, c.Origin.Confirmed = names[i].values, names[i].confirmed
			c.Origin.Nameless = names[i].nameless
			if c.Origin.Service == "" && c.Origin.Confirmed {
				c.Origin.Service = serviceOf(c.Origin.Names[0])
			}
		}
		if len(c.Names) > 0 || c.Destination() != "" {
			continue
		}
		for j, s := range services {
			if hosts[j] != nil && ready(hosts[j]) && contains(hosts[j].values, c.Address()) {
				c.Origin.Service, c.Origin.Host = s.name, s.host
				break
			}
		}
	}
}

// namesOf asks for the names of an address. One that leads back to it comes first.
func (a *answer) namesOf(ctx context.Context, dns Resolver, ip netip.Addr) {
	found, err := dns.LookupAddr(ctx, ip.String())
	var failed *net.DNSError
	a.nameless = len(found) == 0 && errors.As(err, &failed) && failed.IsNotFound
	for _, n := range found[:min(len(found), 5)] {
		if n = strings.TrimSuffix(n, "."); n == "" {
			continue
		}
		if !a.confirmed {
			if back, _ := dns.LookupHost(ctx, n); contains(back, ip) {
				a.confirmed = true
				a.values = slices.Insert(a.values, 0, n)
				continue
			}
		}
		a.values = append(a.values, n)
	}
}

func contains(addresses []string, ip netip.Addr) bool {
	return slices.ContainsFunc(addresses, func(a string) bool {
		other, err := netip.ParseAddr(a)
		return err == nil && other.Unmap() == ip
	})
}

// Address is the IP address at the other end, if ssh connects to it directly.
func (c Connection) Address() netip.Addr {
	peer, err := netip.ParseAddrPort(c.Details.Peer)
	if err != nil {
		return netip.Addr{}
	}
	return peer.Addr().Unmap().WithZone("")
}

// Persist is how long the config keeps the connection open after its last use. ok is false
// if nobody can tell, such as for one that was started with options of its own.
func (c Connection) Persist() (after time.Duration, forever, ok bool) {
	if c.Tunnel || c.State != Open || c.PID == 0 || c.Command != "" {
		return 0, false, false
	}
	return persist(c.Known.Settings)
}

func persist(s sshconfig.Settings) (after time.Duration, forever, ok bool) {
	switch s.ControlPersist {
	case "", "no":
		return 0, false, false
	case "yes", "0":
		return 0, true, true
	}
	seconds, err := strconv.Atoi(s.ControlPersist)
	return time.Duration(seconds) * time.Second, false, err == nil
}
