package tui

import (
	"context"
	"fmt"
	"io"
	"sync"

	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/i18n"
)

// writeLock lets one change of the SSH config run at a time, and lets it finish
// when the user leaves ssc. The change runs in the background: without this, ssc
// could end between writing the files and the check that may take them back.
type writeLock struct {
	mu  sync.Mutex
	err error // of the last change
}

// do is for small changes that need no check.
func (l *writeLock) do(change func() error) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.err = change()
	return l.err
}

func (l *writeLock) apply(ctx context.Context, e edit.Editor, p *edit.Plan) (*edit.Result, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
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
