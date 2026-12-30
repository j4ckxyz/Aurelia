// Package images keeps the pictures of albums and artists, in memory and
// on disk.
package images

import (
	"bytes"
	"container/list"
	"fmt"
	"image"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
)

// Cache gives the view the pictures it shows, at once when it has
// them: decoded in memory for those shown lately, as files on disk for
// all it ever fetched, and from the server otherwise. The view asks in
// every frame for what it shows and draws a placeholder for what is not
// there yet; the cache loads on other goroutines and asks for a frame
// when a picture is in.
type Cache struct {
	dir string
	// pinDir holds the pictures of what is downloaded for offline,
	// which the cache's limit does not remove.
	pinDir string
	// MaxDisk is the room the pictures of dir may take; those shown
	// longest ago make room.
	MaxDisk atomic.Int64
	written atomic.Int64 // since the disk was last trimmed
	client  *http.Client
	// post runs a function on the interface's goroutine and draws a
	// frame.
	post func(func())

	// frame counts the frames, to tell what shows now. The interface's
	// goroutine counts; the loaders read.
	frame atomic.Uint64

	// On the interface's goroutine only.
	settling bool // a settle is due
	Mem      map[string]*list.Element
	lru      *list.List // of *memImage, the last shown first
	MemBytes int64
	maxBytes int64
	failed   map[string]time.Time

	// Shared with the loaders.
	mu sync.Mutex
	// tokens meter the pictures decoded: a page's worth at once, then so
	// many a second. The renderer keeps what it drew for a while after,
	// so a fling through a whole library must not decode all it passes.
	tokens  float64
	refill  time.Time
	cond    *sync.Cond
	pending map[string]*imageReq
	stack   []*imageReq // the last asked is loaded first
	low     []*imageReq // what warms the disk, when nothing else waits
	started bool
}

// imageLoaders is how many pictures load at once; imageBurst how many
// may be decoded at once, as a page that opens, and imageRate how many a
// second after that, as a scroll that goes on.
const (
	imageLoaders = 4
	imageBurst   = 48
	imageRate    = 40
)

type memImage struct {
	key   string
	bmp   *ui.Bitmap
	bytes int64
	used  uint64 // the frame that last showed it
}

type imageReq struct {
	key, url string
	wanted   uint64 // the last frame that asked for it
	diskOnly bool   // fetch to disk, decode nothing
	pin      bool   // and keep in pinDir
}

func New(dir, pinDir string, maxBytes, maxDisk int64, post func(func())) *Cache {
	os.MkdirAll(dir, 0o755)
	ic := &Cache{
		dir: dir, pinDir: pinDir, post: post,
		// Over the app's transport, which keeps a connection for each
		// loader open between pictures, and goes through the proxy of
		// the settings.
		client: &http.Client{Timeout: 30 * time.Second},
		Mem:    map[string]*list.Element{}, lru: list.New(), maxBytes: maxBytes,
		failed: map[string]time.Time{}, pending: map[string]*imageReq{},
	}
	ic.cond = sync.NewCond(&ic.mu)
	ic.tokens, ic.refill = imageBurst, time.Now()
	ic.MaxDisk.Store(maxDisk)
	go ic.Trim()
	return ic
}

// Pin keeps a picture for good, as that of a downloaded song: copied from
// the cache when it is there, else fetched.
func (ic *Cache) Pin(key, url string) {
	pinned := filepath.Join(ic.pinDir, key+".jpg")
	if _, err := os.Stat(pinned); err == nil {
		return
	}
	if data, err := os.ReadFile(ic.path(key)); err == nil {
		os.MkdirAll(ic.pinDir, 0o755)
		os.WriteFile(pinned, data, 0o644)
		return
	}
	ic.mu.Lock()
	if req := ic.pending[key]; req != nil {
		req.pin = true
	} else {
		req = &imageReq{key: key, url: url, diskOnly: true, pin: true}
		ic.pending[key] = req
		ic.low = append(ic.low, req)
		ic.start()
		ic.cond.Signal()
	}
	ic.mu.Unlock()
}

// File returns where the picture of key is on disk, for what shows
// pictures outside the window, as the system's display of what plays. It
// returns "" while the picture is fetched, which it starts.
func (ic *Cache) File(key, url string) string {
	for _, path := range []string{ic.path(key), filepath.Join(ic.pinDir, key+".jpg")} {
		if info, err := os.Stat(path); err == nil && info.Size() > 0 {
			return path
		}
	}
	ic.Warm(key, url)
	return ""
}

// UnpinAll forgets the pictures kept for good.
func (ic *Cache) UnpinAll() {
	des, _ := os.ReadDir(ic.pinDir)
	for _, de := range des {
		os.Remove(filepath.Join(ic.pinDir, de.Name()))
	}
}

// Trim removes the pictures shown longest ago until those of dir fit
// MaxDisk.
func (ic *Cache) Trim() {
	ic.written.Store(0)
	limit := ic.MaxDisk.Load()
	des, err := os.ReadDir(ic.dir)
	if err != nil || limit <= 0 {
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
		if info, err := de.Info(); err == nil && !de.IsDir() {
			files = append(files, file{de.Name(), info.Size(), info.ModTime()})
			total += info.Size()
		}
	}
	if total <= limit {
		return
	}
	sort.Slice(files, func(i, j int) bool { return files[i].at.Before(files[j].at) })
	// Somewhat under the limit, so that the next pictures do not trim
	// again at once.
	for _, f := range files {
		if total <= limit*9/10 {
			break
		}
		if os.Remove(filepath.Join(ic.dir, f.name)) == nil {
			total -= f.size
		}
	}
}

// Get returns the picture of key, or nil while it loads from url. Call it
// in every frame that shows the picture: one no longer asked for is not
// loaded.
func (ic *Cache) Get(key, url string) *ui.Bitmap {
	if el, ok := ic.Mem[key]; ok {
		ic.lru.MoveToFront(el)
		m := el.Value.(*memImage)
		m.used = ic.frame.Load()
		return m.bmp
	}
	if at, bad := ic.failed[key]; bad {
		if time.Since(at) < 30*time.Second {
			return nil
		}
		delete(ic.failed, key)
	}
	now := ic.frame.Load()
	ic.mu.Lock()
	if req := ic.pending[key]; req != nil {
		req.wanted = now
		if req.diskOnly {
			// It was only warming the disk: now it is to show.
			req.diskOnly = false
			ic.stack = append(ic.stack, req)
			ic.cond.Signal()
		}
	} else {
		req = &imageReq{key: key, url: url, wanted: now}
		ic.pending[key] = req
		ic.stack = append(ic.stack, req)
		ic.start()
		ic.cond.Signal()
	}
	ic.mu.Unlock()
	return nil
}

// Warm fetches pictures to disk, behind everything the view asks for, so
// that they show at once later.
func (ic *Cache) Warm(key, url string) {
	if _, err := os.Stat(ic.path(key)); err == nil {
		return
	}
	ic.mu.Lock()
	if ic.pending[key] == nil {
		req := &imageReq{key: key, url: url, diskOnly: true}
		ic.pending[key] = req
		ic.low = append(ic.low, req)
		ic.start()
		ic.cond.Signal()
	}
	ic.mu.Unlock()
}

// start runs the loaders. The caller holds mu.
func (ic *Cache) start() {
	if ic.started {
		return
	}
	ic.started = true
	for range imageLoaders {
		go ic.loader()
	}
}

func (ic *Cache) path(key string) string { return filepath.Join(ic.dir, key+".jpg") }

func (ic *Cache) loader() {
	for {
		ic.mu.Lock()
		var req *imageReq
		for req == nil {
			switch {
			case len(ic.stack) > 0 && !ic.token():
				// Too many decoded lately: a moment, and then the
				// picture asked for last, which may be another by then.
				ic.mu.Unlock()
				time.Sleep(10 * time.Millisecond)
				ic.mu.Lock()
			case len(ic.stack) > 0:
				req = ic.stack[len(ic.stack)-1]
				ic.stack = ic.stack[:len(ic.stack)-1]
				if req.diskOnly {
					req = nil // a stale entry of one that warm made
				} else if req.wanted+2 < ic.frame.Load() {
					// Frames went by without it: it scrolled away before
					// its turn came. A picture decoded costs memory for a
					// while after it shows, so one nobody will see is not
					// worth loading. With no frames drawn, as while the
					// window waits for pictures, nothing grows old.
					delete(ic.pending, req.key)
					req = nil
					ic.tokens++ // not spent
				}
			case len(ic.low) > 0:
				req = ic.low[0]
				ic.low = ic.low[1:]
				if !req.diskOnly {
					req = nil // the view asked meanwhile: it is on the stack
				}
			default:
				ic.cond.Wait()
			}
		}
		diskOnly := req.diskOnly
		ic.mu.Unlock()

		bmp, size, err := ic.load(req, diskOnly)
		if diskOnly {
			ic.mu.Lock()
			// The view may have asked for it while it was fetched for
			// the disk alone: it is on the stack then, and loads from
			// the disk.
			if req.diskOnly {
				delete(ic.pending, req.key)
			}
			ic.mu.Unlock()
			continue
		}
		ic.post(func() {
			// It stays pending until the view can see how it ended, so
			// that no frame in between asks for it again.
			ic.mu.Lock()
			delete(ic.pending, req.key)
			ic.mu.Unlock()
			if err != nil || bmp == nil {
				ic.failed[req.key] = time.Now()
				return
			}
			ic.insert(req.key, bmp, size)
		})
	}
}

// token takes the leave to decode a picture, if there is one. The caller
// holds mu.
func (ic *Cache) token() bool {
	now := time.Now()
	ic.tokens = min(imageBurst, ic.tokens+now.Sub(ic.refill).Seconds()*imageRate)
	ic.refill = now
	if ic.tokens < 1 {
		return false
	}
	ic.tokens--
	return true
}

// load reads a picture from the disk, or from the server into the disk.
func (ic *Cache) load(req *imageReq, diskOnly bool) (*ui.Bitmap, int64, error) {
	path := ic.path(req.key)
	pinned := filepath.Join(ic.pinDir, req.key+".jpg")
	data, err := os.ReadFile(path)
	if err == nil {
		// Shown again: it is the last the cache removes. Once a day is
		// often enough to tell.
		if info, serr := os.Stat(path); serr == nil && time.Since(info.ModTime()) > 24*time.Hour {
			now := time.Now()
			os.Chtimes(path, now, now)
		}
	} else if data, err = os.ReadFile(pinned); err != nil {
		if diskOnly {
			// Fetching ahead is a courtesy: slowly, so that the server
			// and the pictures the view waits for are not held up.
			time.Sleep(60 * time.Millisecond)
		}
		resp, err := ic.client.Get(req.url)
		if err != nil {
			return nil, 0, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10)) // so that the connection serves again
			return nil, 0, fmt.Errorf("image: the server answered %s", resp.Status)
		}
		if data, err = io.ReadAll(io.LimitReader(resp.Body, 16<<20)); err != nil {
			return nil, 0, err
		}
		tmp := path + ".tmp"
		if os.WriteFile(tmp, data, 0o644) == nil {
			os.Rename(tmp, path)
		}
		if ic.written.Add(1) >= 200 {
			go ic.Trim()
		}
	}
	ic.mu.Lock()
	pin := req.pin
	ic.mu.Unlock()
	if pin {
		if _, err := os.Stat(pinned); err != nil {
			os.MkdirAll(ic.pinDir, 0o755)
			os.WriteFile(pinned, data, 0o644)
		}
	}
	if diskOnly {
		return nil, 0, nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		os.Remove(path) // not a picture: fetched again later
		return nil, 0, err
	}
	b := img.Bounds()
	return ui.NewBitmap(img), int64(b.Dx()) * int64(b.Dy()) * 4, nil
}

// insert keeps a picture in memory, and drops those shown longest ago
// beyond the cache's size.
func (ic *Cache) insert(key string, bmp *ui.Bitmap, size int64) {
	if _, ok := ic.Mem[key]; ok {
		return
	}
	ic.Mem[key] = ic.lru.PushFront(&memImage{key: key, bmp: bmp, bytes: size, used: ic.frame.Load()})
	ic.MemBytes += size
	ic.shrink(2)
	// What a scroll left behind goes once the pictures have stopped
	// coming, without a frame drawn for it.
	if ic.MemBytes > ic.maxBytes && !ic.settling {
		ic.settling = true
		time.AfterFunc(time.Second, func() {
			ic.post(func() {
				ic.settling = false
				ic.shrink(0)
			})
		})
	}
}

// Tick tells the cache that a frame begins.
func (ic *Cache) Tick() { ic.frame.Add(1) }

// shrink drops the pictures shown longest ago beyond the cache's size,
// but none that the last frames showed, keep frames back: a window large
// enough to show more than the cache holds would otherwise load them
// again and again.
func (ic *Cache) shrink(keep uint64) {
	frame := ic.frame.Load()
	for ic.MemBytes > ic.maxBytes && ic.lru.Len() > 1 {
		el := ic.lru.Back()
		m := el.Value.(*memImage)
		if m.used+keep >= frame {
			break
		}
		ic.lru.Remove(el)
		delete(ic.Mem, m.key)
		ic.MemBytes -= m.bytes
	}
}

// DiskSize returns the bytes of the pictures on disk.
func (ic *Cache) DiskSize() int64 {
	des, _ := os.ReadDir(ic.dir)
	var total int64
	for _, de := range des {
		if info, err := de.Info(); err == nil {
			total += info.Size()
		}
	}
	return total
}

// Clear forgets every picture, in memory and on disk.
func (ic *Cache) Clear() {
	ic.Mem, ic.MemBytes = map[string]*list.Element{}, 0
	ic.lru.Init()
	des, _ := os.ReadDir(ic.dir)
	for _, de := range des {
		os.Remove(filepath.Join(ic.dir, de.Name()))
	}
}
