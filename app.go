package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"log"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"aurelia/internal/jellyfin"
	"aurelia/internal/library"
	"aurelia/internal/spotify"
	"aurelia/internal/theme"
)

// App is the state of the app. The view reads and changes it on the
// interface's goroutine; other goroutines change it through update.
type App struct {
	win *mygo.Window
	// mini is the small window of the record, nil when it is not out.
	mini     *mygo.Window
	dirs     dirs
	settings Settings
	router   *ui.Router
	scale    float64 // device pixels per point, for the size of pictures
	// silent keeps the sound card closed, as tests of the view do.
	silent   bool
	started  bool
	quitting bool

	themes *theme.Store
	// systemDark is the system's appearance, which "Match system"
	// follows.
	systemDark bool
	// appearance is what the system's own parts of the window (its
	// buttons, menus and dialogs) were last told to look like: the
	// theme's light or dark, or the system's.
	appearance mygo.ThemeSource
	// native is set in the app itself, where there is a system to draw
	// windows, menus and dialogs; tests have none.
	native bool
	// swiping follows two fingers on a trackpad, to go back or forward.
	swiping swipe
	// spatialHeard is whether the engine was last told to play spatial
	// audio.
	spatialHeard bool
	pal          *palette
	palFor       string // the theme the palette is of, and its appearance
	// editing is the theme being edited, which shows as it changes.
	editing *themeEditor

	images *imageCache
	// pictures, when set, draws the pictures in place of the server's,
	// as the screenshots of the README do.
	pictures func(id string) *ui.Bitmap
	// covers, when set, gives the pictures the record is made of.
	covers    func(id string) image.Image
	player    *player
	downloads *downloads
	// offline is set while the server does not answer.
	offline bool
	// system is what the system was last told plays, and when.
	system   nowPlaying
	told     string
	toldAt   time.Time
	toldFrom time.Duration

	// client is read by other goroutines through clientNow, and spot,
	// Spotify's in its place, through spotNow.
	mu     sync.Mutex
	client *jellyfin.Client
	spot   *spotify.Client
	// spotty is what is known of the user's Spotify beyond the library
	// (spotify.go).
	spotty spotState

	lib    *library.Library
	libGen int // counts the libraries shown, for what is derived of them
	// favGen counts the changes within a library: favorites, plays, and
	// songs fetched.
	favGen   int
	themeGen int // counts the readings of the themes
	syncing  bool
	progress library.Progress
	syncErr  string

	// The seek bar while it is dragged, and a volume, a balance and a
	// record's wear not saved yet.
	balanceDirty bool
	vinylDirty   bool
	// vinylKey is the song and settings vinylText says what plays from.
	vinylKey, vinylText string
	scrubbing           bool
	scrub               float64
	volumeDirty         bool

	// hiddenGen counts the albums taken out of "Jump back in".
	hiddenGen int
	// narrow is set while the window is too narrow to keep the sidebar,
	// and sidebarPeek shows it there all the same. The rest is of its
	// edge being dragged.
	narrow, sidebarPeek      bool
	sidebarFrom, sidebarDrag float32
	sidebarDirty             bool
	// stage is the full screen of the song playing.
	stage stage
	// browse is the genres and the decades of the library.
	browse facets
	// scrobble is what is told of the songs heard; lbDirty a change of its
	// settings not kept yet.
	scrobble scrobbleState
	lbDirty  bool
	// desk is what is shown outside the window.
	desk desktopState
	// prompt is a question the user answers.
	prompt promptState
	// picker finds a playlist to add songs to.
	picker pickerState
	// info is the dialog of a song's details.
	info infoState
	// share is the picture being made of a song or an album.
	share shareState
	// settingsScroll is how far the settings are scrolled.
	settingsScroll ui.ScrollState
	// eq is the equalizer's page.
	eq eqState
	// systemReduces is the system's own wish to reduce motion.
	systemReduces bool
	// output is the computer's outputs, to play on.
	output outputState
	// remote is the other devices of the user, to play on.
	remote remote
	// jam is listening together with others on the network (jam.go).
	jam jamState
	// tail is Tailscale, for Jams across a tailnet (tailnet.go).
	tail tailState
	// cursor is the marker the keys move over a page's items.
	cursor cursor
	// chosen is the songs chosen in the list of a page.
	chosen choice
	// lastIn is the page each section of the sidebar was left at.
	lastIn map[string]string

	sizes      cacheSizes
	updates    updates
	connection connection
	login      loginForm
	search     searchState
	pages      pageStates
	lyrics     lyricsState
	details    map[string]*detail // what the server tells of artists, by ID

	queueMu     sync.Mutex     // one writer of the queue's file at a time
	queueWrites sync.WaitGroup // the writes not done yet
	// queueSaved counts the queues saved, and queueWritten is the last
	// of them written: one written late never overwrites a newer one.
	queueSaved, queueWritten uint64
	queueRestored            bool

	// pending are the functions of update waiting for a frame, where no
	// window runs them.
	pendingMu sync.Mutex
	pending   []func()
}

func newApp(d dirs, silent bool) *App {
	a := &App{dirs: d, settings: loadSettings(d), router: ui.NewRouter("/home"), scale: 2, details: map[string]*detail{}, silent: silent}
	a.router.Transition = ui.TransitionNone // pages show at once
	a.pages.queueChosen = -1
	if err := a.setProxy(a.settings.Proxy); err != nil {
		log.Print("the proxy of the settings: ", err)
	}
	a.login.proxy, a.login.proxyShown = a.settings.Proxy, a.settings.Proxy != ""
	a.connection.proxy = a.settings.Proxy
	a.themes = theme.NewStore(d.themes())
	a.lib = library.Empty()
	a.images = newImageCache(d.images(), filepath.Join(d.downloads(), "art"), 12<<20, int64(a.settings.PictureCacheMB)<<20, a.update)
	a.player = newPlayer(a)
	a.downloads = newDownloads(a)
	if s := a.settings.Session; s != nil {
		a.client = jellyfin.New(*s)
	}
	if s := a.settings.Spotify; s != nil {
		a.spot = spotify.New(*s, a.keepSpotify)
	}
	a.resetJam()
	a.initTail()
	return a
}

// update runs fn on the interface's goroutine and draws a frame.
func (a *App) update(fn func()) {
	if a.win != nil {
		a.win.Update(func() {
			fn()
			if a.mini != nil {
				a.mini.Invalidate() // it shows the same state
			}
		})
		return
	}
	a.pendingMu.Lock()
	a.pending = append(a.pending, fn)
	a.pendingMu.Unlock()
}

// drain runs what update queued without a window, as tests do.
func (a *App) drain() {
	a.pendingMu.Lock()
	fns := a.pending
	a.pending = nil
	a.pendingMu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

// clientNow returns the server's client, nil when signed out, from any
// goroutine.
func (a *App) clientNow() *jellyfin.Client {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.client
}

func (a *App) setClient(c *jellyfin.Client) {
	a.mu.Lock()
	a.client = c
	a.mu.Unlock()
	a.listen() // for the orders of other devices, as this session
}

func (a *App) saveSettings() {
	if err := a.settings.save(a.dirs); err != nil {
		log.Print("saving the settings: ", err)
	}
}

// toasts are shown by the next frame, which has the context to show them.
var toasts []ui.Toast

func (a *App) toast(msg string) {
	toasts = append(toasts, ui.Toast{Title: msg})
	if a.win != nil {
		a.win.Invalidate()
	}
}

func (a *App) toastError(what string, err error) {
	t := ui.Toast{Title: what, Type: "error", Timeout: 6 * time.Second}
	if err != nil {
		t.Description = friendly(err)
	}
	toasts = append(toasts, t)
	if a.win != nil {
		a.win.Invalidate()
	}
}

// unreachable reports whether an error is of the network, not of the
// server: its name was not found, or nothing answered.
func unreachable(err error) bool {
	var dns *net.DNSError
	var op *net.OpError
	var timeout interface{ Timeout() bool }
	return errors.As(err, &dns) || errors.As(err, &op) || errors.Is(err, context.DeadlineExceeded) ||
		errors.As(err, &timeout) && timeout.Timeout()
}

// start loads what the last run kept and signs in.
func (a *App) start() {
	switch {
	case a.settings.Spotify != nil:
		a.openLibrary()
		a.spotifyStart()
		go func() {
			for range time.Tick(30 * time.Minute) {
				a.update(a.sync)
			}
		}()
	case a.settings.Session != nil:
		a.openLibrary()
		a.listen() // for the orders of other devices
		// And again now and then, for what is added while the app runs.
		go func() {
			for range time.Tick(30 * time.Minute) {
				a.update(a.sync)
			}
		}()
	case os.Getenv("JELLYFIN_URL") != "" && os.Getenv("JELLYFIN_USERNAME") != "":
		// Signing in from the environment, as development does.
		a.login.server, a.login.user, a.login.password = os.Getenv("JELLYFIN_URL"), os.Getenv("JELLYFIN_USERNAME"), os.Getenv("JELLYFIN_PASSWORD")
		a.signIn()
	}
}

// signedIn reports whether a session is open, of a server or of Spotify.
func (a *App) signedIn() bool { return a.settings.Session != nil || a.settings.Spotify != nil }

// account names the session open, for what is kept of it on disk: ""
// when there is none.
func (a *App) account() string {
	switch {
	case a.settings.Spotify != nil:
		return a.settings.Spotify.Key()
	case a.settings.Session != nil:
		return a.settings.Session.ServerID + "-" + a.settings.Session.UserID
	}
	return ""
}

// online reports whether there is a service to ask: a server, or
// Spotify.
func (a *App) online() bool { return a.clientNow() != nil || a.spotNow() != nil }

// isSpotify reports whether the library is Spotify's.
func (a *App) isSpotify() bool { return a.settings.Spotify != nil }

func deviceName() string {
	host, _ := os.Hostname()
	if host == "" {
		host = runtime.GOOS
	}
	return host
}

// signIn signs in with what the login form holds.
func (a *App) signIn() {
	f := &a.login
	if f.busy {
		return
	}
	// The proxy of the form carries the sign-in itself.
	if err := a.setProxy(f.proxy); err != nil {
		f.err = "Proxy: " + err.Error()
		return
	}
	a.settings.Proxy = strings.TrimSpace(f.proxy)
	a.connection.proxy = a.settings.Proxy
	a.saveSettings()
	f.busy, f.err = true, ""
	server, user, password := f.server, f.user, f.password
	deviceID := a.settings.DeviceID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		sess, err := jellyfin.Login(ctx, server, user, password, deviceID, deviceName())
		a.update(func() {
			f.busy = false
			if err != nil {
				f.err = friendly(err)
				// A server that cannot be reached at all may be one this
				// network blocks.
				if proxy.Load() == nil && unreachable(err) {
					f.err += " Where a network blocks the server, a proxy may reach it."
					f.proxyShown = true
				}
				return
			}
			f.password = ""
			a.settings.Session = sess
			a.saveSettings()
			a.setClient(jellyfin.New(*sess))
			a.router = ui.NewRouter("/home")
			a.router.Transition = ui.TransitionNone
			a.openLibrary()
		})
	}()
}

// signOut forgets the session, here and on the server.
func (a *App) signOut() {
	c := a.clientNow()
	a.stopJam()
	a.player.stop()
	a.setClient(nil)
	a.setSpot(nil)
	a.settings.Session = nil
	a.settings.Spotify = nil
	a.spotty = spotState{}
	a.queueRestored = false
	a.saveSettings()
	a.setLibrary(library.Empty())
	a.syncErr = ""
	if c != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			c.Logout(ctx)
		}()
	}
}

// openLibrary shows the library kept on disk, at once, and then reads the
// server's in the background.
func (a *App) openLibrary() {
	acct := a.account()
	if acct == "" {
		return
	}
	path := a.dirs.libraryFile(acct)
	go func() {
		l, err := library.Load(path)
		debug.FreeOSMemory() // what reading the file took
		a.update(func() {
			if err == nil && a.account() == acct {
				a.setLibrary(l)
			}
			a.sync()
		})
	}()
}

// sync reads the library from the server, unless it is being read.
func (a *App) sync() {
	c, sc := a.clientNow(), a.spotNow()
	acct := a.account()
	if a.syncing || c == nil && sc == nil || acct == "" {
		return
	}
	a.syncing, a.syncErr, a.progress = true, "", library.Progress{}
	path := a.dirs.libraryFile(acct)
	prev := a.lib
	go func() {
		var last time.Time
		progress := func(p library.Progress) {
			// The view need not hear of every page.
			if now := time.Now(); now.Sub(last) > 100*time.Millisecond || p.Done == p.Total {
				last = now
				a.update(func() { a.progress = p })
			}
		}
		partial := func(first *library.Data) {
			// A first run has nothing to show yet: the albums and the
			// artists, while the songs come.
			l := library.Build(*first)
			a.update(func() {
				if a.account() == acct && a.lib.IsEmpty() {
					a.setLibrary(l)
				}
			})
		}
		var data *library.Data
		var err error
		if sc != nil {
			data, err = library.SyncSpotify(context.Background(), sc, prev, progress, partial)
		} else {
			data, err = library.Sync(context.Background(), c, progress, partial)
		}
		var l *library.Library
		if err == nil {
			l = library.Build(*data)
			if err := library.Save(path, data); err != nil {
				log.Print("saving the library: ", err)
			}
		}
		data = nil
		a.update(func() {
			a.syncing = false
			// What reading the library took goes back to the system,
			// once the library before this one is let go.
			defer time.AfterFunc(2*time.Second, debug.FreeOSMemory)
			if a.account() != acct {
				return // signed out meanwhile
			}
			switch {
			case errors.Is(err, jellyfin.ErrUnauthorized):
				a.signOut()
				a.login.err = "The server no longer accepts this sign-in. Sign in again."
			case errors.Is(err, spotify.ErrUnauthorized):
				a.signOut()
				a.login.spotify = true
				a.login.err = "Spotify no longer accepts this sign-in. Sign in again."
			case err != nil:
				a.syncErr = friendly(err)
				a.offline = true
			default:
				a.offline = false
				a.setLibrary(l)
				a.warmImages()
				a.downloads.retry()
			}
		})
	}()
}

// setLibrary shows a library in place of the one shown.
func (a *App) setLibrary(l *library.Library) {
	a.lib = l
	a.libGen++
	// The orders the long pages show in are made now, once, so that the
	// pages open at once: sorting ten thousand songs takes ten
	// milliseconds, more than a frame has.
	if slices.Contains(songSorts, a.settings.SongSort) {
		a.songsBy(a.settings.SongSort)
	}
	a.songsBy(songSorts[0])
	if slices.Contains(albumSorts, a.settings.AlbumSort) {
		a.albumsBy(a.settings.AlbumSort)
	}
	a.restoreQueue()
	// The queue's songs are those of the library before: the same songs
	// of the new one take their place, so that a favorite set on one
	// shows on the other.
	p := a.player
	for _, list := range [][]*library.Song{p.queue, p.unshuffled} {
		for i, s := range list {
			if n := l.Song(s.ID); n != nil {
				list[i] = n
			}
		}
	}
}

// warmImages fetches the pictures of every album and artist to disk, a
// few at a time behind everything else, so that scrolling the library
// never waits for the network.
func (a *App) warmImages() {
	if !a.online() {
		return
	}
	px := a.pixels(tileArt)
	// As many as fit half the room pictures have, the albums added last
	// first: the rest are fetched as they show.
	budget := int(int64(a.settings.PictureCacheMB) << 20 / 2 / (40 << 10))
	albums := slices.Clone(a.albumsBy("Recently Added"))
	for _, al := range albums[:min(len(albums), budget)] {
		if al.ImageTag != "" {
			a.images.warm(imageKey(al.ID, al.ImageTag, px), a.imageURL(al.ID, al.ImageTag, px))
		}
	}
	budget -= len(albums)
	for i := range a.lib.Artists {
		if ar := &a.lib.Artists[i]; ar.ImageTag != "" && i < budget {
			a.images.warm(imageKey(ar.ID, ar.ImageTag, px), a.imageURL(ar.ID, ar.ImageTag, px))
		}
	}
}

// pinArt keeps the pictures of an item for good, at the sizes the app
// shows them, as those of what is downloaded.
func (a *App) pinArt(id, tag string) {
	if !a.online() || id == "" || tag == "" {
		return
	}
	for _, dip := range []float32{thumbArt, tileArt, heroArt} {
		px := a.pixels(dip)
		a.images.pin(imageKey(id, tag, px), a.imageURL(id, tag, px))
	}
}

// saveQueue keeps the queue for the next run.
func (a *App) saveQueue() {
	acct := a.queueKey()
	if acct == "" || a.player.far != nil || a.jam.guest != nil {
		return // another device's queue is its own, and a Jam's the host's
	}
	p := a.player
	q := savedQueue{Server: acct, Position: p.state().Position.Seconds()}
	var end int
	q.Songs, q.Index, end = keptAround(p.queue, p.index)
	q.Added = max(0, min(p.added, end-p.index-1))
	q.PlayNexts = min(p.playNexts, q.Added)
	if p.unshuffled != nil {
		q.Unshuffled, _, _ = keptAround(p.unshuffled, slices.Index(p.unshuffled, p.current()))
	}
	if p.current() == nil {
		q = savedQueue{}
	}
	b, err := json.Marshal(q)
	if err != nil {
		return
	}
	file := a.dirs.queueFile()
	a.queueSaved++
	n := a.queueSaved
	a.queueWrites.Add(1)
	go func() {
		defer a.queueWrites.Done()
		a.queueMu.Lock()
		defer a.queueMu.Unlock()
		// The goroutines of saves made one after the other may run in
		// either order: the older is left out.
		if n < a.queueWritten {
			return
		}
		a.queueWritten = n
		os.MkdirAll(filepath.Dir(file), 0o755)
		if os.WriteFile(file+".tmp", b, 0o600) == nil {
			os.Rename(file+".tmp", file)
		}
	}()
}

// keptAround returns the IDs of the songs of a queue that are kept, with
// where the song at i is among them and where they end in the queue: a
// queue of a whole library is kept from the song playing on.
func keptAround(songs []*library.Song, i int) (ids []string, at, end int) {
	const limit = 2000
	start := 0
	if len(songs) > limit {
		start = max(0, min(i-10, len(songs)-limit))
	}
	end = min(len(songs), start+limit)
	for _, s := range songs[start:end] {
		ids = append(ids, s.ID)
	}
	return ids, i - start, end
}

// restoreQueue brings back the queue of the last run, once the library
// that holds its songs shows.
func (a *App) restoreQueue() {
	acct := a.queueKey()
	if a.queueRestored || acct == "" || len(a.lib.Songs) == 0 {
		return
	}
	a.queueRestored = true
	b, err := os.ReadFile(a.dirs.queueFile())
	if err != nil {
		return
	}
	var q savedQueue
	if json.Unmarshal(b, &q) != nil || q.Server != acct {
		return
	}
	// The song that played, or when it is gone from the library the next
	// that is not, from its start; the last when none after it is left.
	var songs []*library.Song
	index, added, playNexts, at := -1, 0, 0, seconds(q.Position)
	for i, id := range q.Songs {
		s := a.lib.Song(id)
		switch {
		case s == nil:
			continue // gone from the library
		case index < 0 && i >= q.Index:
			index = len(songs)
			if i != q.Index {
				at = 0
			}
		case index >= 0 && i <= q.Index+q.Added:
			added++
			if i <= q.Index+q.PlayNexts {
				playNexts++
			}
		}
		songs = append(songs, s)
	}
	if index < 0 {
		index, at = len(songs)-1, 0
	}
	var unshuffled []*library.Song
	for _, id := range q.Unshuffled {
		if s := a.lib.Song(id); s != nil {
			unshuffled = append(unshuffled, s)
		}
	}
	a.player.restore(songs, unshuffled, index, added, playNexts, at)
}

// setFavorite marks a song, an album or an artist, here at once and on
// the server.
func (a *App) setFavorite(id string, fav *bool, on bool) {
	if sc := a.spotNow(); sc != nil {
		a.spotifyFavorite(sc, id, fav, on)
		return
	}
	c := a.clientNow()
	if c == nil {
		return
	}
	*fav = on
	a.favGen++
	// One toast tells what the heart did, which the next press, or the
	// server saying no, changes.
	said := "Removed from Favorites"
	if on {
		said = "Added to Favorites"
	}
	toasts = append(toasts, ui.Toast{ID: "favorite", Title: said})
	if a.win != nil {
		a.win.Invalidate()
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := c.SetFavorite(ctx, id, on); err != nil {
			a.update(func() {
				*fav = !on
				a.favGen++
				toasts = append(toasts, ui.Toast{ID: "favorite", Title: "Could not change the favorite", Description: friendly(err), Type: "error", Timeout: 6 * time.Second})
			})
		}
	}()
}

// queueKey names the account a saved queue is of.
func (a *App) queueKey() string {
	switch {
	case a.settings.Spotify != nil:
		return a.settings.Spotify.Key()
	case a.settings.Session != nil:
		return a.settings.Session.ServerID + "/" + a.settings.Session.UserID
	}
	return ""
}

func seconds(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }

// playing is what the system is told plays.
type playing struct {
	title, artist, album string
	duration, position   time.Duration
	paused               bool
	// art is the file of the song's picture, "" while it is not on disk;
	// artURL is where the server has it.
	art, artURL string
	// id names the song, for systems that tell songs apart by it.
	id string
}

// coverPixels is the size of the picture the system is given: large
// enough for a lock screen.
const coverPixels = 512

// tellSystem keeps the system and the window's title telling what plays:
// when the song changes, pauses or plays on, when its picture arrives,
// and when it moves otherwise than a clock would move it, as a seek does.
func (a *App) tellSystem() {
	s := a.player.current()
	st := a.player.state()
	var now playing
	key := "nothing"
	if s != nil {
		now = playing{title: s.Name, artist: s.Artist, album: s.Album, duration: st.Duration, position: st.Position, paused: st.Paused, id: s.ID}
		if u := a.imageURL(s.ImageItem, s.ImageTag, coverPixels); u != "" {
			now.artURL = u
			now.art = a.images.file(imageKey(s.ImageItem, s.ImageTag, coverPixels), now.artURL)
		}
		key = fmt.Sprint(s.ID, st.Paused, now.art != "", a.settings.Shuffle, a.settings.Repeat, int(a.settings.Volume*100))
		expected := a.toldFrom
		if !st.Paused {
			expected += time.Since(a.toldAt)
		}
		if d := st.Position - expected; a.told == key && d > -2*time.Second && d < 2*time.Second {
			a.system.progress(st.Position)
			return
		}
	} else if a.told == key {
		return
	}
	a.told, a.toldAt, a.toldFrom = key, time.Now(), st.Position
	a.desktopSync(s, st.Paused)
	func() {
		defer func() {
			if err := recover(); err != nil {
				log.Printf("telling the system what plays: %v\n%s", err, debug.Stack())
			}
		}()
		a.system.set(now)
	}()
	title := "Aurelia"
	if s != nil {
		title = s.Name + " — " + s.Artist
	}
	if a.win != nil && a.win.Title() != title {
		a.win.SetTitle(title)
	}
}

// theme returns the theme to show: the one being edited, the one chosen,
// or Aurelia's own as the system's appearance is.
func (a *App) theme() *theme.Theme {
	if a.editing != nil {
		return a.editing.resolved()
	}
	if t := a.themes.Get(a.settings.Theme); t != nil {
		return t
	}
	if a.systemDark {
		return a.themes.Get(theme.DefaultDark)
	}
	return a.themes.Get(theme.DefaultLight)
}
