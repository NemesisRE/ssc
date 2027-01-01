package diagnose

import (
	"context"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/network"
	"github.com/NemesisRE/ssc/internal/reach"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

func TestNetworkStep(t *testing.T) {
	settings := sshconfig.Settings{HostName: "192.0.2.10", Port: "22", User: "admin"}

	// Disconnected network stops diagnosis before jump/network.
	r := New(Way{
		Host:     "web01.example.com",
		Settings: settings,
		Network: &Network{
			Name:    "corp",
			Via:     "bastion",
			Defined: true,
			Check:   func(context.Context) network.Result { return network.Result{State: network.Down} },
		},
		Checker: reach.Checker{},
	})
	if len(r.Steps) != 7 || r.Steps[1].Name != "Network" {
		t.Fatalf("expected network step at index 1, got %+v", r.Steps)
	}
	follow(t, r)
	if r.Steps[0].State != Good || r.Steps[1].State != Warn {
		t.Fatalf("unexpected states: %+v", r.Steps)
	}
	if !strings.Contains(r.Steps[1].Text, "corp") || !strings.Contains(r.Steps[1].Advice, "bastion") {
		t.Fatalf("unexpected network step text/advice: %+v", r.Steps[1])
	}
	for i := 2; i < len(r.Steps); i++ {
		if r.Steps[i].State != Open {
			t.Fatalf("step %d should remain Open when network is down: %+v", i, r.Steps[i])
		}
	}

	// Connected network reports Good and proceeds to jump step.
	r2 := New(Way{
		Host:     "web01.example.com",
		Settings: settings,
		Network: &Network{
			Name:    "corp",
			Defined: true,
			Check: func(context.Context) network.Result {
				return network.Result{State: network.Up, Via: "subnet 192.0.2.0/24"}
			},
		},
		Checker: reach.Checker{},
	})
	r2.Next(t.Context()) // config
	if cur := r2.Current(); cur != 1 {
		t.Fatalf("expected Current() == 1 (network), got %d", cur)
	}
	r2.Next(t.Context()) // network
	if r2.Steps[1].State != Good || !strings.Contains(r2.Steps[1].Text, "subnet 192.0.2.0/24") {
		t.Fatalf("unexpected network step when up: %+v", r2.Steps[1])
	}
	if r2.Current() != 2 {
		t.Fatalf("expected jump step next, got %d", r2.Current())
	}

	// Undefined network is Unclear and continues.
	r3 := New(Way{
		Host:     "web01.example.com",
		Settings: settings,
		Network:  &Network{Name: "mystery", Defined: false},
		Checker:  reach.Checker{},
	})
	r3.Next(t.Context()) // config
	r3.Next(t.Context()) // network
	if r3.Steps[1].State != Unclear || r3.Current() != 2 {
		t.Fatalf("expected Unclear and continue, got %+v cur=%d", r3.Steps[1], r3.Current())
	}

	// Several networks that fit say so and go on.
	several := New(Way{Host: "web01.example.com", Settings: settings, Network: &Network{Name: "A or B", Unclear: true}, Checker: reach.Checker{}})
	several.Next(t.Context())
	several.Next(t.Context())
	if s := several.Steps[1]; s.State != Unclear || s.Text != "maybe A or B" || several.Current() != 2 {
		t.Fatalf("got %+v cur=%d", s, several.Current())
	}

	// Direct disconnected network omits "via" from advice.
	r4 := New(Way{
		Host:     "web01.example.com",
		Settings: settings,
		Network: &Network{
			Name:    "corp",
			Defined: true,
			Check:   func(context.Context) network.Result { return network.Result{State: network.Down, Reason: "no answer"} },
		},
		Checker: reach.Checker{},
	})
	follow(t, r4)
	if r4.Steps[1].State != Warn || strings.Contains(r4.Steps[1].Advice, "via") || !strings.Contains(r4.Steps[1].Text, "(no answer)") {
		t.Fatalf("unexpected direct network warning: %+v", r4.Steps[1])
	}
	if cur := r4.Current(); cur != -1 {
		t.Fatalf("expected Current() == -1 after Warn, got %d", cur)
	}

	// Connected network with empty Via and an already open jump host marks jump Good.
	r5 := New(Way{
		Host:     "web01.example.com",
		Settings: settings,
		Network: &Network{
			Name:    "corp",
			Defined: true,
			Check:   func(context.Context) network.Result { return network.Result{State: network.Up} },
		},
		Jump: &Jump{
			Name:     "gate",
			Settings: sshconfig.Settings{HostName: "192.0.2.1", Port: "22"},
			Shared:   true,
			Open:     true,
		},
		Checker: reach.Checker{},
	})
	r5.Next(t.Context()) // config
	r5.Next(t.Context()) // network
	if r5.Steps[1].State != Good || strings.Contains(r5.Steps[1].Text, "(") {
		t.Fatalf("unexpected connected network text with empty Via: %+v", r5.Steps[1])
	}
	r5.Next(t.Context()) // jump
	if r5.Steps[2].State != Good || !strings.Contains(r5.Steps[2].Text, "gate") {
		t.Fatalf("expected open jump host Good, got %+v", r5.Steps[2])
	}
}
