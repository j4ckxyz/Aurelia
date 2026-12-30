package app

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"aurelia/internal/library"
	"aurelia/internal/network"
	"aurelia/internal/spotify"
	"aurelia/internal/spotify/spotifytest"
	"aurelia/internal/theme"
)

func init() { spotifyQuiet = 50 * time.Millisecond }

// newTestApp is an app signed in to nothing, without a sound card.
func newTestApp(t *testing.T) *App {
	t.Helper()
	dir := t.TempDir()
	a := newApp(dirs{data: dir, cache: filepath.Join(dir, "cache")}, true)
	a.settings.Motion = motionReduced
	a.applyMotion()
	t.Cleanup(a.queueWrites.Wait)
	a.pictures = func(string) *ui.Bitmap { return nil }
	a.settings.Theme = theme.DefaultDark
	return a
}

// testSpotifyApp is the app signed in to a made-up Spotify, with its
// library read.
func testSpotifyApp(t *testing.T) (*App, *spotifytest.Server) {
	t.Helper()
	s := spotifytest.New()
	s.Use(t.Cleanup)
	a := newTestApp(t)
	sess := s.Session()
	useAccount(a, Account{Spotify: &sess})
	a.sync()
	wait(t, a, "the library", func() bool { return !a.syncing && len(a.lib.Songs) > 0 })
	if a.syncErr != "" {
		t.Fatal(a.syncErr)
	}
	return a, s
}

// Signing in to Spotify: the client ID of the user's own app, Spotify's
// page in the browser, and back, signed in with the library read.
func TestSpotifySignIn(t *testing.T) {
	s := spotifytest.New()
	s.Use(t.Cleanup)
	old := spotify.RedirectAddr
	spotify.RedirectAddr = "127.0.0.1:0"
	t.Cleanup(func() { spotify.RedirectAddr = old })
	a := newTestApp(t)
	tt := ui.NewTester(a.view, 1240, 1600) // tall: the steps have pictures
	click(t, tt, "Spotify")
	wantTexts(t, tt, "Set up Spotify", "BETA", spotifyBeta, "Start")
	click(t, tt, "Start")
	wantTexts(t, tt, "Step 1 of 4", "Open Spotify's developer dashboard")
	click(t, tt, "Open the dashboard")
	tt.Frame()
	if urls := tt.OpenedURLs(); len(urls) == 0 || urls[len(urls)-1] != "https://developer.spotify.com/dashboard" {
		t.Errorf("opened %q", urls)
	}
	wantTexts(t, tt, "Step 2 of 4", "Create an app", "Aurelia", spotify.RedirectURI())
	if err := tt.Click("Copy"); err != nil { // the first: the app's name
		t.Fatal(err)
	}
	if tt.Clipboard() != "Aurelia" {
		t.Errorf("clipboard %q", tt.Clipboard())
	}
	click(t, tt, "Next")
	wantTexts(t, tt, "Step 3 of 4", "Copy the Client ID")
	// Something that is not a client ID does not go on.
	tt.SetClipboard("my app")
	click(t, tt, "Paste")
	tt.Frame()
	wantTexts(t, tt, "That is not a client ID yet: it is 32 letters and digits, under Client ID on the app's page.")
	click(t, tt, "Next")
	tt.Frame()
	if a.login.step != stepClientID {
		t.Fatalf("went on to step %d with %q", a.login.step, a.login.clientID)
	}
	tt.SetClipboard(" " + s.ClientID + "\n")
	click(t, tt, "Paste")
	click(t, tt, "Next")
	wantTexts(t, tt, "Step 4 of 4", "Sign in with Spotify")
	click(t, tt, "Sign in with Spotify")
	var opened string
	wait(t, a, "Spotify's page", func() bool {
		tt.Frame()
		for _, u := range tt.OpenedURLs() {
			if strings.HasPrefix(u, s.URL+"/authorize?") {
				opened = u
			}
		}
		return opened != ""
	})
	tt.Frame()
	wantTexts(t, tt, "Waiting for Spotify in your browser…", "Cancel")
	// The browser: Spotify's page sends it back with a code.
	go func() {
		if resp, err := http.Get(opened); err == nil {
			resp.Body.Close()
		}
	}()
	wait(t, a, "the sign-in", func() bool { return a.signedIn() })
	wait(t, a, "the library", func() bool { return !a.syncing && len(a.lib.Songs) > 0 })
	tt.Frame()
	wantTexts(t, tt, "Divide", "Lemonade", "Road trip")
	if a.settings.SpotifyClientID != s.ClientID || a.spotifySession().UserName != "Ada" {
		t.Errorf("settings %+v", a.settings.Accounts)
	}
	b, _ := os.ReadFile(a.dirs.settingsFile())
	if !strings.Contains(strings.ReplaceAll(string(b), " ", ""), `"refreshToken":"refresh-2"`) {
		t.Errorf("the session was not kept: %s", b)
	}
	if _, err := os.Stat(a.dirs.libraryFile(a.accounts()[0].key)); err != nil {
		t.Errorf("the library was not kept: %v", err)
	}
	// And out: nothing of the account stays signed in.
	a.signOut()
	tt.Frame()
	if a.signedIn() || a.spotNow() != nil || !tt.HasText("Sign in") {
		t.Error("still signed in after signing out")
	}
}

// The pages show the Spotify library: albums saved, liked songs as
// favorites, playlists, what was played lately and most.
func TestSpotifyPages(t *testing.T) {
	a, s := testSpotifyApp(t)
	tt := ui.NewTester(a.view, 1240, 800)
	wantTexts(t, tt, "Jump back in", "25", "Lemonade", "Your top artists", "Beyoncé", "Your playlists", "Today's Hits", "Most played")
	if tt.HasText("Downloads") || tt.HasText("Favorite albums") {
		t.Error("Downloads, or every album as a favorite, shows for Spotify")
	}
	click(t, tt, "Albums")
	wantTexts(t, tt, "2 albums", "Divide", "Lemonade")
	if tt.HasText("25") {
		t.Error("an album only a liked song is from shows among those saved")
	}
	click(t, tt, "Favorites")
	wantTexts(t, tt, "Hello", "Shape of You")
	// A playlist of the user's lists its songs.
	a.goTo("/playlist/road")
	wait(t, a, "the playlist", func() bool { tt.Frame(); return tt.HasText("Castle on the Hill") })
	wantTexts(t, tt, "Hello", "Formation", "3 songs, 10 min")
	// One they follow, whose songs Spotify will not list, plays whole.
	a.goTo("/playlist/hits")
	wait(t, a, "the refusal", func() bool {
		tt.Frame()
		return tt.HasText("Spotify keeps this playlist's songs to itself")
	})
	wantTexts(t, tt, "Today's Hits", "Play", "Shuffle")
	// Another's that Spotify does list shows its songs, not to be changed.
	a.goTo("/playlist/chill")
	wait(t, a, "the followed playlist", func() bool { tt.Frame(); return tt.HasText("Pray You Catch Me") })
	if err := tt.RightClick("Pray You Catch Me"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(fmt.Sprint(tt.Menu()), "Remove from This Playlist") {
		t.Errorf("a followed playlist can be changed: %q", tt.Menu())
	}
	tt.CloseMenu()
	// An album known only by a liked song is read whole as it opens.
	a.goTo("/album/25")
	wait(t, a, "the album", func() bool { tt.Frame(); return !a.lib.Album("25").Partial })
	tt.Frame()
	wantTexts(t, tt, "Hello", "Send My Love", "2 songs")
	if !s.Has("GET /v1/albums/25") {
		t.Error("the album was not read")
	}
	// An artist the library knows only by name is read from Spotify,
	// with their albums.
	a.goTo("/artist/adele")
	wait(t, a, "the artist", func() bool { tt.Frame(); return tt.HasText("ARTIST") })
	wantTexts(t, tt, "Adele", "25")
	// Your listening is Spotify's top songs.
	a.goTo("/listening")
	tt.Frame()
	wantTexts(t, tt, "Your listening", "Formation", "Shape of You")
}

// Playing: on the Spotify there is, the songs from the one chosen; and
// what the player's buttons do, as orders to Spotify.
func TestSpotifyPlayback(t *testing.T) {
	a, s := testSpotifyApp(t)
	tt := ui.NewTester(a.view, 1240, 800)
	a.goTo("/album/divide")
	tt.Frame()
	songs := a.lib.AlbumSongs("divide")
	a.player.play(songs, 1)
	wait(t, a, "the play", func() bool { return s.Has("PUT /v1/me/player/play") })
	got := s.Last("PUT /v1/me/player/play")
	if !strings.Contains(got, "device_id=dev-mac") || !strings.Contains(got, `"offset":{"position":1}`) || !strings.Contains(got, "spotify:track:divide-4") {
		t.Errorf("play: %s", got)
	}
	a.pollSpotify()
	wait(t, a, "what plays", func() bool {
		cur := a.player.current()
		return cur != nil && cur.ID == "divide-2" && a.player.playing()
	})
	tt.Frame()
	wantTexts(t, tt, "Playing on Studio Mac · Spotify", "Castle on the Hill")
	if tt.HasText("Play here") {
		t.Error("Play here shows for Spotify")
	}
	// The queue is the one Spotify was given.
	if len(a.player.queue) != 4 || a.player.index != 1 {
		t.Errorf("queue %v at %d", names(a.player.queue), a.player.index)
	}
	step := func(what, want string, do func()) {
		t.Helper()
		do()
		wait(t, a, what, func() bool { return s.Has(want) })
	}
	step("pause", "PUT /v1/me/player/pause?device_id=dev-mac", a.player.toggle)
	step("next", "POST /v1/me/player/next?device_id=dev-mac", a.player.skip)
	step("seek", "PUT /v1/me/player/seek?device_id=dev-mac&position_ms=30000", func() { a.player.seek(30 * time.Second) })
	step("shuffle", "PUT /v1/me/player/shuffle?device_id=dev-mac&state=true", func() { a.player.setShuffle(true) })
	step("repeat", "PUT /v1/me/player/repeat?device_id=dev-mac&state=context", func() {
		a.settings.Repeat = repeatOff
		a.player.cycleRepeat()
	})
	step("volume", "PUT /v1/me/player/volume?device_id=dev-mac&volume_percent=30", func() { a.setVolume(0.3) })
	a.pollSpotify()
	wait(t, a, "the device to play", func() bool { return a.player.far.dev.Playing != nil })
	step("queue", "POST /v1/me/player/queue?device_id=dev-mac&uri=spotify%3Atrack%3A25-1", func() {
		a.player.enqueue([]*library.Song{a.lib.Song("25-1")})
	})
	// A playlist that Spotify does not tell the songs of plays whole.
	step("context", `PUT /v1/me/player/play?device_id=dev-mac {"context_uri":"spotify:playlist:hits"`, func() {
		// Play from its menu: its songs are asked for, refused, and it
		// plays whole.
		a.playPlaylist(a.lib.Playlist("hits"), playNow)
	})
	a.pollSpotify()
	wait(t, a, "the playlist's song", func() bool { c := a.player.current(); return c != nil && c.ID == "25-2" })
}

// With no Spotify open, Spotify's app is opened, and played on once it
// is there.
func TestSpotifyOpensItsApp(t *testing.T) {
	a, s := testSpotifyApp(t)
	tt := ui.NewTester(a.view, 1240, 800)
	s.Mu.Lock()
	devices := s.Devices
	s.Devices = nil
	s.Mu.Unlock()
	a.player.play(a.lib.AlbumSongs("lemonade"), 0)
	wait(t, a, "Spotify to be opened", func() bool {
		tt.Frame()
		for _, u := range tt.OpenedURLs() {
			if u == "spotify:" {
				return true
			}
		}
		return false
	})
	s.Mu.Lock()
	s.Devices = devices
	s.Mu.Unlock()
	wait(t, a, "the play", func() bool { return s.Has("PUT /v1/me/player/play?device_id=dev-mac") })
}

// What Spotify plays when Aurelia opens, begun elsewhere, shows.
func TestSpotifyShowsWhatPlaysElsewhere(t *testing.T) {
	a, s := testSpotifyApp(t)
	s.Mu.Lock()
	tr := s.Track("lemonade-3")
	vol := 40
	s.Player = &spotify.PlaybackState{Device: spotify.Device{ID: "phone", Name: "Ada's phone", Type: "Smartphone", IsActive: true, VolumePercent: &vol}, Item: &tr, IsPlaying: true, ProgressMS: 61000, RepeatState: "off"}
	s.Mu.Unlock()
	a.spotifyStart()
	wait(t, a, "the song", func() bool { c := a.player.current(); return c != nil && c.ID == "lemonade-3" })
	f := a.player.far
	if f == nil || f.dev.Name != "Ada's phone" || f.volume != 40 || a.player.state().Position < time.Minute {
		t.Errorf("far %+v, at %v", f, a.player.state().Position)
	}
}

// Favorites are the library: a song liked is saved to Liked Songs, an
// album to the albums, an artist followed.
func TestSpotifyFavorites(t *testing.T) {
	a, s := testSpotifyApp(t)
	tt := ui.NewTester(a.view, 1240, 800)
	a.goTo("/album/divide")
	tt.Frame()
	if err := tt.RightClick("Eraser"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Add to Favorites"); err != nil {
		t.Fatalf("%v; menu %q", err, tt.Menu())
	}
	wait(t, a, "the save", func() bool { return s.Has("PUT /v1/me/library?uris=spotify%3Atrack%3Adivide-1") })
	al := a.lib.Album("divide")
	a.setFavorite(al.ID, &al.Favorite, false)
	wait(t, a, "the album removed", func() bool { return s.Has("DELETE /v1/me/library?uris=spotify%3Aalbum%3Adivide") })
	ar := a.lib.Artist("bey")
	a.setFavorite(ar.ID, &ar.Favorite, false)
	wait(t, a, "the artist unfollowed", func() bool { return s.Has("DELETE /v1/me/library?uris=spotify%3Aartist%3Abey") })
	// The menus have nothing Spotify cannot do.
	if err := tt.RightClick("Eraser"); err != nil {
		t.Fatal(err)
	}
	menu := strings.Join(tt.Menu(), "|")
	tt.CloseMenu()
	if strings.Contains(menu, "Download") || strings.Contains(menu, "Start Radio") {
		t.Errorf("menu %s", menu)
	}
}

// Playlists made and changed, on Spotify.
func TestSpotifyPlaylistChanges(t *testing.T) {
	a, s := testSpotifyApp(t)
	tt := ui.NewTester(a.view, 1240, 800)
	a.goTo("/album/divide")
	tt.Frame()
	if err := tt.RightClick("Dive"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Add to Playlist", "Road trip"); err != nil {
		t.Fatalf("%v; menu %q", err, tt.Menu())
	}
	wait(t, a, "the add", func() bool { return s.Has(`POST /v1/playlists/road/items {"uris":["spotify:track:divide-3"]}`) })
	// Again: it is in it already, so the user is asked.
	wait(t, a, "the playlists read again", func() bool { return a.lib.Playlist("road").Songs == 4 })
	if err := tt.RightClick("Dive"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Add to Playlist", "Road trip"); err != nil {
		t.Fatal(err)
	}
	wait(t, a, "the question", func() bool { tt.Frame(); return tt.HasText("Already added — add anyway?") })
	click(t, tt, "Cancel")
	// Others' playlists are not offered.
	if err := tt.RightClick("Dive"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Add to Playlist", "Today's Hits"); err == nil {
		t.Error("a followed playlist is offered to add to")
	}
	tt.CloseMenu()
	// A new one.
	if err := tt.RightClick("Dive"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Add to Playlist", "New Playlist…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	a.prompt.value = "Mix"
	click(t, tt, "Create")
	wait(t, a, "the new playlist", func() bool { return a.lib.Playlist("new3") != nil })
	if !s.Has(`POST /v1/me/playlists {"name":"Mix","public":false}`) || !s.Has(`POST /v1/playlists/new3/items {"uris":["spotify:track:divide-3"]}`) {
		t.Errorf("requests %q", s.Requests)
	}
	// Taken out, moved, renamed, deleted.
	a.goTo("/playlist/road")
	wait(t, a, "the playlist", func() bool { tt.Frame(); return tt.HasText("Dive") })
	if err := tt.RightClick("Hello"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Move Up"); err != nil {
		t.Fatalf("%v; menu %q", err, tt.Menu())
	}
	wait(t, a, "the move", func() bool {
		return s.Has(`PUT /v1/playlists/road/items {"insert_before":0,"range_length":1,"range_start":1}`)
	})
	wait(t, a, "the playlist again", func() bool { tt.Frame(); return tt.HasText("Dive") })
	if err := tt.RightClick("Formation"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Remove from This Playlist"); err != nil {
		t.Fatal(err)
	}
	wait(t, a, "the removal", func() bool {
		return s.Has(`DELETE /v1/playlists/road/items {"items":[{"uri":"spotify:track:lemonade-3"}]}`)
	})
	// Undo puts it back at its place: the third, after the move.
	wait(t, a, "the toast", func() bool { tt.Frame(); return tt.HasText("Undo") })
	click(t, tt, "Undo")
	wait(t, a, "the song put back", func() bool {
		return s.Has(`POST /v1/playlists/road/items {"position":2,"uris":["spotify:track:lemonade-3"]}`)
	})
	if got := s.Playlists[0].Tracks; !slices.Equal(got, []string{"25-1", "divide-2", "lemonade-3", "divide-3"}) {
		t.Errorf("after the undo: %q", got)
	}
	a.deletePlaylist(a.lib.Playlist("road"))
	tt.Frame()
	click(t, tt, "Delete")
	wait(t, a, "the delete", func() bool { return s.Has("DELETE /v1/me/library?uris=spotify%3Aplaylist%3Aroad") })
	wait(t, a, "the playlists read again", func() bool { return a.lib.Playlist("road") == nil })
}

// Search finds the library first, then the rest of Spotify.
func TestSpotifySearch(t *testing.T) {
	a, s := testSpotifyApp(t)
	tt := ui.NewTester(a.view, 1240, 800)
	a.goTo("/search?q=send")
	tt.Frame()
	wait(t, a, "Spotify's answer", func() bool { tt.Frame(); return tt.HasText("Songs on Spotify") })
	wantTexts(t, tt, "Send My Love")
	if got := s.Last("GET /v1/search"); !strings.Contains(got, "q=send") || !strings.Contains(got, "limit=10") {
		t.Errorf("search %s", got)
	}
	// What the library has shows once, among its own.
	a.router.Replace("/search?q=castle")
	wait(t, a, "the second search", func() bool {
		tt.Frame()
		return tt.HasText("Castle on the Hill") && !tt.HasText("Searching Spotify…")
	})
	if tt.HasText("Songs on Spotify") {
		t.Error("a song of the library shows again among Spotify's")
	}
}

// The settings say what applies with Spotify, and who is signed in.
func TestSpotifySettings(t *testing.T) {
	a, _ := testSpotifyApp(t)
	tt := ui.NewTester(a.view, 1240, 2400)
	a.goTo("/settings")
	tt.Frame()
	wantTexts(t, tt, "Played by Spotify", "Ada", "Look up missing lyrics")
	for _, s := range []string{"Equalizer", "Crossfade", "Other people's playlists", "Scrobbling", "Streaming quality"} {
		if tt.HasText(s) {
			t.Errorf("%q shows for Spotify", s)
		}
	}
}

// A refused sign-in is told plainly, and so is a missing Premium.
func TestSpotifyErrors(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{&spotify.Error{Status: 403, Reason: spotify.ReasonPremium}, "Premium"},
		{&spotify.Error{Status: 404, Reason: spotify.ReasonNoDevice}, "Open Spotify"},
		{&spotify.Error{Status: 403, Message: "User not registered"}, "User Management"},
		{spotify.ErrUnauthorized, "Sign in again"},
	} {
		if got := network.Friendly(c.err); !strings.Contains(got, c.want) {
			t.Errorf("%v: %q", c.err, got)
		}
	}
}

func names(songs []*library.Song) []string {
	out := make([]string, len(songs))
	for i, s := range songs {
		out[i] = s.Name
	}
	return out
}

// Moves in a Spotify playlist count the places of what is not shown, and
// tell apart a song that is in it twice.
func TestSpotifyMoves(t *testing.T) {
	// Places 0..5; 2 is a local file, not shown; "a" is there twice.
	e := []string{spotEntry("a", 0), spotEntry("b", 1), spotEntry("a", 3), spotEntry("c", 4), spotEntry("d", 5)}
	order, moves := moveEntries(e, []int{2}, 0) // the second "a" to the top
	got, ok := spotifyMoves(e, moves)
	if !ok || !slices.Equal(got, [][2]int{{3, 0}}) || order[0] != e[2] {
		t.Errorf("one up: %v %v %q", got, ok, order)
	}
	// Two to the end, one after the other: the second counts the first.
	_, moves = moveEntries(e, []int{0, 1}, len(e))
	got, _ = spotifyMoves(e, moves)
	if !slices.Equal(got, [][2]int{{0, 6}, {0, 6}}) {
		t.Errorf("to the end: %v", got)
	}
	// Down past the local file.
	_, moves = moveEntries(e, []int{1}, 3)
	got, _ = spotifyMoves(e, moves)
	if !slices.Equal(got, [][2]int{{1, 4}}) {
		t.Errorf("down: %v", got)
	}
	if _, ok := spotifyMoves([]string{"spotify:track:x"}, nil); ok {
		t.Error("an entry without its place")
	}
}
