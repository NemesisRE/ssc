package transfer

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pkg/sftp"

	"github.com/NemesisRE/ssc/internal/fleet"
	"github.com/NemesisRE/ssc/internal/i18n"
)

// Where there is no rsync, ssc copies by itself over the connection with which it also looks
// into folders. Like rsync, it leaves files alone that have the same size and time.

const (
	// filesAtOnce makes many small files bearable when the host is far away.
	filesAtOnce = 8
	// mostErrors is how many files the result names.
	mostErrors = 20
	// mostLinks is how many links may lead to a folder one after the other.
	mostLinks = 10
)

// side is one end of a copy.
type side interface {
	Place
	open(name string) (source, error)
	// create empties a file that is there. With a mode, it gets that before it has any content.
	create(name string, mode fs.FileMode, known *Entry) (target, error)
	mkdir(name string, mode fs.FileMode) error
	finish(name string, mode fs.FileMode, when time.Time) error
	// real is the path without links.
	real(name string) (string, error)
}

type source interface {
	io.Closer
	// into writes all of the file to w, which counts.
	into(w target, count func(int)) error
}

type target interface {
	io.WriteCloser
	from(r io.Reader) error
}

type counting struct {
	io.Reader
	io.Writer
	count func(int)
}

func (c counting) Read(p []byte) (int, error) {
	n, err := c.Reader.Read(p)
	c.count(n)
	return n, err
}

func (c counting) Write(p []byte) (int, error) {
	n, err := c.Writer.Write(p)
	c.count(n)
	return n, err
}

type (
	localSide struct{ Local }
	localFile struct{ *os.File }
	hostSide  struct {
		Remote
		c *sftp.Client
	}
	hostFile struct{ *sftp.File }
)

func (localSide) open(name string) (source, error) {
	f, err := os.Open(name) //nolint:gosec // the user has chosen it
	return localFile{f}, err
}

func (f localFile) into(w target, count func(int)) error {
	return w.from(counting{Reader: f.File, count: count})
}

func (f localFile) from(r io.Reader) error {
	_, err := io.Copy(f.File, r)
	return err
}

func (localSide) create(name string, mode fs.FileMode, known *Entry) (target, error) {
	first := mode
	if first == 0 {
		first = 0o666
	}
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, first) //nolint:gosec // the mode of the source
	if err != nil {
		return nil, err
	}
	if mode != 0 && (known == nil || known.Mode.Perm() != mode) {
		if err := f.Chmod(mode); err != nil {
			_ = f.Close()
			return nil, err
		}
	}
	return localFile{f}, nil
}

func (localSide) mkdir(name string, mode fs.FileMode) error { return os.Mkdir(name, mode) }

func (localSide) finish(name string, mode fs.FileMode, when time.Time) error {
	if mode != 0 {
		if err := os.Chmod(name, mode); err != nil {
			return err
		}
	}
	return os.Chtimes(name, when, when)
}

func (localSide) real(name string) (string, error) { return filepath.EvalSymlinks(name) }

func (h hostSide) List(_ context.Context, dir string) ([]Entry, error) { return list(h.c, dir) }

func (h hostSide) open(name string) (source, error) {
	f, err := h.c.Open(name)
	return hostFile{f}, err
}

func (f hostFile) into(w target, count func(int)) error {
	_, err := f.WriteTo(counting{Writer: w, count: count})
	return err
}

func (f hostFile) from(r io.Reader) error {
	_, err := f.ReadFromWithConcurrency(r, 0)
	return err
}

func (h hostSide) create(name string, mode fs.FileMode, known *Entry) (target, error) {
	f, err := h.c.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return nil, err
	}
	if mode != 0 && (known == nil || known.Mode.Perm() != mode) {
		if err := f.Chmod(mode); err != nil {
			_ = f.Close()
			return nil, err
		}
	}
	return hostFile{f}, nil
}

func (h hostSide) mkdir(name string, mode fs.FileMode) error {
	err := h.c.Mkdir(name)
	if err == nil {
		_ = h.c.Chmod(name, mode) // finish tries it again
	}
	return err
}

func (h hostSide) finish(name string, mode fs.FileMode, when time.Time) error {
	if mode != 0 {
		if err := h.c.Chmod(name, mode); err != nil {
			return err
		}
	}
	return h.c.Chtimes(name, when, when)
}

func (h hostSide) real(name string) (string, error) { return h.c.RealPath(name) }

// step is a file or folder that may have to be copied.
type step struct {
	Entry
	rel   string   // below both folders, always with /
	old   *Entry   // what is there
	above []string // the real folders of the links that lead to it
}

// direct is a copy to or from one host.
type direct struct {
	ctx      context.Context
	from, to side
	src, dst string

	mu      sync.Mutex
	folders []step // that are new, those above first
	files   []step // that differ
	failed  []string
	lost    error
	count   int // of what has failed
}

func (d *direct) fail(rel string, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if errors.Is(err, sftp.ErrSSHFxConnectionLost) || errors.Is(err, sftp.ErrSSHFxNoConnection) {
		d.lost = err
	}
	if d.count++; d.count <= mostErrors {
		d.failed = append(d.failed, rel+": "+reason(err))
	}
}

func (d *direct) ended() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.lost != nil || d.ctx.Err() != nil
}

// reason is an error without the path.
func reason(err error) string {
	var in *fs.PathError
	var of *sftp.StatusError
	switch {
	case errors.Is(err, fs.ErrPermission):
		return i18n.T("no permission")
	case errors.Is(err, fs.ErrNotExist):
		return i18n.T("not there any more")
	case errors.As(err, &in):
		return in.Err.Error()
	case errors.As(err, &of) && of.FxCode() == sftp.ErrSSHFxFailure:
		return i18n.T("the host refuses it without a reason, its disk may be full")
	}
	return err.Error()
}

// each does something with all steps, a few at once.
func (d *direct) each(steps []step, do func(step)) {
	slots := make(chan struct{}, filesAtOnce)
	var wg sync.WaitGroup
	for _, s := range steps {
		if slots <- struct{}{}; d.ended() {
			break
		}
		wg.Go(func() { do(s); <-slots })
	}
	wg.Wait()
}

func (d *direct) paths(rel string) (src, dst string) {
	if rel == "" || rel == "." {
		return d.src, d.dst
	}
	if _, here := d.from.(localSide); here {
		return filepath.Join(d.src, filepath.FromSlash(rel)), path.Join(d.dst, rel)
	}
	return path.Join(d.src, rel), filepath.Join(d.dst, filepath.FromSlash(rel))
}

// look finds out what differs, one level of folders after the other.
func (d *direct) look(names []string) {
	level := []step{{Dir: true, old: &Entry{Dir: true}}}
	for len(level) > 0 && !d.ended() {
		var next []step
		d.each(level, func(s step) {
			below := d.open(s, names)
			d.mu.Lock()
			defer d.mu.Unlock()
			next = append(next, below...)
		})
		slices.SortFunc(next, func(a, b step) int { return strings.Compare(a.rel, b.rel) })
		for _, s := range next {
			if s.old == nil {
				d.folders = append(d.folders, s)
			}
		}
		level, names = next, nil
	}
	slices.SortFunc(d.files, func(a, b step) int { return strings.Compare(a.rel, b.rel) })
}

// open compares a folder with the one at the target, and returns the folders in it.
func (d *direct) open(s step, names []string) (folders []step) {
	src, dst := d.paths(s.rel)
	if s.Link { // a link can lead back to a folder that it is in
		in, err := d.from.real(src)
		above := s.above
		if err == nil {
			up, _ := d.paths(path.Dir(s.rel))
			up, err = d.from.real(up)
			above = append(slices.Clip(above), up)
		}
		if err == nil && (len(above) > mostLinks || slices.ContainsFunc(above, func(a string) bool { return within(a, in) })) {
			err = i18n.Error("this link leads back to a folder above it")
		}
		if err != nil {
			d.fail(s.rel, err)
			return nil
		}
		s.above = append(slices.Clip(s.above), in)
	}
	list, err := d.from.List(d.ctx, src)
	if err != nil {
		d.fail(cmpName(s.rel, src), err)
		return nil
	}
	there := map[string]Entry{}
	if s.old != nil {
		old, err := d.to.List(d.ctx, dst)
		if err != nil {
			d.fail(cmpName(s.rel, dst), err)
			return nil
		}
		for _, e := range old {
			there[e.Name] = e
		}
	}
	for _, name := range names {
		if !slices.ContainsFunc(list, func(e Entry) bool { return e.Name == name }) {
			d.fail(name, fs.ErrNotExist)
		}
	}
	for _, e := range list {
		if names != nil && !slices.Contains(names, e.Name) {
			continue
		}
		next := step{Entry: e, rel: path.Join(s.rel, e.Name), above: s.above}
		if old, ok := there[e.Name]; ok {
			next.old = &old
		}
		if _, here := d.to.(localSide); here && !fits(e.Name, runtime.GOOS) {
			d.fail(next.rel, i18n.Error("this computer does not allow such a name"))
			continue
		}
		switch {
		case !e.Dir && !e.Mode.IsRegular():
			d.fail(next.rel, i18n.Error("this is not a file"))
		case next.old != nil && e.Dir && !next.old.Dir:
			d.fail(next.rel, i18n.Error("this is not a folder there"))
		case next.old != nil && !e.Dir && !next.old.Mode.IsRegular():
			d.fail(next.rel, i18n.Error("this is not a file there"))
		case e.Dir:
			folders = append(folders, next)
		case next.old == nil || !e.Same(*next.old):
			d.mu.Lock()
			d.files = append(d.files, next)
			d.mu.Unlock()
		}
	}
	return folders
}

// within reports whether a folder is another one or somewhere below it.
func within(dir, other string) bool {
	other = strings.TrimRight(other, `/\`)
	rest, ok := strings.CutPrefix(dir, other)
	return ok && (rest == "" || os.IsPathSeparator(rest[0]) || rest[0] == '/')
}

func cmpName(rel, full string) string {
	if rel == "" {
		return full
	}
	return rel
}

// fits reports whether a name from a host is only a name on this computer.
func fits(name, system string) bool {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
		return false
	}
	if system != "windows" {
		return true
	}
	// Windows would take "x:y" for a part of x, and drops a dot or a space at the end.
	return !strings.ContainsFunc(name, func(r rune) bool { return r < ' ' || strings.ContainsRune(`\:*?"<>|`, r) }) &&
		!strings.HasSuffix(name, ".") && !strings.HasSuffix(name, " ") && filepath.IsLocal(name)
}

// mode is what a new file gets: nothing if Windows is at one of the ends, which has no such rights.
func mode(e Entry) fs.FileMode {
	if runtime.GOOS == "windows" {
		return 0
	}
	return e.Mode.Perm()
}

// copy does what look has found.
func (d *direct) copy(tell func(string)) {
	for _, s := range d.folders {
		if d.ended() {
			return
		}
		_, dst := d.paths(s.rel)
		rights := mode(s.Entry) | 0o700 // until all is in it
		if rights == 0o700 {
			rights = 0o755
		}
		if err := d.to.mkdir(dst, rights); err != nil {
			d.fail(s.rel, err)
		}
	}
	var all, done atomic.Int64
	for _, s := range d.files {
		all.Add(s.Size)
	}
	w := &progress{tell: tell}
	var mu sync.Mutex
	count := func(n int) {
		now := done.Add(int64(n))
		mu.Lock()
		defer mu.Unlock()
		w.reached(int(min(100, now*100/max(1, all.Load()))))
	}
	d.each(d.files, func(s step) {
		if err := d.file(s, count); err != nil && d.ctx.Err() == nil {
			d.fail(s.rel, err)
		}
	})
	for _, s := range slices.Backward(d.folders) { // the time of a folder changes with what it gets
		if d.ended() {
			return
		}
		_, dst := d.paths(s.rel)
		_ = d.to.finish(dst, mode(s.Entry), s.Time) // mkdir has said why, or it has the time of today
	}
}

func (d *direct) file(s step, count func(int)) (err error) {
	src, dst := d.paths(s.rel)
	in, err := d.from.open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := d.to.create(dst, mode(s.Entry), s.old)
	if err != nil {
		return err
	}
	err = in.into(out, count)
	if closed := out.Close(); err == nil {
		err = closed
	}
	if err != nil {
		return err
	}
	// Only now, so that half a file never looks like the whole one.
	return d.to.finish(dst, 0, s.Time)
}

// direct connects to the host and looks at both sides.
func (s *Session) direct(ctx context.Context, p Plan, do func(*direct)) (d *direct, err error) {
	r := s.On(p.Target)
	l := &link{} // one of its own, because the other one answers only one question at a time
	if err := r.open(ctx, l); err != nil {
		return nil, err
	}
	stop := sync.OnceFunc(l.stop)
	defer stop()
	defer context.AfterFunc(ctx, stop)()
	host := hostSide{Remote: r, c: l.client}
	d = &direct{ctx: ctx, from: localSide{}, to: host, src: p.Job.From, dst: p.Job.To}
	if !p.Job.Up {
		d.from, d.to, d.dst = host, localSide{}, p.Into
	}
	d.look(p.Names)
	if !d.ended() {
		do(d)
	}
	return d, nil
}

func (s *Session) copyDirect(ctx context.Context, p Plan, tell func(string)) fleet.Result {
	d, err := s.direct(ctx, p, func(d *direct) { d.copy(tell) })
	return d.result(ctx, p.Host, err)
}

func (d *direct) result(ctx context.Context, host string, err error) fleet.Result {
	out := fleet.Result{Host: host, State: fleet.Done}
	switch {
	case ctx.Err() != nil:
		out.State = fleet.Stopped
	case err != nil:
		out.State, out.Reason = fleet.Disconnected, err.Error()
	case d.lost != nil:
		out.State, out.Reason = fleet.Disconnected, i18n.T("the host has closed the connection")
	case d.count > 0:
		if more := d.count - len(d.failed); more > 0 {
			d.failed = append(d.failed, i18n.Tf("and %d more", more))
		}
		out.State, out.Code = fleet.Failed, 1
		out.Output = fleet.Said([]byte(strings.Join(d.failed, "\n")))
	}
	return out
}

func (s *Session) tryDirect(ctx context.Context, p Plan) Trial {
	t := Trial{Host: p.Host}
	d, err := s.direct(ctx, p, func(*direct) {})
	if got := d.result(ctx, p.Host, err); got.State != fleet.Done {
		if t.Err = got.Reason; t.Err == "" {
			t.Err, _, _ = strings.Cut(got.Text, "\n")
		}
		return t
	}
	for _, f := range d.files {
		t.Changes = append(t.Changes, Change{Path: f.rel, New: f.old == nil})
	}
	return t
}
