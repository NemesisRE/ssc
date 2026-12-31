package vpn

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

// State is what is known about a VPN.
type State int

// Possible states of a VPN check.
const (
	Unknown State = iota
	Up
	Down
)

// CheckKind identifies which kind of check confirmed a VPN is Up.
type CheckKind int

// Possible check kinds that can succeed.
const (
	CheckNone CheckKind = iota
	CheckSubnet
	CheckDNS
	CheckProbe
)

// Result is the outcome of checking a VPN.
type Result struct {
	State  State
	Kind   CheckKind // which check matched when Up
	Via    string    // which check matched when Up
	Reason string    // why it is Down, if any detail is useful
}

// Checker evaluates VPN definitions using portable checks (subnets, DNS, TCP probe).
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

// Check runs configured checks fastest-first (subnets, then DNS, then TCP probe)
// with OR semantics: the first check that succeeds marks the VPN as Up.
func (c Checker) Check(ctx context.Context, v hostlist.VPN) Result {
	if len(v.Subnets) > 0 {
		addrsFn := c.Addrs
		if addrsFn == nil {
			addrsFn = LocalAddrs
		}
		if addrs, err := addrsFn(); err == nil {
			for _, raw := range v.Subnets {
				prefix, err := netip.ParsePrefix(raw)
				if err != nil {
					continue
				}
				for _, addr := range addrs {
					if prefix.Contains(addr) {
						return Result{State: Up, Kind: CheckSubnet, Via: i18n.Tf("subnet %s (%s)", raw, addr)}
					}
				}
			}
		}
	}
	if v.DNS != "" {
		lookupFn := c.Lookup
		if lookupFn == nil {
			lookupFn = net.DefaultResolver.LookupHost
		}
		lctx, cancel := context.WithTimeout(ctx, c.timeout())
		addrs, err := lookupFn(lctx, v.DNS)
		cancel()
		if err == nil && len(addrs) > 0 {
			return Result{State: Up, Kind: CheckDNS, Via: i18n.Tf("DNS %s", v.DNS)}
		}
	}
	if v.Probe != "" {
		dialFn := c.Dial
		if dialFn == nil {
			var d net.Dialer
			dialFn = d.DialContext
		}
		dctx, cancel := context.WithTimeout(ctx, c.timeout())
		conn, err := dialFn(dctx, "tcp", v.Probe)
		cancel()
		if err == nil {
			_ = conn.Close()
			return Result{State: Up, Kind: CheckProbe, Via: i18n.Tf("probe %s", v.Probe)}
		}
	}
	return Result{State: Down}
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
// Reading it is local and cheap so ssc can notice VPN connects and disconnects.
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
