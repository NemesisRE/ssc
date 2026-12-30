package tui

import (
	"context"
	"fmt"
	"io"
	"sync"
	"sync/atomic"

	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/i18n"
)

// writeLock lets one change of the SSH config run at a time, and lets it finish
// when the user leaves ssc. The change runs in the background: without this, ssc
// could end between writing the files and the check that may take them back.
type writeLock struct {
	mu     sync.Mutex
	active atomic.Bool
	err    error // of the last change
}

// do is for small changes that need no check.
func (l *writeLock) do(change func() error) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.active.Store(true)
	defer l.active.Store(false)
	l.err = change()
	return l.err
}

func (l *writeLock) apply(ctx context.Context, e edit.Editor, p *edit.Plan) (*edit.Result, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.active.Store(true)
	defer l.active.Store(false)
	result, err := e.Apply(ctx, p)
	l.err = err
	return result, err
}

// finish waits for a running change and returns its error, which no interface
// shows anymore. Nothing can start afterwards.
func (l *writeLock) finish(out io.Writer) error {
	if l.mu.TryLock() {
		return nil
	}
	_, _ = fmt.Fprintln(out, i18n.T("Saving and checking all hosts …"))
	l.mu.Lock()
	return l.err
}

// busy reports whether a change is being written or checked.
func (l *writeLock) busy() bool { return l.active.Load() }
