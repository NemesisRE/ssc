package diagnose

import (
	"context"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/reach"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/vpn"
)

func TestVPNStep(t *testing.T) {
	settings := sshconfig.Settings{HostName: "192.0.2.10", Port: "22", User: "admin"}

	// Disconnected VPN stops diagnosis before jump/network.
	r := New(Way{
		Host:     "web01.example.com",
		Settings: settings,
		VPN: &VPN{
			Name:    "corp",
			Via:     "bastion",
			Defined: true,
			Check:   func(context.Context) vpn.Result { return vpn.Result{State: vpn.Down} },
		},
		Checker: reach.Checker{},
	})
	if len(r.Steps) != 7 || r.Steps[1].Name != "VPN" {
		t.Fatalf("expected VPN step at index 1, got %+v", r.Steps)
	}
	follow(t, r)
	if r.Steps[0].State != Good || r.Steps[1].State != Warn {
		t.Fatalf("unexpected states: %+v", r.Steps)
	}
	if !strings.Contains(r.Steps[1].Text, "corp") || !strings.Contains(r.Steps[1].Advice, "bastion") {
		t.Fatalf("unexpected VPN step text/advice: %+v", r.Steps[1])
	}
	for i := 2; i < len(r.Steps); i++ {
		if r.Steps[i].State != Open {
			t.Fatalf("step %d should remain Open when VPN is down: %+v", i, r.Steps[i])
		}
	}

	// Connected VPN reports Good and proceeds to jump step.
	r2 := New(Way{
		Host:     "web01.example.com",
		Settings: settings,
		VPN: &VPN{
			Name:    "corp",
			Defined: true,
			Check:   func(context.Context) vpn.Result { return vpn.Result{State: vpn.Up, Via: "subnet 192.0.2.0/24"} },
		},
		Checker: reach.Checker{},
	})
	r2.Next(t.Context()) // config
	if cur := r2.Current(); cur != 1 {
		t.Fatalf("expected Current() == 1 (VPN), got %d", cur)
	}
	r2.Next(t.Context()) // vpn
	if r2.Steps[1].State != Good || !strings.Contains(r2.Steps[1].Text, "subnet 192.0.2.0/24") {
		t.Fatalf("unexpected VPN step when up: %+v", r2.Steps[1])
	}
	if r2.Current() != 2 {
		t.Fatalf("expected jump step next, got %d", r2.Current())
	}

	// Undefined VPN is Unclear and continues.
	r3 := New(Way{
		Host:     "web01.example.com",
		Settings: settings,
		VPN:      &VPN{Name: "mystery", Defined: false},
		Checker:  reach.Checker{},
	})
	r3.Next(t.Context()) // config
	r3.Next(t.Context()) // vpn
	if r3.Steps[1].State != Unclear || r3.Current() != 2 {
		t.Fatalf("expected Unclear and continue, got %+v cur=%d", r3.Steps[1], r3.Current())
	}
}
