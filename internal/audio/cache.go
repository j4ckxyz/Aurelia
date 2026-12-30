// Package audio plays tracks: it downloads them into a cache on disk as
// they play, decodes FLAC and MP3 in Go, resamples to the device's rate and
// feeds the sound card, one track after the other without a gap.
package audio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// ErrAborted is what a File blocked on data not downloaded yet returns
// once it is aborted.
var ErrAborted = errors.New("audio: aborted")

// Cache keeps the files of tracks on disk, downloading each once. A file
// can be read while it downloads: reads wait for the bytes they need. A
// nil Cache holds nothing, and opens nothing.
type Cache struct {
	dir    string
	client *http.Client

	mu       sync.Mutex
	entries  map[string]*entry
	maxBytes int64
	seq      int
}

// NewCache returns a cache of at most maxBytes in dir.
func NewCache(dir string, maxBytes int64, client *http.Client) (*Cache, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	// Downloads that a crash or a quit cut short.
	if parts, _ := filepath.Glob(filepath.Join(dir, "*.part")); len(parts) > 0 {
		for _, p := range parts {
			os.Remove(p)
		}
	}
	if client == nil {
		client = http.DefaultClient
	}
	return &Cache{dir: dir, client: client, entries: map[string]*entry{}, maxBytes: maxBytes}, nil
}

// SetMaxBytes changes the size the cache is kept under.
func (c *Cache) SetMaxBytes(n int64) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.maxBytes = n
	c.mu.Unlock()
	go c.evict()
}

// entry is a file of the cache that is open, downloading or not.
type entry struct {
	c    *Cache
	key  string
	path string
	part string // where it downloads, a name of its own

	mu   sync.Mutex
	cond *sync.Cond
	f    *os.File // read with ReadAt, under mu
	n    int64    // bytes on disk
	size int64    // of the whole file, -1 until known
	done bool
	err  error
	// A paced download keeps only so far ahead of what is read: ahead of
	// a song of dur, as far as reach, the furthest a read has asked for.
	ahead, dur time.Duration
	reach      int64

	refs    int  // under c.mu
	dropped bool // under c.mu
	cancel  context.CancelFunc
}

// Open returns the file of key, starting its download with the request
// that newRequest makes unless the cache has it. It never blocks on the
// network: reads do.
func (c *Cache) Open(key string, newRequest func(ctx context.Context) (*http.Request, error)) (*File, error) {
	return c.OpenPaced(key, newRequest, 0, 0)
}

// OpenPaced is Open, but for a download that keeps only ahead of the
// song, of dur, ahead of where it is read: over a slow link, a song
// taken whole as fast as it comes holds up all else on it.
func (c *Cache) OpenPaced(key string, newRequest func(ctx context.Context) (*http.Request, error), ahead, dur time.Duration) (*File, error) {
	if c == nil {
		return nil, errors.New("audio: there is nowhere to keep songs")
	}
	key = safeKey(key)
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.entries[key]; e != nil {
		e.refs++
		return &File{e: e}, nil
	}
	e := &entry{c: c, key: key, path: filepath.Join(c.dir, key+".audio"), size: -1, refs: 1, ahead: ahead, dur: dur}
	e.cond = sync.NewCond(&e.mu)
	if f, err := os.Open(e.path); err == nil {
		if st, err := f.Stat(); err == nil && st.Size() > 0 {
			e.f, e.n, e.size, e.done = f, st.Size(), st.Size(), true
			now := time.Now()
			os.Chtimes(e.path, now, now) // the cache drops the files opened longest ago
			c.entries[key] = e
			return &File{e: e}, nil
		}
		f.Close()
	}
	c.seq++
	e.part = fmt.Sprintf("%s.%d.part", e.path, c.seq)
	w, err := os.Create(e.part)
	if err != nil {
		return nil, err
	}
	r, err := os.Open(e.part)
	if err != nil {
		w.Close()
		return nil, err
	}
	e.f = r
	ctx, cancel := context.WithCancel(context.Background())
	e.cancel = cancel
	c.entries[key] = e
	go e.download(ctx, w, newRequest)
	return &File{e: e}, nil
}

// Has reports whether the cache holds the whole file of key.
func (c *Cache) Has(key string) bool {
	if c == nil {
		return false
	}
	key = safeKey(key)
	c.mu.Lock()
	e := c.entries[key]
	c.mu.Unlock()
	if e != nil {
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.done && e.err == nil
	}
	st, err := os.Stat(filepath.Join(c.dir, key+".audio"))
	return err == nil && st.Size() > 0
}

func (e *entry) download(ctx context.Context, w *os.File, newRequest func(context.Context) (*http.Request, error)) {
	err := e.fetch(ctx, w, newRequest)
	w.Close()
	e.mu.Lock()
	if err == nil {
		// The file takes its name once whole. Windows renames no open
		// file: close it, and open it again under its name.
		e.f.Close()
		if err = os.Rename(e.part, e.path); err == nil {
			e.f, err = os.Open(e.path)
		}
		if err != nil {
			e.f = nil
		}
	}
	if err != nil {
		e.err = err
		os.Remove(e.part)
	} else {
		e.size = e.n
	}
	e.done = true
	e.cond.Broadcast()
	e.mu.Unlock()
	if err == nil {
		e.c.evict()
	}
}

// fetch downloads the file onto w. Where the connection is cut it asks for
// the rest, as long as the server knows how long the file is.
func (e *entry) fetch(ctx context.Context, w *os.File, newRequest func(context.Context) (*http.Request, error)) error {
	resp, err := e.ask(ctx, newRequest, "")
	if err != nil {
		return err
	}
	size, etag := resp.ContentLength, resp.Header.Get("Etag")
	if size > 0 {
		e.mu.Lock()
		e.size = size
		e.cond.Broadcast()
		e.mu.Unlock()
	}
	pace := e.pace()
	if pace > 0 {
		// Waits for reads end as the download is let go.
		stop := context.AfterFunc(ctx, func() {
			e.mu.Lock()
			e.cond.Broadcast()
			e.mu.Unlock()
		})
		defer stop()
	}
	for fails := 0; ; {
		before := e.have()
		werr, rerr := e.take(ctx, w, resp.Body, pace)
		resp.Body.Close()
		if werr != nil {
			return werr
		}
		if rerr == nil || size > 0 && e.have() == size {
			break // whole, however the connection ended
		}
		if e.have() > before {
			fails = 0
		}
		// The rest, from where it was cut; asked again after a while, and
		// a longer one, until something comes.
		for resp = nil; resp == nil; {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if size <= 0 || fails >= len(resumeWaits) {
				return &cutError{rerr}
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(resumeWaits[fails]):
			}
			fails++
			var refused *answerError
			if resp, err = e.rest(ctx, newRequest, size, etag); errors.As(err, &refused) && refused.final() {
				return &cutError{err}
			} else if err != nil {
				rerr = err
			}
		}
	}
	if e.have() == 0 {
		return errors.New("audio: the server sent an empty file")
	}
	return nil
}

// resumeWaits are how long a download that was cut waits before each time
// it asks for the rest: half a minute in all, in which a Wi-Fi network
// changes for another and a server restarts.
var resumeWaits = []time.Duration{200 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second}

// cutError is a download that ended before the file did. It is no
// io.ErrUnexpectedEOF, which decoders take for the end of a song.
type cutError struct{ err error }

func (e *cutError) Error() string {
	return "The connection was cut, and the rest of the song did not come (" + e.err.Error() + ")."
}

// Unwrap gives what stopped asking for the rest, as a server that is gone:
// what cut the connection before says less than the above.
func (e *cutError) Unwrap() error {
	var asked *url.Error
	if errors.As(e.err, &asked) {
		return e.err
	}
	return nil
}

// answerError is an answer that is not the file.
type answerError struct {
	code   int
	status string
}

func (e *answerError) Error() string { return "audio: the server answered " + e.status }

// final reports whether asking again gives the same: the server refused,
// rather than being in trouble or asked too often.
func (e *answerError) final() bool {
	return e.code >= 400 && e.code < 500 && e.code != http.StatusRequestTimeout && e.code != http.StatusTooManyRequests
}

func (e *entry) have() int64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.n
}

// ask sends the request for the file, or for the range of it named.
func (e *entry) ask(ctx context.Context, newRequest func(context.Context) (*http.Request, error), bytes string) (*http.Response, error) {
	req, err := newRequest(ctx)
	if err != nil {
		return nil, err
	}
	if bytes != "" {
		req.Header.Set("Range", bytes)
	}
	resp, err := e.c.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		resp.Body.Close()
		return nil, &answerError{resp.StatusCode, resp.Status}
	}
	return resp, nil
}

// rest asks for what is missing of a file of size bytes, and makes sure
// that what comes continues what is here.
func (e *entry) rest(ctx context.Context, newRequest func(context.Context) (*http.Request, error), size int64, etag string) (*http.Response, error) {
	have := e.have()
	resp, err := e.ask(ctx, newRequest, fmt.Sprintf("bytes=%d-", have))
	if err != nil {
		return nil, err
	}
	other := etag != "" && resp.Header.Get("Etag") != "" && resp.Header.Get("Etag") != etag
	switch {
	case other:
	case resp.StatusCode == http.StatusPartialContent:
		if resp.Header.Get("Content-Range") == fmt.Sprintf("bytes %d-%d/%d", have, size-1, size) {
			return resp, nil
		}
	case resp.ContentLength == size:
		// All of it once more: what is here already is passed over.
		if _, err := io.CopyN(io.Discard, resp.Body, have); err != nil {
			resp.Body.Close()
			return nil, err
		}
		return resp, nil
	}
	resp.Body.Close()
	return nil, &answerError{http.StatusRequestedRangeNotSatisfiable, "with another file than the one it began"}
}

// take writes what comes of body to the file, no further ahead of what is
// read than pace. It tells apart what failed: the disk, or the download.
func (e *entry) take(ctx context.Context, w *os.File, body io.Reader, pace int64) (werr, rerr error) {
	buf := make([]byte, 64<<10)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return werr, nil
			}
			e.mu.Lock()
			e.n += int64(n)
			e.cond.Broadcast()
			for pace > 0 && e.n-e.reach > pace && ctx.Err() == nil {
				e.cond.Wait()
			}
			e.mu.Unlock()
		}
		if err == io.EOF {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

// pace is how many bytes a paced download keeps ahead of what is read,
// 0 for one that is not.
func (e *entry) pace() int64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ahead <= 0 {
		return 0
	}
	const least = 256 << 10
	if e.size <= 0 || e.dur <= 0 {
		return 4 << 20
	}
	return max(least, int64(float64(e.size)*e.ahead.Seconds()/e.dur.Seconds()))
}

// release drops a reference. A download nobody reads any more stops, a
// while after: a song closed to be opened again at once, as one played
// again from another place, goes on downloading where it was.
func (e *entry) release() {
	c := e.c
	c.mu.Lock()
	e.refs--
	if e.refs > 0 {
		c.mu.Unlock()
		return
	}
	e.mu.Lock()
	whole := e.done
	e.mu.Unlock()
	if !whole && keepUnread > 0 {
		c.mu.Unlock()
		time.AfterFunc(keepUnread, func() {
			c.mu.Lock()
			if e.refs > 0 {
				c.mu.Unlock()
				return
			}
			e.drop()
		})
		return
	}
	e.drop()
}

// dropIdle lets go at once of the downloads nobody reads, which go on
// a while otherwise: as the cache is done with. It returns once their
// downloads have ended, and with them their part files are gone.
func (c *Cache) dropIdle() {
	var dropped []*entry
	for {
		c.mu.Lock()
		var idle *entry
		for _, e := range c.entries {
			if e.refs == 0 {
				idle = e
				break
			}
		}
		if idle == nil {
			c.mu.Unlock()
			break
		}
		dropped = append(dropped, idle)
		idle.drop()
	}
	for _, e := range dropped {
		e.mu.Lock()
		for e.cancel != nil && !e.done {
			e.cond.Wait()
		}
		e.mu.Unlock()
	}
}

// keepUnread is how long a download goes on unread.
var keepUnread = 20 * time.Second

// drop lets an entry nobody reads go: its download stops, its file
// closes. The caller holds c.mu, which drop unlocks.
func (e *entry) drop() {
	c := e.c
	if e.dropped {
		c.mu.Unlock()
		return
	}
	e.dropped = true
	if c.entries[e.key] == e {
		delete(c.entries, e.key)
	}
	c.mu.Unlock()
	if e.cancel != nil {
		e.cancel() // download removes the part file if it was not whole
	}
	e.mu.Lock()
	if e.done && e.f != nil {
		e.f.Close()
		e.f = nil
	} else if !e.done {
		// The download goroutine closes nothing of ours: wait for it to
		// end, then close the reader.
		go func() {
			e.mu.Lock()
			for !e.done {
				e.cond.Wait()
			}
			if e.f != nil {
				e.f.Close()
				e.f = nil
			}
			e.mu.Unlock()
		}()
	}
	e.mu.Unlock()
}

// evict removes the files opened longest ago until the cache fits.
func (c *Cache) evict() {
	c.mu.Lock()
	limit := c.maxBytes
	c.mu.Unlock()
	if limit <= 0 {
		return
	}
	des, err := os.ReadDir(c.dir)
	if err != nil {
		return
	}
	type file struct {
		name string
		size int64
		at   time.Time
	}
	var files []file
	var total int64
	for _, de := range des {
		if !strings.HasSuffix(de.Name(), ".audio") {
			continue
		}
		info, err := de.Info()
		if err != nil {
			continue
		}
		files = append(files, file{de.Name(), info.Size(), info.ModTime()})
		total += info.Size()
	}
	if total <= limit {
		return
	}
	sort.Slice(files, func(i, j int) bool { return files[i].at.Before(files[j].at) })
	for _, f := range files {
		if total <= limit {
			break
		}
		key := strings.TrimSuffix(f.name, ".audio")
		c.mu.Lock()
		_, open := c.entries[key]
		c.mu.Unlock()
		if open {
			continue
		}
		if os.Remove(filepath.Join(c.dir, f.name)) == nil {
			total -= f.size
		}
	}
}

// Size returns the bytes the cache holds on disk.
func (c *Cache) Size() int64 {
	if c == nil {
		return 0
	}
	des, _ := os.ReadDir(c.dir)
	var total int64
	for _, de := range des {
		if info, err := de.Info(); err == nil {
			total += info.Size()
		}
	}
	return total
}

// Clear removes every file that is not open.
func (c *Cache) Clear() {
	if c == nil {
		return
	}
	des, _ := os.ReadDir(c.dir)
	for _, de := range des {
		if !strings.HasSuffix(de.Name(), ".audio") {
			continue
		}
		key := strings.TrimSuffix(de.Name(), ".audio")
		c.mu.Lock()
		_, open := c.entries[key]
		c.mu.Unlock()
		if !open {
			os.Remove(filepath.Join(c.dir, de.Name()))
		}
	}
}

func safeKey(key string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			return r
		}
		return '_'
	}, key)
}

// File reads a file of the cache, waiting for what is not downloaded yet.
// It is an io.ReadSeeker for one goroutine; Abort and Progress are safe
// from others.
type File struct {
	e   *entry
	off int64
	xor func(p []byte, off int64)

	// under e.mu
	aborted bool
	closed  bool
}

func (f *File) Read(p []byte) (int, error) {
	e := f.e
	e.mu.Lock()
	defer e.mu.Unlock()
	if r := f.off + int64(len(p)); r > e.reach {
		// A paced download goes on as far ahead of this.
		e.reach = r
		e.cond.Broadcast()
	}
	for f.off >= e.n && !e.done && !f.aborted {
		e.cond.Wait()
	}
	if f.aborted {
		return 0, ErrAborted
	}
	if f.off >= e.n {
		if e.err != nil {
			return 0, e.err
		}
		return 0, io.EOF
	}
	if e.f == nil {
		return 0, os.ErrClosed
	}
	if max := e.n - f.off; int64(len(p)) > max {
		p = p[:max]
	}
	n, err := e.f.ReadAt(p, f.off)
	if f.xor != nil && n > 0 {
		f.xor(p[:n], f.off)
	}
	f.off += int64(n)
	if err == io.EOF && n > 0 {
		err = nil
	}
	return n, err
}

// Decrypt makes Read undo a stream cipher the file is kept in: xor is
// given what was read and where in the file it begins. The cache keeps
// the file as it was downloaded.
func (f *File) Decrypt(xor func(p []byte, off int64)) { f.xor = xor }

// Seek moves the place of the next Read. Seeking from the end waits for
// the size of the file, which a transcoded one has only once whole.
func (f *File) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		offset += f.off
	case io.SeekEnd:
		size, err := f.Size()
		if err != nil {
			return 0, err
		}
		offset += size
	default:
		return 0, errors.New("audio: invalid whence")
	}
	if offset < 0 {
		return 0, errors.New("audio: negative position")
	}
	f.off = offset
	return offset, nil
}

// Size returns the size of the whole file, waiting until it is known.
func (f *File) Size() (int64, error) {
	e := f.e
	e.mu.Lock()
	defer e.mu.Unlock()
	for e.size < 0 && !e.done && !f.aborted {
		e.cond.Wait()
	}
	if f.aborted {
		return 0, ErrAborted
	}
	if e.size < 0 {
		if e.err != nil {
			return 0, e.err
		}
		return e.n, nil
	}
	return e.size, nil
}

// failure returns why the download of the file ended early, nil while it
// goes on and once the file is whole.
func (f *File) failure() error {
	f.e.mu.Lock()
	defer f.e.mu.Unlock()
	return f.e.err
}

// Progress returns the bytes downloaded and the size of the file, -1
// while unknown, without waiting.
func (f *File) Progress() (have, size int64, done bool) {
	e := f.e
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.n, e.size, e.done
}

// Abort makes the reads waiting for data, and those to come, fail with
// ErrAborted.
func (f *File) Abort() {
	e := f.e
	e.mu.Lock()
	f.aborted = true
	e.cond.Broadcast()
	e.mu.Unlock()
}

// Resume undoes Abort.
func (f *File) Resume() {
	e := f.e
	e.mu.Lock()
	if !f.closed {
		f.aborted = false
	}
	e.mu.Unlock()
}

// Close releases the file. A download no file reads any more stops.
func (f *File) Close() error {
	e := f.e
	e.mu.Lock()
	if f.closed {
		e.mu.Unlock()
		return nil
	}
	f.closed, f.aborted = true, true
	e.cond.Broadcast()
	e.mu.Unlock()
	e.release()
	return nil
}

// Wait blocks until the whole file is downloaded, and returns why it
// could not be.
func (f *File) Wait() error {
	e := f.e
	e.mu.Lock()
	defer e.mu.Unlock()
	for !e.done && !f.aborted {
		e.cond.Wait()
	}
	if f.aborted && !e.done {
		return ErrAborted
	}
	return e.err
}

// Path returns where the whole file of key is, "" when the cache does not
// hold it.
func (c *Cache) Path(key string) string {
	if c == nil {
		return ""
	}
	key = safeKey(key)
	if !c.Has(key) {
		return ""
	}
	return filepath.Join(c.dir, key+".audio")
}

// Keys returns the keys of the whole files the cache holds.
func (c *Cache) Keys() []string {
	if c == nil {
		return nil
	}
	des, _ := os.ReadDir(c.dir)
	var keys []string
	for _, de := range des {
		if name, ok := strings.CutSuffix(de.Name(), ".audio"); ok {
			keys = append(keys, name)
		}
	}
	return keys
}

// Import copies the file at path into the cache as the whole file of
// key, as a song the other cache already downloaded.
func (c *Cache) Import(key, path string) error {
	key = safeKey(key)
	src, err := os.Open(path)
	if err != nil {
		return err
	}
	defer src.Close()
	c.mu.Lock()
	c.seq++
	tmp := filepath.Join(c.dir, fmt.Sprintf("%s.audio.%d.part", key, c.seq))
	c.mu.Unlock()
	dst, err := os.Create(tmp)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, filepath.Join(c.dir, key+".audio"))
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// Remove deletes the file of key. A file being read stays until it is
// closed, on systems that delete open files; elsewhere Remove fails.
func (c *Cache) Remove(key string) error {
	err := os.Remove(filepath.Join(c.dir, safeKey(key)+".audio"))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
