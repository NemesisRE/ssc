package transfer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path"
	"sync/atomic"

	"github.com/pkg/sftp"

	"github.com/NemesisRE/ssc/internal/i18n"
)

// MostToEdit is how large a file can be that somebody edits. ssc reads and compares all of it.
const MostToEdit = 1 << 20

var (
	// ErrChanged says that a file is not any more what it was when it was read.
	ErrChanged = i18n.Error("changed in the meantime")
	// ErrNoFile says that there is something without a content, such as a socket.
	ErrNoFile = i18n.Error("not a file")
)

// Read returns the content of a file, but not more than some bytes of it.
func (r Remote) Read(ctx context.Context, name string, most int64) (data []byte, e Entry, more bool, err error) {
	err = r.do(ctx, func(c *sftp.Client) error {
		info, err := c.Stat(name)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() { // reading a pipe or a device may never end
			return settled{ErrNoFile}
		}
		e = entry(path.Base(name), info)
		data, err = readAll(c, name, most+1)
		return err
	})
	if more = int64(len(data)) > most; more {
		data = data[:most]
	}
	return data, e, more, err
}

// readAll does not trust the size: that of everything in /proc is 0.
func readAll(c *sftp.Client, name string, most int64) ([]byte, error) {
	f, err := c.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, most))
}

// Writable returns an error if a file cannot be changed. It changes nothing.
func (r Remote) Writable(ctx context.Context, name string) error {
	return r.do(ctx, func(c *sftp.Client) error { return canWrite(c, name) })
}

func canWrite(c *sftp.Client, name string) error {
	f, err := c.OpenFile(name, os.O_WRONLY)
	if err != nil {
		return err
	}
	return f.Close()
}

// Write replaces the content of a file, if it is still what it was before. It writes into
// the same file: a new one in its place would lose the owner, the rights and the links.
func (r Remote) Write(ctx context.Context, name string, before, after []byte) error {
	var started, restored atomic.Bool // it can still go on after the time is up
	err := r.do(ctx, func(c *sftp.Client) error {
		if !started.Load() { // after a lost connection, half of it may be there
			now, err := readAll(c, name, int64(len(before))+1)
			if err != nil {
				return err
			}
			if !bytes.Equal(now, before) {
				return settled{ErrChanged}
			}
			if err := canWrite(c, name); err != nil {
				return err
			}
		}
		started.Store(true)
		err := replace(c, name, after)
		if err == nil || errors.Is(err, sftp.ErrSSHFxConnectionLost) || errors.Is(err, io.EOF) {
			return err
		}
		if replace(c, name, before) != nil {
			return err
		}
		restored.Store(true)
		return settled{errors.New(i18n.Tf("%s, so the file is as it was before", reason(err)))}
	})
	if err != nil && started.Load() && !restored.Load() {
		return errors.New(i18n.Tf("%s, and the file on the host may be damaged now", reason(err)))
	}
	return err
}

// replace writes before it cuts, so that a full disk does not leave an empty file.
func replace(c *sftp.Client, name string, data []byte) error {
	f, err := c.OpenFile(name, os.O_WRONLY)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Truncate(int64(len(data)))
	}
	if closed := f.Close(); err == nil {
		err = closed
	}
	if err != nil {
		return err
	}
	now, err := readAll(c, name, int64(len(data))+1)
	if err == nil && !bytes.Equal(now, data) {
		return i18n.Error("the host has not saved all of it")
	}
	return err
}

// Read returns the content of a file, but not more than some bytes of it.
func (Local) Read(_ context.Context, name string, most int64) (data []byte, e Entry, more bool, err error) {
	info, err := os.Stat(name)
	if err != nil {
		return nil, e, false, err
	}
	if !info.Mode().IsRegular() { // reading a pipe or a device may never end
		return nil, e, false, ErrNoFile
	}
	f, err := os.Open(name) //nolint:gosec // the user has chosen the file
	if err != nil {
		return nil, e, false, err
	}
	defer func() { _ = f.Close() }()
	data, err = io.ReadAll(io.LimitReader(f, most+1))
	if more = int64(len(data)) > most; more {
		data = data[:most]
	}
	return data, entry(info.Name(), info), more, err
}

// Writable returns an error if a file cannot be changed. It changes nothing.
func (Local) Writable(_ context.Context, name string) error {
	f, err := os.OpenFile(name, os.O_WRONLY, 0) //nolint:gosec // the user has chosen the file
	if err != nil {
		return err
	}
	return f.Close()
}

// Write replaces the content of a file, if it is still what it was before. As on a host, it
// writes into the same file.
func (l Local) Write(ctx context.Context, name string, before, after []byte) error {
	now, _, more, err := l.Read(ctx, name, int64(len(before)))
	if err != nil {
		return err
	}
	if more || !bytes.Equal(now, before) {
		return ErrChanged
	}
	if err := l.Writable(ctx, name); err != nil {
		return err
	}
	if err = overwrite(name, after); err == nil {
		return nil
	}
	if overwrite(name, before) != nil {
		return errors.New(i18n.Tf("%s, and the file may be damaged now", reason(err)))
	}
	return errors.New(i18n.Tf("%s, so the file is as it was before", reason(err)))
}

// overwrite writes before it cuts, so that a full disk does not leave an empty file.
func overwrite(name string, data []byte) error {
	f, err := os.OpenFile(name, os.O_WRONLY, 0) //nolint:gosec // the user has chosen the file
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Truncate(int64(len(data)))
	}
	if closed := f.Close(); err == nil {
		err = closed
	}
	return err
}
