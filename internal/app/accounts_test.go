package app

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"aurelia/internal/audio"
	"aurelia/internal/library"
	"aurelia/internal/spotify/spotifytest"
	"aurelia/internal/spotplay"
)

// useAccount signs a in to an account, as a test has it: without reading
// its library, which the test sets itself.
func useAccount(a *App, ac Account) *account {
	if n := a.accountOf(ac.Key()); n != nil {
		n.loaded = true // read from the settings the last run kept
		return n
	}
	n := a.newAccount(ac, a.accounts())
	n.loaded = true
	a.setAccounts(append(slices.Clone(a.accounts()), n))
	a.settings.Accounts = append(a.settings.Accounts, ac)
	if n.jf != nil {
		a.listen()
	}
	return n
}

// mixedApp is the app signed in to a server, as testApp is, and to a
// made-up Spotify, with both libraries read and shown as one.
func mixedApp(t *testing.T) (*App, *spotifytest.Server) {
	t.Helper()
	s := spotifytest.New()
	s.Use(t.Cleanup)
	a := testApp(t)
	a.accounts()[0].lib = a.lib // the server's, as read
	sess := s.Session()
	sp := useAccount(a, Account{Spotify: &sess})
	a.syncAccount(sp)
	wait(t, a, "Spotify's library", func() bool { return !a.syncing && sp.lib != nil })
	if a.syncErr != "" {
		t.Fatal(a.syncErr)
	}
	return a, s
}

// The libraries of a server and of Spotify show as one, each item of its
// own account, and asked of it.
func TestMixedLibrary(t *testing.T) {
	a, _ := mixedApp(t)
	jf, sp := a.accounts()[0], a.accounts()[1]
	s1, eraser := a.lib.Song("s1"), a.lib.Song("divide-1")
	if s1 == nil || eraser == nil {
		t.Fatalf("the library holds %d songs, without those of one account", len(a.lib.Songs))
	}
	if s1.Owners != library.Of(jf.slot) || eraser.Owners != library.Of(sp.slot) {
		t.Errorf("owners: %v and %v", s1.Owners, eraser.Owners)
	}
	if a.songAccount(s1) != jf || a.songAccount(eraser) != sp || !a.spotifySong(eraser) || a.spotifySong(s1) {
		t.Error("songs are asked of the wrong accounts")
	}
	// Both albums named Divide show, each with its mark.
	n := 0
	for i := range a.lib.Albums {
		if a.lib.Albums[i].Name == "Divide" {
			n++
		}
	}
	if n != 2 || !a.mixedServices() {
		t.Errorf("%d albums named Divide", n)
	}
	// Favorites of both.
	var favs []string
	for i := range a.lib.Songs {
		if a.lib.Songs[i].Favorite {
			favs = append(favs, a.lib.Songs[i].ID)
		}
	}
	slices.Sort(favs)
	if got := strings.Join(favs, " "); got != "25-1 divide-4 s3" {
		t.Errorf("favorites: %s", got)
	}
	// Playlists of both: reading Spotify's again leaves the server's.
	if a.lib.Playlist("p1") == nil || a.lib.Playlist("road") == nil {
		t.Fatal("a playlist of one account is missing")
	}
	done := false
	a.readPlaylists(sp, "", func() { done = true })
	wait(t, a, "Spotify's playlists", func() bool { return done })
	if a.lib.Playlist("p1") == nil || a.lib.Playlist("road") == nil {
		t.Error("reading one account's playlists lost the other's")
	}
	// A server's songs go in its playlists only.
	if got := a.addablePlaylists("", []*library.Song{s1}); len(got) != 1 || got[0].ID != "p1" {
		t.Errorf("playlists for a server's song: %v", got)
	}
	// Signing out of one keeps the other's.
	a.removeAccount(sp)
	if a.lib.Song("divide-1") != nil || a.lib.Song("s1") == nil || a.hasSpotify() {
		t.Error("signing out of Spotify did not leave the server's library alone")
	}
}

// A queue of a server's songs and Spotify's: Spotify plays its run, and
// Aurelia goes on after it.
func TestMixedQueueHandsOver(t *testing.T) {
	a, s := mixedApp(t)
	p := a.player
	q := []*library.Song{a.lib.Song("s1"), a.lib.Song("divide-1"), a.lib.Song("divide-2"), a.lib.Song("s2")}
	p.play(q, 0)
	if p.far != nil || p.current().ID != "s1" {
		t.Fatal("a server's song does not play here")
	}
	// It ends, and Spotify is given its run: its two songs, no more.
	p.onEvent(audio.Event{Kind: audio.Ended, TrackID: "s1"})
	wait(t, a, "Spotify to play", func() bool { return s.Has("PUT /v1/me/player/play") })
	got := s.Last("PUT /v1/me/player/play")
	if !strings.Contains(got, `"uris":["spotify:track:divide-1","spotify:track:divide-2"]`) {
		t.Errorf("Spotify was given %s", got)
	}
	if !p.far.isSpotify() || !p.far.hand || p.current().ID != "divide-1" {
		t.Fatalf("playing %s, far %+v", p.current().ID, p.far)
	}
	// What Spotify tells is shown, in Aurelia's queue.
	a.pollSpotify()
	wait(t, a, "Spotify's answer", func() bool { return !a.spotty.polling && a.spotty.polledAt.After(time.Time{}) })
	if len(p.queue) != 4 || p.current().ID != "divide-1" {
		t.Errorf("the queue became %v at %d", names(p.queue), p.index)
	}
	// Spotify goes on to the last of its run, and ends it.
	s.Mu.Lock()
	tr := s.Track("divide-2")
	s.Player.Item, s.Player.ProgressMS = &tr, 0
	s.Mu.Unlock()
	time.Sleep(2 * spotifyQuiet)
	a.spotty.polling = false
	a.pollSpotify()
	wait(t, a, "the second of the run", func() bool { return p.current().ID == "divide-2" })
	s.Mu.Lock()
	s.Player.IsPlaying = false
	s.Mu.Unlock()
	a.pollSpotify()
	wait(t, a, "the server's song after the run", func() bool { return p.current().ID == "s2" && p.far == nil })
	if s.Has("PUT /v1/me/player/pause") {
		t.Error("Spotify, stopped, was paused")
	}
	if a.lib.Song("divide-2").Plays == 0 {
		t.Error("the song Spotify played to its end was not counted")
	}
	// Back to Spotify's last song by hand: as it ends Aurelia goes on,
	// without waiting for Spotify to tell, and pauses it.
	p.jump(2)
	wait(t, a, "Spotify again", func() bool { return p.far.isSpotify() && p.current().ID == "divide-2" && p.far.last == p.current() })
	f := p.far
	f.quiet = time.Time{}
	f.position, f.at = p.current().Duration()-100*time.Millisecond, time.Now()
	a.spotty.polledAt = time.Now()
	a.spotifyTick()
	if p.current().ID != "s2" || p.far != nil {
		t.Fatalf("at the run's end, playing %s", p.current().ID)
	}
	wait(t, a, "Spotify paused", func() bool { return s.Has("PUT /v1/me/player/pause") })
}

// The pages of the library show one account's music when asked to, and
// every song shows the mark of its service.
func TestMixedPages(t *testing.T) {
	a, _ := mixedApp(t)
	tt := ui.NewTester(a.view, 1240, 800)
	a.router.Push("/songs")
	tt.Frame()
	wantTexts(t, tt, "Shape of You", "Castle on the Hill")
	a.source = a.accounts()[1] // Spotify's
	tt.Frame()
	if tt.HasText("The A Team") || !tt.HasText("Castle on the Hill") {
		t.Error("the songs of the server show among Spotify's")
	}
	a.router.Push("/favorites")
	tt.Frame()
	if tt.HasText("Formation") && !tt.HasText("Hello") {
		t.Error("favorites of the server show among Spotify's")
	}
	a.source = nil
	a.router.Push("/search?q=divide")
	a.search.query = "divide"
	tt.Frame()
	wantTexts(t, tt, "Divide")
}

// The one account of an older version's settings becomes the first of
// the accounts, and the queue it kept still comes back.
func TestAccountsMigrate(t *testing.T) {
	dir := t.TempDir()
	d := dirs{data: dir, cache: dir + "/cache"}
	old := `{"session":{"server":"http://jf","serverId":"srv","userId":"u","userName":"Ada","token":"t"},"spotify":{"userId":"sp","userName":"Ada","refreshToken":"r","clientId":"c"},"deviceId":"d"}`
	if err := os.WriteFile(d.settingsFile(), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	s := loadSettings(d)
	if len(s.Accounts) != 2 || s.Accounts[0].Jellyfin == nil || s.Accounts[0].Jellyfin.UserName != "Ada" || s.Accounts[1].Spotify == nil || s.Session != nil || s.Spotify != nil {
		t.Fatalf("accounts: %+v", s.Accounts)
	}
	if err := s.save(d); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(d.settingsFile())
	if strings.Contains(string(b), `"session"`) || !strings.Contains(string(b), `"accounts"`) {
		t.Errorf("kept as %s", b)
	}
	a := newApp(d, true)
	if len(a.accounts()) != 2 || a.accounts()[0].jf == nil || a.accounts()[1].sp == nil || a.accounts()[1].slot != 1 {
		t.Errorf("signed in to %d accounts", len(a.accounts()))
	}
}

// With Spotify played in Aurelia, Spotify's songs play through the
// engine as a server's do, and Spotify's devices are not asked to.
func TestSpotifyPlaysHere(t *testing.T) {
	a, s := mixedApp(t)
	a.settings.SpotifyHere = true
	if !a.connectSong(a.lib.Song("divide-1")) {
		t.Error("asked for and not set up, Spotify's songs have nothing to play them")
	}
	a.here.standIn = func(string) (*audio.File, error) { return nil, errors.New("a stand-in") }
	p := a.player
	q := []*library.Song{a.lib.Song("s1"), a.lib.Song("divide-1"), a.lib.Song("divide-2"), a.lib.Song("s2")}
	p.play(q, 1)
	if p.far != nil || p.current().ID != "divide-1" {
		t.Fatalf("playing %s, far %+v", p.current().ID, p.far)
	}
	if tr := p.trackOf(p.current()); tr.ID != "divide-1" || tr.Open == nil {
		t.Fatal("Spotify's song is no track of the engine's")
	}
	if p.mixed() || a.connectSong(p.current()) {
		t.Error("the queue is handed to Spotify")
	}
	// It ends, and the next plays here too, and the server's after it.
	p.onEvent(audio.Event{Kind: audio.Ended, TrackID: "divide-1"})
	if p.far != nil || p.current().ID != "divide-2" {
		t.Fatalf("after the first, playing %s, far %+v", p.current().ID, p.far)
	}
	p.onEvent(audio.Event{Kind: audio.Ended, TrackID: "divide-2"})
	if p.far != nil || p.current().ID != "s2" {
		t.Fatalf("after Spotify's songs, playing %s", p.current().ID)
	}
	if s.Has("PUT /v1/me/player/play") {
		t.Error("Spotify was asked to play")
	}
	// Spotify's songs alone are not given to Spotify either.
	p.play([]*library.Song{a.lib.Song("divide-1"), a.lib.Song("divide-2")}, 0)
	if p.far != nil || s.Has("PUT /v1/me/player/play") {
		t.Error("a queue of Spotify's songs went to Spotify")
	}
	// Turned off, they go to Spotify again.
	a.setSpotHere(false)
	if !a.connectSong(a.lib.Song("divide-1")) {
		t.Error("turned off, Spotify's songs still play here")
	}
}

// The credentials of the player are kept, and forgotten with the
// account.
func TestSpotifyHereSignedOut(t *testing.T) {
	a, _ := mixedApp(t)
	a.settings.SpotifyHere = true
	a.settings.SpotifyPlayer = &spotplay.Credentials{Username: "u", Data: []byte{1}, DeviceID: spotplay.NewDeviceID()}
	for _, ac := range a.accounts() {
		if ac.sp != nil {
			a.removeAccount(ac)
		}
	}
	if a.settings.SpotifyHere || a.settings.SpotifyPlayer != nil {
		t.Error("signed out of Spotify, its player's sign-in is kept")
	}
}
