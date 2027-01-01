package network

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/i18n"
)

// DefaultTimeout bounds DNS and TCP probe checks.
const DefaultTimeout = 1500 * time.Millisecond

// State is what is known about a network.
type State int

// Possible states of a network check.
const (
	Unknown State = iota
	Up
	Down
)

// CheckKind is one of the checks, in the order in which they run.
type CheckKind int

// Possible checks.
const (
	CheckNone CheckKind = iota
	CheckSubnet
	CheckDNS
	CheckProbe
)

// Result is the outcome of checking a network.
type Result struct {
	State  State
	Kind   CheckKind // the check that failed when Down
	Via    string    // what matched when Up
	Reason string    // what did not when Down
}

// Checker evaluates network definitions using portable checks (subnets, DNS, TCP probe).
type Checker struct {
	Timeout time.Duration
	Addrs   func() ([]netip.Addr, error)
	Lookup  func(ctx context.Context, host string) ([]string, error)
	Dial    func(ctx context.Context, network, address string) (net.Conn, error)
}

func (c Checker) timeout() time.Duration {
	if c.Timeout > 0 {
		return c.Timeout
	}
	return DefaultTimeout
}

// Check runs the checks that a network has, fastest first: subnets, DNS, then the TCP probe.
// All of them have to succeed, so the first one that fails ends it.
func (c Checker) Check(ctx context.Context, v hostlist.Network) Result {
	var via []string
	for _, one := range []struct {
		kind CheckKind
		on   bool
		run  func(context.Context, hostlist.Network) (text string, ok bool)
	}{
		{CheckSubnet, len(v.Subnets) > 0, c.subnets},
		{CheckDNS, v.DNS != "", c.dns},
		{CheckProbe, v.Probe != "", c.probe},
	} {
		if !one.on {
			continue
		}
		text, ok := one.run(ctx, v)
		if !ok {
			return Result{State: Down, Kind: one.kind, Reason: text}
		}
		via = append(via, text)
	}
	if len(via) == 0 {
		return Result{State: Down}
	}
	return Result{State: Up, Via: strings.Join(via, ", ")}
}

func (c Checker) subnets(_ context.Context, v hostlist.Network) (string, bool) {
	addrsFn := c.Addrs
	if addrsFn == nil {
		addrsFn = LocalAddrs
	}
	addrs, _ := addrsFn()
	for _, raw := range v.Subnets {
		prefix, err := netip.ParsePrefix(raw)
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			if prefix.Contains(addr) {
				return i18n.Tf("subnet %s (%s)", raw, addr), true
			}
		}
	}
	return i18n.Tf("no local address in %s", strings.Join(v.Subnets, ", ")), false
}

func (c Checker) dns(ctx context.Context, v hostlist.Network) (string, bool) {
	lookupFn := c.Lookup
	if lookupFn == nil {
		lookupFn = net.DefaultResolver.LookupHost
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout())
	defer cancel()
	found, err := lookupFn(ctx, v.DNS)
	if err != nil || len(found) == 0 {
		return i18n.Tf("%s does not resolve", v.DNS), false
	}
	if v.DNSAddress == "" {
		return i18n.Tf("DNS %s", v.DNS), true
	}
	if want, err := hostlist.ParseRange(v.DNSAddress); err == nil {
		for _, raw := range found {
			if a, err := netip.ParseAddr(raw); err == nil && want.Contains(a.Unmap()) {
				return i18n.Tf("DNS %s", v.DNS+" = "+raw), true
			}
		}
	}
	return i18n.Tf("%s resolves to %s instead of %s", v.DNS, strings.Join(found, ", "), v.DNSAddress), false
}

func (c Checker) probe(ctx context.Context, v hostlist.Network) (string, bool) {
	dialFn := c.Dial
	if dialFn == nil {
		var d net.Dialer
		dialFn = d.DialContext
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout())
	defer cancel()
	conn, err := dialFn(ctx, "tcp", v.Probe)
	if err != nil {
		return i18n.Tf("no answer from %s", v.Probe), false
	}
	_ = conn.Close()
	return i18n.Tf("probe %s", v.Probe), true
}

// LocalAddrs returns all IP addresses on active non-loopback interfaces.
func LocalAddrs() ([]netip.Addr, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []netip.Addr
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if ip, ok := addrFromNet(a); ok {
				out = append(out, ip)
			}
		}
	}
	return out, nil
}

// Fingerprint returns a digest of active non-loopback interfaces and their IPs.
// Reading it is local and cheap so ssc can notice network connects and disconnects.
func Fingerprint() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	var entries []string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if ip, ok := addrFromNet(a); ok {
				entries = append(entries, iface.Name+"="+ip.String())
			}
		}
	}
	slices.Sort(entries)
	sum := sha256.Sum256([]byte(strings.Join(entries, "\n")))
	return hex.EncodeToString(sum[:])
}

func addrFromNet(a net.Addr) (netip.Addr, bool) {
	var raw net.IP
	switch v := a.(type) {
	case *net.IPNet:
		raw = v.IP
	case *net.IPAddr:
		raw = v.IP
	default:
		return netip.Addr{}, false
	}
	ip, ok := netip.AddrFromSlice(raw)
	if !ok {
		return netip.Addr{}, false
	}
	return ip.Unmap(), true
}
