package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"aurelia/internal/images"
	"aurelia/internal/jellyfin"
	"aurelia/internal/library"
	"aurelia/internal/network"
	"aurelia/internal/theme"
)

// App is the state of the app. The view reads and changes it on the
// interface's goroutine; other goroutines change it through update.
type App struct {
	win *mygo.Window
	// opened is whether a window was ever opened, and so whether the app
	// runs: with none, as in tests, what update is given waits for drain.
	opened atomic.Bool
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

	images *images.Cache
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

	// accts are the accounts signed in to (accounts.go), read by other
	// goroutines through accounts.
	mu    sync.Mutex
	accts []*account
	// source is the account the library's pages show the music of, nil
	// for all of them.
	source *account
	// spotty is what is known of the user's Spotify beyond the library
	// (spotify.go).
	spotty spotState
	// here plays Spotify's songs in Aurelia, when asked to (spotify_here.go).
	here spotHere
	// voice is Spotify's own player, which plays them for it (soloist.go).
	voice voice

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
	if err := network.SetProxy(a.settings.Proxy); err != nil {
		log.Print("the proxy of the settings: ", err)
	}
	a.login.proxy, a.login.proxyShown = a.settings.Proxy, a.settings.Proxy != ""
	a.connection.proxy = a.settings.Proxy
	a.themes = theme.NewStore(d.themes())
	a.lib = library.Empty()
	a.images = images.New(d.images(), filepath.Join(d.downloads(), "art"), 12<<20, int64(a.settings.PictureCacheMB)<<20, a.update)
	a.findSoloist()
	a.player = newPlayer(a)
	a.downloads = newDownloads(a)
	for _, ac := range a.settings.Accounts {
		a.accts = append(a.accts, a.newAccount(ac, a.accts))
	}
	a.resetJam()
	a.initTail()
	return a
}

// onMain runs a function on the interface's goroutine; tests, which have
// no such goroutine of the system's, put another in its place.
var onMain = mygo.RunOnMain

// update runs fn on the interface's goroutine and draws a frame. With the
// window closed to the tray it runs all the same: the music plays on, and
// what the engine tells must be heard. Before there was ever a window it
// waits for one.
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
	if a.opened.Load() {
		// Not waited for, as with a window.
		go onMain(a.drain)
	}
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
		t.Description = network.Friendly(err)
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
	list := a.accounts()
	switch {
	case len(list) > 0:
		for _, ac := range list {
			a.openLibrary(ac)
		}
		a.listen() // for the orders of other devices
		if a.hasSpotify() {
			a.spotifyStart()
			a.spotHereConnect()
		}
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

// online reports whether there is a service to ask: a server, or
// Spotify.
func (a *App) online() bool { return a.signedIn() }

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
	if err := network.SetProxy(f.proxy); err != nil {
		f.err = "Proxy: " + err.Error()
		return
	}
	a.settings.Proxy = strings.TrimSpace(f.proxy)
	a.connection.proxy = a.settings.Proxy
	a.saveSettings()
	f.busy, f.err = true, ""
	server, user, password := f.server, f.user, f.password
	deviceID := a.settings.DeviceID
	if f.adding && a.hasJellyfin() {
		// A device of its own for each account more: a server signs out
		// the sessions of a device signed in to again.
		sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(server) + "/" + strings.TrimSpace(user))))
		deviceID += "-" + hex.EncodeToString(sum[:4])
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		sess, err := jellyfin.Login(ctx, server, user, password, deviceID, deviceName())
		a.update(func() {
			f.busy = false
			if err != nil {
				f.err = network.Friendly(err)
				// A server that cannot be reached at all may be one this
				// network blocks.
				if !network.HasProxy() && unreachable(err) {
					f.err += " Where a network blocks the server, a proxy may reach it."
					f.proxyShown = true
				}
				return
			}
			f.password = ""
			a.signedInTo(Account{Jellyfin: sess})
		})
	}()
}

// signedInTo is an account signed in to from the sign-in's page: the
// first, which the app opens with, or one more, which the page was
// opened from the settings to add.
func (a *App) signedInTo(ac Account) {
	first := !a.signedIn()
	again := a.accountOf(ac.Key()) != nil
	if s := a.spotifySession(); ac.Spotify != nil && s != nil && !again {
		// One Spotify account at a time: it plays on its own devices.
		a.login.err = "Aurelia is signed in to Spotify as " + s.UserName + " already. Sign out of it in Settings first."
		return
	}
	n := a.addAccount(ac)
	if n == nil {
		return
	}
	if n.sp != nil {
		a.spotifyStart()
	}
	if first {
		a.router = ui.NewRouter("/home")
		a.router.Transition = ui.TransitionNone
		return
	}
	a.login = loginForm{}
	if again {
		a.toast("Signed in to " + n.name() + " again")
	} else {
		a.toast("Added " + n.name())
	}
}

// signOut signs out of every account, here and on the servers.
func (a *App) signOut() {
	list := a.accounts()
	a.stopJam()
	a.player.stop()
	a.setAccounts(nil)
	a.source = nil
	a.settings.Accounts = nil
	a.spotty = spotState{services: a.spotty.services}
	a.queueRestored = false
	a.saveSettings()
	a.listen()
	a.setLibrary(library.Empty())
	a.syncState()
	for _, ac := range list {
		if c := ac.jf; c != nil {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				c.Logout(ctx)
			}()
		}
	}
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
	a.downloads.relist()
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
			a.images.Warm(imageKey(al.ID, al.ImageTag, px), a.imageURL(al.ID, al.ImageTag, px))
		}
	}
	budget -= len(albums)
	for i := range a.lib.Artists {
		if ar := &a.lib.Artists[i]; ar.ImageTag != "" && i < budget {
			a.images.Warm(imageKey(ar.ID, ar.ImageTag, px), a.imageURL(ar.ID, ar.ImageTag, px))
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
		a.images.Pin(imageKey(id, tag, px), a.imageURL(id, tag, px))
	}
}

// saveQueue keeps the queue for the next run.
func (a *App) saveQueue() {
	acct := a.queueKey()
	if f := a.player.far; acct == "" || f != nil && !f.hand || a.jam.guest != nil {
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
	if a.queueRestored || len(a.lib.Songs) == 0 {
		return
	}
	// Once every account's library kept is read: the queue may hold songs
	// of each.
	for _, ac := range a.accounts() {
		if !ac.loaded {
			return
		}
	}
	a.queueRestored = true
	b, err := os.ReadFile(a.dirs.queueFile())
	if err != nil {
		return
	}
	var q savedQueue
	if json.Unmarshal(b, &q) != nil || !slices.ContainsFunc(a.accounts(), func(ac *account) bool { return ac.queueKey() == q.Server }) {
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
//
// Of an item more than one account has, as users of one server do, it
// becomes a favorite of the account it is asked of, and stops being one
// of all.
func (a *App) setFavorite(id string, fav *bool, on bool) {
	ac := a.accountFor(id)
	if ac == nil {
		return
	}
	if ac.sp != nil {
		a.spotifyFavorite(ac.sp, id, fav, on)
		a.favoriteInParts(id, fav, on, ac)
		return
	}
	clients := []*jellyfin.Client{ac.jf}
	if liked := a.likedBy(id, fav); !on && liked != 0 {
		clients = nil
		for _, o := range a.accounts() {
			if liked.Has(o.slot) && o.jf != nil {
				clients = append(clients, o.jf)
			}
		}
	}
	a.favoriteInParts(id, fav, on, ac)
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
		var err error
		for _, c := range clients {
			if e := c.SetFavorite(ctx, id, on); e != nil {
				err = e
			}
		}
		if err != nil {
			a.update(func() {
				*fav = !on
				a.favGen++
				toasts = append(toasts, ui.Toast{ID: "favorite", Title: "Could not change the favorite", Description: network.Friendly(err), Type: "error", Timeout: 6 * time.Second})
			})
		}
	}()
}

// queueKey names the account a saved queue is of: that of the song
// playing, or the first.
func (a *App) queueKey() string {
	if ac := a.songAccount(a.player.current()); ac != nil {
		return ac.queueKey()
	}
	if list := a.accounts(); len(list) > 0 {
		return list[0].queueKey()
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
			now.art = a.images.File(imageKey(s.ImageItem, s.ImageTag, coverPixels), now.artURL)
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
