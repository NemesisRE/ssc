package edit

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// Setting is a new value of an option for several hosts. An empty value removes the option,
// so that the patterns provide it.
type Setting struct{ Key, Value string }

// MoreKey identifies the combined "Further options" field in EditHosts.
const MoreKey = "*"

var switchFields = []string{"ForwardAgent", "Compression", "IdentitiesOnly", "ServerAliveInterval"}

// Skipped is a host that a change for several hosts has to leave out.
type Skipped struct {
	Name string
	Why  string
}

// EditHosts plans the same settings for several hosts. It changes the block of each that
// EditHost would change, and nothing but these settings.
func (e Editor) EditHosts(ctx context.Context, hosts []sshconfig.Host, settings []Setting) (*Plan, []Skipped, error) {
	settings = slices.Clone(settings)
	var check Entry
	var wantMore []string
	for i := range settings {
		s := &settings[i]
		s.Value = strings.TrimSpace(s.Value)
		switch s.Key {
		case MoreKey:
			check.More = s.Value
			if s.Value != "" {
				var err error
				if wantMore, err = splitMore(s.Value); err != nil {
					return nil, nil, err
				}
				for _, o := range wantMore {
					if key, _ := sshconfig.SplitLine(o); containsFold(switchFields, key) {
						return nil, nil, errors.New(i18n.Tf("%s has a field of its own", key))
					}
				}
			}
		case "ProxyJump":
			s.Value = Entry{Jump: s.Value}.trim().Jump
			check.Jump = s.Value
		case "User":
			check.User = s.Value
		case "Port":
			check.Port = s.Value
		case "IdentityFile":
			check.Key = s.Value
		}
	}
	if err := e.checkValues(check); err != nil {
		return nil, nil, err
	}
	hosts, skipped := e.editable(ctx, hosts, func(h sshconfig.Host) []sshconfig.Block { return e.Blocks(h)[:min(1, len(e.Blocks(h)))] })
	hosts = slices.DeleteFunc(hosts, func(h sshconfig.Host) bool {
		itself := slices.ContainsFunc(sshconfig.JumpHosts(check.Jump), func(j string) bool { return containsFold(h.Names(), j) })
		if itself {
			skipped = append(skipped, Skipped{h.Name, i18n.T("It cannot be its own jump host.")})
		}
		return itself
	})
	// A block can name several hosts. Those that nobody has selected must stay as they are.
	for {
		n := len(hosts)
		hosts = slices.DeleteFunc(hosts, func(h sshconfig.Host) bool {
			var others []string
			for _, o := range e.Survey.Hosts {
				shares := slices.ContainsFunc(e.Blocks(h)[0].Patterns, func(p string) bool { return containsFold(o.Names(), p) })
				if shares && !slices.ContainsFunc(hosts, func(s sshconfig.Host) bool { return s.Name == o.Name }) {
					others = append(others, o.Name)
				}
			}
			if len(others) > 0 {
				skipped = append(skipped, Skipped{h.Name, i18n.Tf("It shares its entry with %s.", strings.Join(others, ", "))})
			}
			return len(others) > 0
		})
		if len(hosts) == n {
			break
		}
	}
	p := &Plan{Syntax: true, ShowDiff: true}
	var blocks []sshconfig.Block
	for _, h := range hosts {
		p.Names = append(p.Names, h.Names()...)
		b := e.Blocks(h)[0]
		if !slices.ContainsFunc(blocks, func(o sshconfig.Block) bool { return o.File == b.File && o.Line == b.Line }) {
			blocks = append(blocks, b)
		}
	}
	known := slices.Concat(ownFields, switchFields)
	err := e.changeBlocks(ctx, p, blocks, func(_ string, t *text, s span) {
		more := t.others(s, known) // before a second key file becomes the first
		for _, o := range settings {
			if o.Key == MoreKey {
				for _, old := range more {
					s = t.remove(s, old)
				}
				for _, next := range wantMore {
					s = t.add(s, next)
				}
				continue
			}
			s = t.set(s, o.Key, o.Value)
		}
		p.Preview = strings.TrimSuffix(t.show(s)+"\n\n"+p.Preview, "\n\n")
	})
	return p, skipped, err
}

// DeleteHosts plans to remove several hosts.
func (e Editor) DeleteHosts(ctx context.Context, hosts []sshconfig.Host) (*Plan, []Skipped, error) {
	hosts, skipped := e.removable(ctx, hosts)
	p, err := e.deleteHosts(ctx, hosts, nil)
	return p, skipped, err
}

// removable leaves out the hosts that have to stay.
func (e Editor) removable(ctx context.Context, hosts []sshconfig.Host) ([]sshconfig.Host, []Skipped) {
	hosts, skipped := e.editable(ctx, hosts, e.Blocks)
	for {
		n := len(hosts)
		hosts = slices.DeleteFunc(hosts, func(h sshconfig.Host) bool {
			users := e.usersOf(h, hosts)
			if len(users) > 0 {
				skipped = append(skipped, Skipped{h.Name, i18n.Tf("It is the jump host of %s.", strings.Join(users, ", "))})
			}
			return len(users) > 0
		})
		if len(hosts) == n {
			break
		}
	}
	return hosts, skipped
}

// editable leaves out the hosts with a block that ssc must not change.
func (e Editor) editable(ctx context.Context, hosts []sshconfig.Host, blocks func(sshconfig.Host) []sshconfig.Block) (out []sshconfig.Host, skipped []Skipped) {
	known := map[string]error{}
	for _, h := range hosts {
		var why error
		list := blocks(h)
		if len(list) == 0 {
			why = errors.New(i18n.T("It has no entry of its own."))
		}
		for _, b := range list {
			err, asked := known[b.File]
			if !asked {
				err = e.Editable(ctx, b.File)
				known[b.File] = err
			}
			if why == nil {
				why = err
			}
		}
		if why != nil {
			skipped = append(skipped, Skipped{h.Name, why.Error()})
			continue
		}
		out = append(out, h)
	}
	return out, skipped
}

// changeBlocks runs do for each block, the last one in a file first, so that the lines of the
// others stay where they are. Only files that are different afterwards become part of the plan.
func (e Editor) changeBlocks(ctx context.Context, p *Plan, blocks []sshconfig.Block, do func(string, *text, span)) error {
	files := map[string][]sshconfig.Block{}
	var order []string
	for _, b := range blocks {
		if files[b.File] == nil {
			order = append(order, b.File)
		}
		files[b.File] = append(files[b.File], b)
	}
	slices.Reverse(order) // so is the preview of each file
	for _, file := range order {
		c, t, err := e.open(ctx, file)
		if err != nil {
			return err
		}
		list := files[file]
		slices.SortFunc(list, func(a, b sshconfig.Block) int { return b.Line - a.Line })
		for _, b := range list {
			s, err := t.block(b.Line, b.Patterns)
			if err != nil {
				return e.changed(file)
			}
			do(file, t, s)
		}
		if c.after = t.bytes(); string(c.after) != string(c.before) {
			p.Changes = append([]FileChange{c}, p.Changes...)
		}
	}
	return nil
}
