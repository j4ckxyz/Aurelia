package app

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"aurelia/internal/audio"
	"aurelia/internal/jellyfin"
	"aurelia/internal/library"
	"aurelia/internal/theme"
)

// testApp is the app signed in to a server that answers nothing, with a
// small library, and no sound card.
func testApp(t *testing.T) *App {
	t.Helper()
	return testAppWith(t, http.NotFoundHandler())
}

// appDir is a directory for an app's files. Not t.TempDir: an engine that
// was closed lets go of its files a moment later, and Windows deletes no
// file that is open, which is no failure of the test.
func appDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "aurelia-app-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for range 20 {
			if err = os.RemoveAll(dir); err == nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Log("left behind: ", err)
	})
	return dir
}

// testAppWith is testApp with a server that answers as handler does.
func testAppWith(t *testing.T, handler http.Handler) *App {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	dir := appDir(t)
	a := newApp(dirs{data: dir, cache: filepath.Join(dir, "cache")}, true)
	// The tests are of what the pages hold, not of how they come in: a
	// page that is still moving in is a few points low in its first frame.
	a.settings.Motion = motionReduced
	a.applyMotion()
	// What the app still writes is written before its directory goes.
	t.Cleanup(a.queueWrites.Wait)
	// No pictures: a test has no window to hand them to, and would ask
	// the server for them again in every frame.
	a.pictures = func(string) *ui.Bitmap { return nil }
	useAccount(a, Account{Jellyfin: &jellyfin.Session{Server: srv.URL, ServerID: "srv", ServerName: "Test", UserID: "u", UserName: "Ada", Token: "t", DeviceID: "d"}})
	a.settings.Theme = theme.DefaultDark
	a.setLibrary(library.Build(library.Data{
		Version: 1,
		Artists: []library.Artist{{ID: "ar1", Name: "Ed Sheeran"}, {ID: "ar2", Name: "Beyoncé"}},
		Albums: []library.Album{
			{ID: "al1", Name: "Divide", Artist: "Ed Sheeran", ArtistIDs: []string{"ar1"}, Year: 2017, Added: 30},
			{ID: "al2", Name: "Lemonade", Artist: "Beyoncé", ArtistIDs: []string{"ar2"}, Year: 2016, Added: 20},
			{ID: "al3", Name: "Plus", Artist: "Ed Sheeran", ArtistIDs: []string{"ar1"}, Year: 2011, Added: 10},
		},
		Songs: []library.Song{
			{ID: "s1", Name: "Shape of You", Album: "Divide", AlbumID: "al1", Artist: "Ed Sheeran", ArtistIDs: []string{"ar1"}, AlbumArtistIDs: []string{"ar1"}, Track: 1, Disc: 1, Seconds: 233, Plays: 9},
			{ID: "s2", Name: "Perfect", Album: "Divide", AlbumID: "al1", Artist: "Ed Sheeran", ArtistIDs: []string{"ar1"}, AlbumArtistIDs: []string{"ar1"}, Track: 2, Disc: 1, Seconds: 263},
			{ID: "s3", Name: "Formation", Album: "Lemonade", AlbumID: "al2", Artist: "Beyoncé", ArtistIDs: []string{"ar2"}, AlbumArtistIDs: []string{"ar2"}, Track: 1, Disc: 1, Seconds: 206, Favorite: true},
			{ID: "s4", Name: "The A Team", Album: "Plus", AlbumID: "al3", Artist: "Ed Sheeran", ArtistIDs: []string{"ar1"}, AlbumArtistIDs: []string{"ar1"}, Track: 1, Disc: 1, Seconds: 258},
		},
		Playlists: []library.Playlist{{ID: "p1", Name: "Road trip", Songs: 2}},
	}))
	return a
}

func click(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatalf("clicking %q: %v\ntexts: %q", label, err, tt.Texts())
	}
}

func wantTexts(t *testing.T, tt *ui.Tester, texts ...string) {
	t.Helper()
	for _, s := range texts {
		if !tt.HasText(s) {
			t.Errorf("%q does not show; texts: %q", s, tt.Texts())
		}
	}
}

// The pages open on a click, and the buttons at the top left go back and
// forward through them.
func TestNavigation(t *testing.T) {
	a := testApp(t)
	tt := ui.NewTester(a.view, 1240, 800)
	wantTexts(t, tt, "Home", "Albums", "Recently added", "Divide", "Road trip")
	click(t, tt, "Albums")
	if a.router.Path() != "/albums" {
		t.Fatalf("at %s after clicking Albums", a.router.Path())
	}
	wantTexts(t, tt, "3 albums", "Divide", "Lemonade", "Plus")
	click(t, tt, "Lemonade")
	if a.router.Path() != "/album/al2" {
		t.Fatalf("at %s after clicking an album", a.router.Path())
	}
	wantTexts(t, tt, "ALBUM", "Formation", "2016", "1 song, 3 min")
	// To the artist, by the name under the title.
	click(t, tt, "Beyoncé")
	if a.router.Path() != "/artist/ar2" {
		t.Fatalf("at %s after clicking the artist", a.router.Path())
	}
	wantTexts(t, tt, "ARTIST", "1 album")
	click(t, tt, "Back")
	if a.router.Path() != "/album/al2" {
		t.Errorf("at %s after Back", a.router.Path())
	}
	click(t, tt, "Back")
	click(t, tt, "Back")
	if a.router.Path() != "/home" {
		t.Errorf("at %s after three Backs", a.router.Path())
	}
	click(t, tt, "Forward")
	click(t, tt, "Forward")
	if a.router.Path() != "/album/al2" || !tt.HasText("Formation") {
		t.Errorf("at %s after two Forwards", a.router.Path())
	}
	for path, texts := range map[string][]string{
		"/artists":      {"2 artists", "Ed Sheeran", "2 albums"},
		"/songs":        {"4 songs", "Shape of You", "The A Team", "3:53"},
		"/favorites":    {"Favorites", "Formation"},
		"/playlists":    {"1 playlist", "Road trip"},
		"/playlist/p1":  {"PLAYLIST", "Road trip"},
		"/settings":     {"Appearance", "Tokyo Night", "Normalize volume", "Sign out", "Ada", "Check for updates", "Update automatically"},
		"/lyrics":       {"Nothing is playing"},
		"/nowhere":      {"Nothing here"},
		"/album/gone":   {"Album not found"},
		"/artist/gone":  {"Artist not found"},
		"/artist/ar1":   {"Most played", "Shape of You", "Albums", "Divide", "Plus"},
		"/search?q=zzz": {"Nothing found for “zzz”"},
	} {
		a.router.Push(path)
		tt.Frame()
		wantTexts(t, tt, texts...)
	}
}

// Typing in the search field searches as the letters come, on one page
// of the history.
func TestSearch(t *testing.T) {
	a := testApp(t)
	tt := ui.NewTester(a.view, 1240, 800)
	click(t, tt, "Search")
	tt.Type("perf")
	if a.router.Location() != "/search?q=perf" {
		t.Fatalf("at %s after typing", a.router.Location())
	}
	wantTexts(t, tt, "Songs", "Perfect")
	if tt.HasText("Formation") {
		t.Error("a song that does not match shows")
	}
	tt.Type("ect ed")
	wantTexts(t, tt, "Perfect")
	click(t, tt, "Back")
	if a.router.Path() != "/home" || a.search.query != "" {
		t.Errorf("after Back: at %s, the field holds %q", a.router.Path(), a.search.query)
	}
	click(t, tt, "Forward")
	if a.search.query != "perfect ed" || !tt.HasText("Perfect") {
		t.Errorf("after Forward the field holds %q", a.search.query)
	}
	// Accents and case do not matter.
	a.router.Push("/search?q=BEYONCE")
	tt.Frame()
	wantTexts(t, tt, "Artists", "Beyoncé", "Lemonade", "Formation")
}

// A search shows the best of what it found first, whatever its kind,
// with the songs that match best beside it; Enter in the field plays it.
func TestSearchTopResult(t *testing.T) {
	a := testApp(t)
	tt := ui.NewTester(a.view, 1240, 800)
	p := a.player
	search := func(q string) {
		t.Helper()
		a.router.Push("/search?q=" + q)
		tt.Frame()
		click(t, tt, "Search")
	}
	// A song's title: the song first, above the artists and albums.
	search("perfect")
	wantTexts(t, tt, "Top result", "Song", "Songs")
	topAt, _ := tt.Find("Top result")
	if albums, ok := tt.Find("Albums"); ok && albums.Y < topAt.Y {
		t.Errorf("albums at %v, above the top result at %v", albums.Y, topAt.Y)
	}
	tt.Key(0, ui.KeyEnter)
	if s := p.current(); s == nil || s.ID != "s2" || len(p.queue) != 1 || p.similarFor != "s2" {
		t.Errorf("Enter on a song: playing %v, queue %s", s, queueIDs(p))
	}
	// An artist's name: the artist, whose songs Enter plays in order.
	search("ed sheeran")
	wantTexts(t, tt, "Top result", "Artist", "Shape of You", "Perfect", "The A Team")
	tt.Key(0, ui.KeyEnter)
	if got := queueIDs(p); got != "s1 s2 s4" || p.index != 0 {
		t.Errorf("Enter on an artist: %s at %d", got, p.index)
	}
	// An album's name: the album, in order.
	search("lemonade")
	wantTexts(t, tt, "Top result", "Album")
	tt.Key(0, ui.KeyEnter)
	if got := queueIDs(p); got != "s3" {
		t.Errorf("Enter on an album: %s", got)
	}
	// A playlist's, where nothing else matches.
	search("road")
	wantTexts(t, tt, "Top result", "Playlist", "Road trip", "2 songs")
	// A click on the card opens an artist, an album or a playlist.
	click(t, tt, "Road trip")
	if a.router.Path() != "/playlist/p1" {
		t.Errorf("a click on the top result: at %s", a.router.Path())
	}
	// A song of the results still plays on its own, then songs like it.
	search("ed sheeran")
	box, ok := tt.Find("The A Team")
	if !ok {
		t.Fatalf("no song The A Team: %q", tt.Texts())
	}
	tt.ClickAt(box.X+4, box.Y+4)
	tt.ClickAt(box.X+4, box.Y+4)
	if s := p.current(); s == nil || s.ID != "s4" || len(p.queue) != 1 || p.similarFor != "s4" {
		t.Errorf("a double click on a song found: playing %v, queue %s", s, queueIDs(p))
	}
	// Narrow, the songs go under the top result.
	tt.SetSize(800, 700)
	tt.Frame()
	wantTexts(t, tt, "Top result", "Songs", "The A Team")
	top, _ := tt.Find("Top result")
	songs, _ := tt.Find("Songs")
	if songs.Y <= top.Y+40 {
		t.Errorf("narrow, the songs at %v are not under the top result at %v", songs.Y, top.Y)
	}
}

// Down in the search field takes the keyboard to the results, with the
// marker on the top result: the arrows and Enter move and choose there.
func TestSearchKeys(t *testing.T) {
	a := testApp(t)
	tt := ui.NewTester(a.view, 1240, 800)
	p := a.player
	click(t, tt, "Search")
	tt.Type("ed")
	wantTexts(t, tt, "Top result", "Ed Sheeran", "Shape of You")
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	cu := &a.cursor
	if !cu.shown || cu.line != 0 || cu.col != 0 {
		t.Fatalf("after Down in the field: the marker shows %v, at line %d, place %d", cu.shown, cu.line, cu.col)
	}
	// Letters move the marker now, not type: the field has not the keyboard.
	tt.TypeKey(0, ui.KeyL, "l")
	if a.search.query != "ed" || cu.line != 0 || cu.col != 1 {
		t.Errorf("after L: the field holds %q, the marker at line %d, place %d", a.search.query, cu.line, cu.col)
	}
	// Down goes down the songs beside the top result, Up back up them.
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyUp)
	if cu.line != 1 || cu.col != 1 {
		t.Errorf("after Down, Down, Up: line %d, place %d", cu.line, cu.col)
	}
	tt.Key(0, ui.KeyEnter)
	if s := p.current(); s == nil || s.ID != "s2" || p.similarFor != "s2" {
		t.Errorf("Enter on the second song: playing %v", s)
	}
	// Left from the songs to the top result, and Enter opens the artist.
	tt.Key(0, ui.KeyUp)
	tt.Key(0, ui.KeyLeft)
	if cu.line != 0 || cu.col != 0 {
		t.Errorf("after Up and Left: line %d, place %d", cu.line, cu.col)
	}
	tt.Key(0, ui.KeyEnter)
	if a.router.Path() != "/artist/ar1" {
		t.Errorf("Enter on the top result: at %s", a.router.Path())
	}
	// A click in the field takes the keyboard back, and typing there puts
	// the marker away.
	click(t, tt, "Back")
	tt.Key(0, ui.KeyDown)
	click(t, tt, "Search")
	tt.Type(" sheeran")
	if cu.shown || a.search.query != "ed sheeran" {
		t.Errorf("typing again: the marker shows %v, the field holds %q", cu.shown, a.search.query)
	}
	// Away from the marker, the arrows scroll the page as they did.
	a.router.Push("/albums")
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	if cu.shown {
		t.Error("Down showed the marker with none shown")
	}
}

// The keys that go to search put the keyboard in the field's text, where
// what is typed searches, and Up from the top of what it found comes back.
func TestSearchShortcut(t *testing.T) {
	a := testApp(t)
	tt := ui.NewTester(a.view, 1240, 800)
	typeKeys := func(s string) {
		for _, r := range s {
			tt.TypeKey(0, ui.KeyA+ui.Key(r-'a'), string(r))
		}
	}
	// Whether a text input has the keyboard: the search page is titled
	// Search too, so Focused("Search") would not tell.
	typing := func() bool { _, ok := tt.TextCaret(); return ok }
	tt.Key(0, ui.KeySlash)
	if !typing() {
		t.Fatal("/ did not put the keyboard in the search field")
	}
	// Letters type, not move: L and K are the marker's keys too.
	typeKeys("light")
	if a.search.query != "light" || a.router.Location() != "/search?q=light" {
		t.Fatalf("after / and typing: the field holds %q, at %s", a.search.query, a.router.Location())
	}
	wantTexts(t, tt, "Nothing found for “light”")

	// From another page, with the keyboard elsewhere.
	click(t, tt, "Albums")
	if a.search.query != "" || typing() {
		t.Fatalf("on Albums: the field holds %q, focused %v", a.search.query, typing())
	}
	tt.Key(primary, ui.KeyK)
	typeKeys("perf")
	if a.search.query != "perf" || a.router.Location() != "/search?q=perf" {
		t.Fatalf("after %v K and typing: the field holds %q, at %s", primary, a.search.query, a.router.Location())
	}
	wantTexts(t, tt, "Top result", "Perfect")

	// Down goes to the top result, and Up from there back to the field.
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	cu := &a.cursor
	if !cu.shown || typing() {
		t.Fatalf("after Down: the marker shows %v, the field focused %v", cu.shown, typing())
	}
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if cu.shown || !typing() {
		t.Fatalf("after Up from the top result: the marker shows %v, the field focused %v", cu.shown, typing())
	}
	typeKeys("ect")
	if a.search.query != "perfect" {
		t.Errorf("typing after Up: the field holds %q", a.search.query)
	}
	// Escape empties it, and the keyboard stays.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.search.query != "" || !typing() {
		t.Errorf("after Escape: the field holds %q, focused %v", a.search.query, typing())
	}
	// So does its button.
	typeKeys("ed")
	click(t, tt, "Clear")
	if a.search.query != "" || !typing() {
		t.Errorf("after Clear: the field holds %q, focused %v", a.search.query, typing())
	}
}

// Playing fills the queue from the song chosen, and the queue's buttons
// move through it.
func TestQueue(t *testing.T) {
	a := testApp(t)
	tt := ui.NewTester(a.view, 1240, 800)
	a.router.Push("/album/al1")
	tt.Frame()
	click(t, tt, "Play")
	p := a.player
	if len(p.queue) != 2 || p.current() == nil || p.current().ID != "s1" {
		t.Fatalf("after Play: %d songs, at %d", len(p.queue), p.index)
	}
	tt.Frame()
	wantTexts(t, tt, "3:53", "4:23") // the songs' lengths, and the bar's
	click(t, tt, "Next")
	if p.current().ID != "s2" {
		t.Errorf("after Next: %v", p.current())
	}
	click(t, tt, "Next") // the end of the queue: it stays
	if p.current().ID != "s2" {
		t.Errorf("past the end: %v", p.current())
	}
	p.enqueue([]*library.Song{a.lib.Song("s3")})
	p.playNext([]*library.Song{a.lib.Song("s4")})
	if got := queueIDs(p); got != "s1 s2 s4 s3" {
		t.Errorf("the queue is %s", got)
	}
	click(t, tt, "Queue")
	wantTexts(t, tt, "NOW PLAYING", "NEXT IN QUEUE", "The A Team", "Formation")
	p.remove(2)
	if got := queueIDs(p); got != "s1 s2 s3" {
		t.Errorf("after removing: %s", got)
	}
	// Shuffle keeps the songs played and the one playing where they are,
	// and gives the order back.
	a.router.Push("/home") // where the player's Shuffle is the only one
	tt.Frame()
	click(t, tt, "Shuffle")
	if !a.settings.Shuffle || p.current().ID != "s2" || p.index != 1 || len(p.queue) != 3 {
		t.Errorf("shuffled: %s at %d", queueIDs(p), p.index)
	}
	click(t, tt, "Shuffle")
	if got := queueIDs(p); got != "s1 s2 s3" || p.index != 1 {
		t.Errorf("unshuffled: %s at %d", got, p.index)
	}
	click(t, tt, "Repeat")
	if a.settings.Repeat != repeatAll || p.following() != 2 {
		t.Errorf("repeat %d, then %d", a.settings.Repeat, p.following())
	}
	p.playIndex(2)
	if p.following() != 0 {
		t.Errorf("repeating all, after the last comes %d", p.following())
	}
	// Songs of the queue move to another place, and the one playing
	// stays the one playing.
	// Playing plays in order, and turns shuffling off: only Shuffle shuffles.
	p.setShuffle(true)
	p.play([]*library.Song{a.lib.Song("s1"), a.lib.Song("s2"), a.lib.Song("s3"), a.lib.Song("s4")}, 1)
	if got := queueIDs(p); got != "s1 s2 s3 s4" || p.index != 1 || a.settings.Shuffle {
		t.Errorf("played with shuffle on: %s at %d, shuffle %v", got, p.index, a.settings.Shuffle)
	}
	p.move([]int{3}, 2)
	if got := queueIDs(p); got != "s1 s2 s4 s3" || p.current().ID != "s2" {
		t.Errorf("after moving the last up: %s, playing %s", got, p.current().ID)
	}
	p.move([]int{2}, 4)
	if got := queueIDs(p); got != "s1 s2 s3 s4" || p.index != 1 {
		t.Errorf("after moving it to the end: %s at %d", got, p.index)
	}
	// A double click in the queue plays from there.
	tt.Frame()
	box, _ := tt.Find("The A Team")
	tt.ClickAt(box.X+4, box.Y+4)
	tt.ClickAt(box.X+4, box.Y+4)
	if p.current().ID != "s4" || p.index != 3 {
		t.Errorf("after a double click on a song of the queue: %s at %d", p.current().ID, p.index)
	}
	p.playIndex(1)
	// Dragged in the queue's panel.
	tt.Frame()
	from, ok1 := tt.Find("The A Team")
	to, ok2 := tt.Find("Formation")
	if !ok1 || !ok2 {
		t.Fatalf("the queue does not show its songs: %q", tt.Texts())
	}
	tt.Press(from.X+4, from.Y+from.H/2)
	for k := float32(1); k <= 4; k++ {
		tt.Move(from.X+4, from.Y+from.H/2+(to.Y+2-from.Y-from.H/2)*k/4)
	}
	tt.Release(to.X+4, to.Y+2)
	if got := queueIDs(p); got != "s1 s2 s4 s3" || p.current().ID != "s2" {
		t.Errorf("after dragging: %s, playing %s", got, p.current().ID)
	}
	a.player.playIndex(2)

	// A new library keeps the queue, on its own songs.
	a.setLibrary(library.Build(a.lib.Data))
	if p.current() != a.lib.Song("s4") {
		t.Error("the queue holds songs of the library before")
	}
}

// The queue comes back in the next run, paused where it was.
func TestQueueComesBack(t *testing.T) {
	a := testApp(t)
	a.player.play(a.lib.AlbumSongs("al1"), 1)
	a.player.enqueue([]*library.Song{a.lib.Song("s4")})
	a.saveQueue()
	a.queueWrites.Wait() // written on another goroutine

	b := newApp(a.dirs, true)
	useAccount(b, Account{Jellyfin: a.primary()})
	b.setLibrary(library.Build(a.lib.Data))
	p := b.player
	if got := queueIDs(p); got != "s1 s2 s4" || p.current() == nil || p.current().ID != "s2" {
		t.Fatalf("the queue that came back: %s at %d", got, p.index)
	}
	if st := p.state(); !st.Paused || !p.cold {
		t.Errorf("it came back playing: %+v", st)
	}
	tt := ui.NewTester(b.view, 1240, 800)
	wantTexts(t, tt, "Perfect")
	p.seek(42 * time.Second)
	if got := p.state().Position; got != 42*time.Second {
		t.Errorf("a seek before it plays: at %v", got)
	}
}

// The keys of the window leave typing alone, and the button over an
// album's picture plays it without opening it.
func TestKeysAndHover(t *testing.T) {
	a := testApp(t)
	tt := ui.NewTester(a.view, 1240, 800)
	a.player.play(a.lib.AlbumSongs("al1"), 0)
	tt.Frame()
	paused := func() bool { return a.player.paused }
	// Space plays and pauses.
	tt.Key(0, ui.KeySpace)
	if !paused() {
		t.Error("Space did not pause")
	}
	tt.Key(0, ui.KeySpace)
	if paused() {
		t.Error("Space did not play on")
	}
	tt.Key(primary|ui.Shift, ui.KeyRight)
	if a.player.current().ID != "s2" {
		t.Errorf("the next-song key: at %s", a.player.current().ID)
	}
	// But in the search field a space is a space, and the arrows move in
	// the text.
	click(t, tt, "Search")
	tt.Type("shape of")
	tt.Key(primary, ui.KeyLeft)
	if paused() || a.search.query != "shape of" || a.player.current().ID != "s2" {
		t.Errorf("typing: paused %v, the field holds %q, playing %s", paused(), a.search.query, a.player.current().ID)
	}
	// The pointer over an album shows its play button.
	a.router.Push("/albums")
	tt.Frame()
	if tt.HasText("Play Lemonade") {
		t.Fatal("the play button shows without the pointer")
	}
	box, ok := tt.Find("Lemonade")
	if !ok {
		t.Fatal("no album Lemonade")
	}
	// Over its picture, whether the box found is the tile's or its title's.
	if box.H > 100 {
		tt.Move(box.X+box.W/2, box.Y+box.W/2)
	} else {
		tt.Move(box.X+box.W/2, box.Y-60)
	}
	click(t, tt, "Play Lemonade")
	if a.router.Path() != "/albums" || a.player.current().ID != "s3" {
		t.Errorf("after the play button: at %s, playing %s", a.router.Path(), a.player.current().ID)
	}
}

func queueIDs(p *player) string {
	var ids []string
	for _, s := range p.queue {
		ids = append(ids, s.ID)
	}
	return strings.Join(ids, " ")
}

// Signed out, the window asks to sign in; signing out empties it.
func TestSignedOut(t *testing.T) {
	a := testApp(t)
	tt := ui.NewTester(a.view, 1240, 3200) // tall enough for all the settings
	a.router.Push("/settings")
	tt.Frame()
	click(t, tt, "Sign out")
	tt.Frame()
	click(t, tt, "Sign Out") // asked first
	tt.Frame()
	wantTexts(t, tt, "Sign in to your Jellyfin server", "Server", "Username", "Password")
	if a.signedIn() || !a.lib.IsEmpty() || a.clientNow() != nil {
		t.Error("signed out, the session or the library stays")
	}
	saved := loadSettings(a.dirs)
	if saved.Session != nil {
		t.Error("the settings on disk keep the session")
	}
}

// Every theme draws every page; a theme made in the editor is a file,
// and the one shown.
func TestThemes(t *testing.T) {
	a := testApp(t)
	tt := ui.NewTester(a.view, 1240, 800)
	for _, th := range a.themes.Themes() {
		a.settings.Theme = th.ID
		for _, path := range []string{"/home", "/album/al1", "/settings"} {
			a.router.Push(path)
			tt.Frame()
		}
		if got := a.pal.t.ID; got != th.ID {
			t.Errorf("showing %s, the palette is of %s", th.ID, got)
		}
	}
	a.settings.Theme = theme.DefaultDark
	a.router.Push("/settings")
	tt.Frame()
	click(t, tt, "New theme")
	if a.router.Path() != "/theme/"+theme.DefaultDark {
		t.Fatalf("at %s", a.router.Path())
	}
	tt.Frame()
	wantTexts(t, tt, "New theme", "Accent", "Background")
	if a.editing == nil {
		t.Fatal("no theme is being edited")
	}
	// The window shows a color as it changes.
	a.editing.colors["accent"] = ui.RGB(0, 255, 0)
	a.editing.changed()
	tt.Frame()
	if got := a.pal.accent; got.R != 0 || got.G != 255 {
		t.Errorf("the accent shown is %v", got)
	}
	click(t, tt, "Save")
	tt.Frame()
	saved := a.themes.Get(a.settings.Theme)
	if saved == nil || saved.BuiltIn || saved.Name != "Aurelia Dark Copy" || saved.Accent != (theme.Color{R: 0, G: 255, B: 0, A: 255}) {
		t.Fatalf("the theme saved: %+v (settings name %q)", saved, a.settings.Theme)
	}
	if _, err := os.Stat(saved.Path); err != nil {
		t.Error(err)
	}
	if a.editing != nil || a.router.Path() != "/settings" {
		t.Errorf("after saving: editing %v, at %s", a.editing != nil, a.router.Path())
	}
	// Themes of other programs come in as files.
	a.importThemeFiles([]string{filepath.Join("..", "theme", "testdata", "vscode-color-theme.json")})
	tt.Frame()
	if got := a.themes.Get(a.settings.Theme); got == nil || got.Name != "Night Owlish" || a.pal.t != got {
		t.Errorf("after importing: %+v", got)
	}
	wantTexts(t, tt, "Night Owlish", "Edit", "Delete")
	click(t, tt, "Delete")
	tt.Frame()
	for _, th := range a.themes.Themes() {
		if th.Name == "Night Owlish" {
			t.Error("the theme deleted is still a theme")
		}
	}
	if a.settings.Theme != "auto" {
		t.Errorf("after deleting, the theme is %q", a.settings.Theme)
	}
	// A file written by hand into the folder shows without a restart.
	os.WriteFile(filepath.Join(a.dirs.themes(), "mine.json"), []byte(`{"name": "Mine", "colors": {"background": "#102030", "accent": "#ff8800"}}`), 0o644)
	if !a.themes.Changed() || a.themes.Get("user-mine") == nil {
		t.Error("a theme written into the folder does not show")
	}
}

// A narrow window and a wide one both lay out.
func TestSizes(t *testing.T) {
	a := testApp(t)
	tt := ui.NewTester(a.view, 1240, 800)
	for _, size := range [][2]int{{860, 540}, {1920, 1200}, {1000, 700}} {
		tt.SetSize(size[0], size[1])
		a.settings.QueueOpen = size[0] > 900
		for _, path := range []string{"/home", "/albums", "/album/al1", "/songs", "/settings"} {
			a.router.Push(path)
			tt.Frame()
		}
	}
}

// wait runs what the app's goroutines hand back until cond holds.
func wait(t *testing.T, a *App, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(2 * time.Millisecond) {
		a.drain()
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("waited in vain for %s", what)
		}
	}
}

// Songs, albums and playlists download for offline: their files stay,
// play without the server, and go when removed.
func TestDownloads(t *testing.T) {
	served := map[string]int{}
	var mu sync.Mutex
	down := false
	a := testAppWith(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if down || !strings.HasPrefix(r.URL.Path, "/Audio/") {
			http.Error(w, "away", http.StatusServiceUnavailable)
			return
		}
		id := strings.Split(r.URL.Path, "/")[2]
		served[id]++
		w.Write([]byte("fLaC sound of " + id))
	}))
	d := a.downloads
	tt := ui.NewTester(a.view, 1240, 800)

	// An album, from its page.
	a.router.Push("/album/al1")
	tt.Frame()
	click(t, tt, "Download")
	wait(t, a, "the album's songs", func() bool { return d.done["s1"] && d.done["s2"] })
	al := a.lib.Album("al1")
	if st, _ := d.group(a.lib.AlbumSongs("al1")); st != dlDone || !d.albums["al1"] {
		t.Errorf("the album's state is %d", st)
	}
	if b, err := os.ReadFile(d.store.Path("s1")); err != nil || string(b) != "fLaC sound of s1" {
		t.Errorf("the file of s1: %q, %v", b, err)
	}
	tt.Frame()
	wantTexts(t, tt, "Downloaded: click to remove")
	// One song on its own, and one of a playlist.
	d.add(a.lib.Song("s3"))
	d.addPlaylist(a.lib.Playlist("p1"), []*library.Song{a.lib.Song("s4"), a.lib.Song("s1")})
	wait(t, a, "the other songs", func() bool { return d.done["s3"] && d.done["s4"] })
	if served["s1"] != 1 {
		t.Errorf("s1 was fetched %d times", served["s1"])
	}
	a.router.Push("/downloads")
	tt.Frame()
	wantTexts(t, tt, "Downloads", "Albums", "Divide", "Playlists", "Road trip", "Songs", "Formation", "The A Team")

	// The server goes away: what is downloaded still opens, and the
	// app says it is offline.
	mu.Lock()
	down = true
	mu.Unlock()
	f, err := a.player.trackOf(a.lib.Song("s3")).Open()
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(f)
	f.Close()
	if err != nil || string(b) != "fLaC sound of s3" {
		t.Errorf("offline, s3 reads %q, %v", b, err)
	}
	a.sync()
	wait(t, a, "the sync to fail", func() bool { return !a.syncing })
	tt.Frame()
	if !a.offline || !tt.HasText("Offline") {
		t.Error("the app does not say it is offline")
	}

	// It all comes back in the next run.
	b2 := newApp(a.dirs, true)
	if n := len(b2.downloads.done); n != 4 || !b2.downloads.albums["al1"] || b2.downloads.playlists["p1"] == nil {
		t.Errorf("the next run has %d songs downloaded", n)
	}

	// Removing: a song an album holds stays until the album goes.
	d.remove(a.lib.Song("s2"))
	if !d.done["s2"] {
		t.Error("a song of a downloaded album was removed on its own")
	}
	d.removeAlbum(al)
	if d.done["s2"] || d.store.Has("s2") || d.albums["al1"] {
		t.Error("the album's songs stay after it was removed")
	}
	if !d.done["s1"] {
		t.Error("a song the playlist holds went with the album")
	}
	d.removeAll()
	if len(d.songs) != 0 || len(d.store.Keys()) != 0 {
		t.Errorf("after removing all: %d songs, files %v", len(d.songs), d.store.Keys())
	}
	tt.Frame()
	wantTexts(t, tt, "Nothing downloaded")
}

// Space plays and pauses wherever the focus is, a button clicked last
// included; the arrows with Command go back and forward; and the sidebar
// comes back to where a section was left.
func TestShortcutsAndSections(t *testing.T) {
	a := testApp(t)
	tt := ui.NewTester(a.view, 1240, 800)
	a.player.play(a.lib.AlbumSongs("al1"), 0)
	tt.Frame()
	click(t, tt, "Albums")
	tt.Frame()
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if !a.player.paused || a.router.Path() != "/albums" {
		t.Errorf("Space after a click: paused %v, at %s", a.player.paused, a.router.Path())
	}
	tt.Key(0, ui.KeySpace)
	tt.Frame()

	// An artist's page, then Albums, then Artists again: the artist's.
	click(t, tt, "Artists")
	tt.Frame()
	click(t, tt, "Beyoncé")
	tt.Frame()
	if a.router.Path() != "/artist/ar2" {
		t.Fatalf("at %s, not the artist's page", a.router.Path())
	}
	click(t, tt, "Albums")
	tt.Frame()
	click(t, tt, "Artists")
	tt.Frame()
	if a.router.Path() != "/artist/ar2" {
		t.Errorf("Artists again: at %s, not where it was left", a.router.Path())
	}
	// Clicked from inside the section, its first page.
	click(t, tt, "Artists")
	tt.Frame()
	if a.router.Path() != "/artists" {
		t.Errorf("Artists clicked twice: at %s", a.router.Path())
	}

	tt.Key(primary, ui.KeyLeft)
	tt.Frame()
	if a.router.Path() != "/artist/ar2" {
		t.Errorf("Command+Left: at %s", a.router.Path())
	}
	tt.Key(primary, ui.KeyRight)
	tt.Frame()
	if a.router.Path() != "/artists" {
		t.Errorf("Command+Right: at %s", a.router.Path())
	}
	tt.Key(ui.Shift, ui.KeyRight)
	tt.Key(0, ui.KeyM)
	tt.Frame()
	if !a.settings.Muted {
		t.Error("M did not mute")
	}
	tt.Key(primary, ui.KeySlash)
	tt.Frame()
	wantTexts(t, tt, "Keyboard shortcuts", "Play or pause", "Space", "The next item, or the one below")
}

// J and K move a marker over the items of a page, Enter opens the one
// it is on, and the list scrolls to keep it in view.
func TestMarker(t *testing.T) {
	a := testApp(t)
	// A library of many albums, more than a window shows.
	d := library.Data{Version: 1, Artists: []library.Artist{{ID: "ar", Name: "Band"}}}
	for i := 0; i < 120; i++ {
		id := fmt.Sprintf("al%03d", i)
		d.Albums = append(d.Albums, library.Album{ID: id, Name: fmt.Sprintf("Album %03d", i), Artist: "Band", ArtistIDs: []string{"ar"}})
		d.Songs = append(d.Songs, library.Song{ID: "s" + id, Name: "Song of " + id, Album: fmt.Sprintf("Album %03d", i), AlbumID: id, Artist: "Band", Track: 1, Seconds: 100})
	}
	a.setLibrary(library.Build(d))
	tt := ui.NewTester(a.view, 1240, 800)
	a.router.Push("/albums")
	tt.Frame()
	cols := 0
	for range 3 {
		tt.Frame()
	}
	press := func(key ui.Key, n int) {
		for range n {
			tt.Key(0, key)
			for range 4 {
				tt.Frame() // the rows scrolled to are built in the frames after
			}
		}
	}
	press(ui.KeyJ, 1)
	if !a.cursor.shown || a.cursor.row != 1 || a.cursor.col != 0 {
		t.Fatalf("after J: %+v", a.cursor)
	}
	for _, it := range a.cursor.last {
		if it.row == 1 {
			cols++
		}
	}
	press(ui.KeyL, 2)
	press(ui.KeyJ, 1)
	if a.cursor.row != 2 || a.cursor.col != 2 {
		t.Errorf("right twice and down: row %d, place %d", a.cursor.row, a.cursor.col)
	}
	press(ui.KeyK, 1)
	press(ui.KeyH, 1)
	if a.cursor.row != 1 || a.cursor.col != 1 {
		t.Errorf("up and left: row %d, place %d", a.cursor.row, a.cursor.col)
	}
	// Far down the page, past what the window showed at first.
	press(ui.KeyJ, 14)
	if a.cursor.row != 15 {
		t.Errorf("down fourteen rows: at row %d", a.cursor.row)
	}
	want := fmt.Sprintf("Album %03d", 14*cols+1)
	if !tt.HasText(want) {
		t.Errorf("%s, where the marker is, does not show", want)
	}
	press(ui.KeyEnter, 1)
	if got := a.router.Path(); got != fmt.Sprintf("/album/al%03d", 14*cols+1) {
		t.Errorf("Enter: at %s", got)
	}
	// In a list of songs, Enter plays.
	a.router.Push("/songs")
	for range 3 {
		tt.Frame()
	}
	press(ui.KeyJ, 3)
	press(ui.KeyEnter, 1)
	if s := a.player.current(); s == nil || s.ID != "sal002" {
		t.Errorf("Enter on the third song: playing %v", s)
	}
	press(ui.KeyEscape, 1)
	if a.cursor.shown {
		t.Error("Escape left the marker")
	}
}

// The playlists that others made public stay out of sight until the
// settings ask for them.
func TestOthersPlaylists(t *testing.T) {
	a := testApp(t)
	a.setLibrary(library.Build(library.Data{Version: 1, Artists: a.lib.Artists, Albums: a.lib.Albums, Songs: a.lib.Songs,
		Playlists: append(a.lib.Playlists, library.Playlist{ID: "p2", Name: "Somebody's mix", Songs: 3, Others: true})}))
	tt := ui.NewTester(a.view, 1240, 800)
	a.router.Push("/playlists")
	tt.Frame()
	wantTexts(t, tt, "Road trip", "1 playlist")
	if tt.HasText("Somebody's mix") {
		t.Error("another's playlist shows unasked")
	}
	a.search.query = "mix"
	a.router.Push("/search?q=mix")
	tt.Frame()
	if tt.HasText("Somebody's mix") {
		t.Error("another's playlist is found unasked")
	}
	a.settings.OthersPlaylists = true
	tt.Frame()
	wantTexts(t, tt, "Somebody's mix")
	a.router.Push("/playlists")
	tt.Frame()
	wantTexts(t, tt, "Road trip", "Somebody's mix", "2 playlists")
}

// Home has the song of the queue among its small cards, to go on with,
// and the albums played last, which can be taken out of it.
func TestHomeContinues(t *testing.T) {
	a := testApp(t)
	tt := ui.NewTester(a.view, 1240, 900)
	tt.Frame()
	if tt.HasText("Jump back in") {
		t.Error("something to go back to, with nothing played and an empty queue")
	}
	wantTexts(t, tt, "Recently added", "Your top artists", "Your playlists")
	// A queue that came back from the last run: nothing plays yet.
	a.player.restore(a.lib.AlbumSongs("al1"), nil, 1, 0, 0, 42*time.Second)
	tt.Frame()
	wantTexts(t, tt, "Jump back in", "Perfect", "Continue · 0:42 of 4:23", "Resume")
	// And what plays now, with the button to pause it.
	a.player.play(a.lib.AlbumSongs("al1"), 0)
	tt.Frame()
	wantTexts(t, tt, "Shape of You", "Playing · 0:00 of 3:53")
	click(t, tt, "Pause")
	tt.Frame()
	if a.player.playing() {
		t.Error("the card's button did not pause")
	}
	wantTexts(t, tt, "Resume")

	// An album played lately is there until it is taken out, and again
	// once it is played again.
	a.lib.Song("s3").LastPlayed = time.Now().Add(-time.Hour).Unix()
	a.favGen++
	tt.Frame()
	if recent, _ := a.recentAlbums(); len(recent) != 1 || recent[0].ID != "al2" {
		t.Fatalf("the albums played lately: %v", recent)
	}
	if err := tt.RightClick("Lemonade"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Remove from Jump back in"); err != nil {
		t.Fatalf("%v; the menu: %q", err, tt.Menu())
	}
	tt.Frame()
	if recent, _ := a.recentAlbums(); len(recent) != 0 {
		t.Errorf("after taking it out: %v", recent)
	}
	a.lib.Song("s3").LastPlayed = time.Now().Add(time.Minute).Unix()
	a.favGen++
	if recent, _ := a.recentAlbums(); len(recent) != 1 {
		t.Errorf("played again, it is not back: %v", recent)
	}
}

// A version found as the app opens is offered in place of the app, with
// what is new in it; declined, the app shows, and it is not offered
// again in this run.
func TestUpdateOffer(t *testing.T) {
	a := testApp(t)
	tt := ui.NewTester(a.view, 1240, 800)
	tt.Frame()
	a.updates.available = &mygo.Update{Version: "9.9.9", Notes: "## 9.9.9\n\n- A first thing, told over\n  two lines.\n- A `second` thing.\n"}
	a.updates.offer = true
	tt.Frame()
	wantTexts(t, tt, "Aurelia 9.9.9 is here", "WHAT IS NEW", "A first thing, told over two lines.", "A second thing.", "Update and reopen", "Not now")
	if tt.HasText("Albums") {
		t.Error("the app shows behind the offer")
	}
	click(t, tt, "Not now")
	tt.Frame()
	wantTexts(t, tt, "Albums", "Good")
	if a.updates.offer || a.updates.declined != "9.9.9" {
		t.Errorf("after Not now: %+v", a.updates)
	}
}

// The record shows in place of the app, with its few buttons, and
// Escape comes back.
func TestStage(t *testing.T) {
	a := testApp(t)
	tt := ui.NewTester(a.view, 1240, 800)
	tt.Frame()
	a.openStage()
	if a.stage.on {
		t.Fatal("the record shows with nothing playing")
	}
	a.player.play(a.lib.AlbumSongs("al1"), 0)
	tt.Frame()
	click(t, tt, "Now Playing")
	tt.Frame()
	if !a.stage.on || tt.HasText("Albums") {
		t.Fatalf("after its button: on %v, the app behind %v", a.stage.on, tt.HasText("Albums"))
	}
	tt.Move(300, 300)
	tt.Frame()
	wantTexts(t, tt, "Back to Aurelia", "Full screen", "In a small window of its own", "Pause", "Next")
	// The lyrics' page is a button away, when the song has lyrics.
	if tt.HasText("All the lyrics") {
		t.Error("a song without lyrics has a button for them")
	}
	a.stage.lines = []jellyfin.LyricLine{{Text: "one", Start: 0}}
	a.lyrics.bySong = map[string][]jellyfin.LyricLine{a.player.current().ID: a.stage.lines}
	tt.Move(310, 300)
	tt.Frame()
	click(t, tt, "All the lyrics")
	tt.Frame()
	if a.stage.on || a.router.Path() != "/lyrics" {
		t.Fatalf("after All the lyrics: on %v, at %s", a.stage.on, a.router.Path())
	}
	a.openStage()
	tt.Frame()
	// The keys still play and pause.
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if a.player.playing() {
		t.Error("Space did not pause on the stage")
	}
	// It adapts to a window as small as the small one.
	tt.SetSize(miniMinW, miniMinH)
	tt.Frame()
	tt.SetSize(1240, 800)
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if a.stage.on || !tt.HasText("Albums") {
		t.Errorf("after Escape: on %v", a.stage.on)
	}
}

// A narrow window puts the sidebar away and keeps what plays; its button
// brings the sidebar back, as it puts it away in a wide one.
func TestNarrowWindow(t *testing.T) {
	a := testApp(t)
	tt := ui.NewTester(a.view, windowMinW, windowMinH)
	a.player.play(a.lib.AlbumSongs("al1"), 0)
	tt.Frame()
	if tt.HasText("PLAYLISTS") || tt.HasText("Shuffle") || tt.HasText("Volume") {
		t.Errorf("the smallest window shows what it has no room for: %q", tt.Texts())
	}
	wantTexts(t, tt, "Show the sidebar", "Back", "Search", "Pause", "Next", "Now Playing", playerMoreLabel)
	click(t, tt, "Show the sidebar")
	tt.Frame()
	wantTexts(t, tt, "PLAYLISTS", "Albums")
	click(t, tt, "Albums")
	tt.Frame()
	tt.Frame()
	if a.router.Path() != "/albums" || tt.HasText("PLAYLISTS") {
		t.Errorf("after choosing a page: at %s, the sidebar still shows %v", a.router.Path(), tt.HasText("PLAYLISTS"))
	}
	wantTexts(t, tt, "Divide", "Lemonade")
	// Wide again, the sidebar is back, and stays away when asked.
	tt.SetSize(1240, 800)
	tt.Frame()
	wantTexts(t, tt, "PLAYLISTS", "Shuffle", "Volume", "Hide the sidebar")
	tt.Key(primary, ui.KeyB)
	tt.Frame()
	if tt.HasText("PLAYLISTS") || !a.settings.SidebarHidden {
		t.Error("Command+B did not put the sidebar away")
	}
	click(t, tt, "Show the sidebar")
	tt.Frame()
	wantTexts(t, tt, "PLAYLISTS")
	if a.sidebarWidth() != sidebarW {
		t.Errorf("the sidebar is %v wide", a.sidebarWidth())
	}
	a.settings.SidebarW = 9999
	if a.sidebarWidth() != sidebarMax {
		t.Errorf("a width past the most gives %v", a.sidebarWidth())
	}
}

// TestPlayOn: a song the engine could not open ahead is played when its
// turn comes, not given up on, and Play after the music stopped plays on
// from the song after.
func TestPlayOn(t *testing.T) {
	a := testApp(t)
	p := a.player
	songs := []*library.Song{a.lib.Song("s1"), a.lib.Song("s2"), a.lib.Song("s3")}
	p.play(songs, 0)
	p.onEvent(audio.Event{Kind: audio.Ended, TrackID: "s1"})
	if p.finished || p.current().ID != "s2" {
		t.Errorf("after s1 ended with s2 to come: playing %s, finished %v", p.current().ID, p.finished)
	}
	p.onEvent(audio.Event{Kind: audio.Ended, TrackID: "s2"})
	p.onEvent(audio.Event{Kind: audio.Ended, TrackID: "s3"})
	if !p.finished {
		t.Fatal("the queue's end does not stop the music")
	}
	// Songs added after the end are what Play plays.
	p.enqueue([]*library.Song{a.lib.Song("s4")})
	p.toggle()
	if p.finished || p.current().ID != "s4" {
		t.Errorf("Play after adding to an ended queue: playing %s, finished %v", p.current().ID, p.finished)
	}
	// With nothing after, it starts again from the top.
	p.onEvent(audio.Event{Kind: audio.Ended, TrackID: "s4"})
	p.toggle()
	if p.current().ID != "s1" {
		t.Errorf("Play after the end: playing %s", p.current().ID)
	}
}

// The player bar's "…" holds the sleep timer and where the music plays,
// and in a narrow window shuffle and repeat; the timer set, it says so.
// The keys of what left the bar still work.
func TestPlayerMore(t *testing.T) {
	a := testApp(t)
	tt := ui.NewTester(a.view, 1240, 800)
	a.player.play(a.lib.AlbumSongs("al1"), 0)
	tt.Frame()
	for _, gone := range []string{"Lyrics", "Sleep timer", "Play on another device", "The record and the lyrics"} {
		if tt.HasText(gone) {
			t.Errorf("the bar still has %q", gone)
		}
	}
	wantTexts(t, tt, "Now Playing", "Queue", "Shuffle", "Repeat", playerMoreLabel)
	click(t, tt, playerMoreLabel)
	tt.Frame()
	if got := strings.Join(tt.Menu(), ","); got != "Sleep Timer,Play On,Spatial Audio,Vinyl" {
		t.Errorf("a wide window's menu: %s", got)
	}
	if err := tt.ChooseMenuItem("Vinyl"); err != nil {
		t.Fatalf("%v; the menu: %q", err, tt.Menu())
	}
	tt.Frame()
	if !a.settings.Vinyl {
		t.Error("Vinyl in the menu did not turn it on")
	}
	click(t, tt, playerMoreLabel)
	tt.Frame()
	if err := tt.ChooseMenuItem("Sleep Timer", "In 30 minutes"); err != nil {
		t.Fatalf("%v; the menu: %q", err, tt.Menu())
	}
	tt.Frame()
	if a.player.sleep.mode != sleepTime {
		t.Errorf("the timer is %+v", a.player.sleep)
	}
	click(t, tt, playerMoreLabel)
	tt.Frame()
	if err := tt.ChooseMenuItem("Sleep Timer", "Turn Off"); err != nil {
		t.Fatalf("%v; the menu: %q", err, tt.Menu())
	}
	if a.player.sleep.mode != "" {
		t.Errorf("turned off, the timer is %+v", a.player.sleep)
	}

	// Narrow, shuffle and repeat are in it.
	tt.SetSize(windowMinW, windowMinH)
	tt.Frame()
	click(t, tt, playerMoreLabel)
	tt.Frame()
	if got := strings.Join(tt.Menu(), ","); got != "Shuffle,Repeat,-,Sleep Timer,Play On,Spatial Audio,Vinyl" {
		t.Errorf("a narrow window's menu: %s", got)
	}
	if err := tt.ChooseMenuItem("Shuffle"); err != nil {
		t.Fatal(err)
	}
	click(t, tt, playerMoreLabel)
	tt.Frame()
	if err := tt.ChooseMenuItem("Repeat", "One"); err != nil {
		t.Fatal(err)
	}
	if !a.settings.Shuffle || a.settings.Repeat != repeatOne {
		t.Errorf("from the menu: shuffle %v, repeat %d", a.settings.Shuffle, a.settings.Repeat)
	}

	// The keys: the lyrics' page, and the record.
	tt.SetSize(1240, 800)
	tt.Key(move, ui.KeyL)
	tt.Frame()
	if a.router.Path() != "/lyrics" {
		t.Errorf("Alt+Shift+L went to %s", a.router.Path())
	}
	tt.Key(0, ui.KeyV)
	tt.Frame()
	if !a.stage.on {
		t.Error("V did not show the record")
	}
}

// A narrow page keeps Play and Shuffle in its head's row, and puts the
// heart and the download under "…", so that the row never wraps.
func TestNarrowHero(t *testing.T) {
	a := testApp(t)
	tt := ui.NewTester(a.view, windowMinW, windowMinH)
	a.router.Push("/album/al1")
	tt.Frame()
	wantTexts(t, tt, "Play", "Shuffle", "More")
	for _, gone := range []string{"Add to Favorites", "Download"} {
		if tt.HasText(gone) {
			t.Errorf("a narrow album's head still shows %q", gone)
		}
	}
	click(t, tt, "More")
	tt.Frame()
	if err := tt.ChooseMenuItem("Add to Favorites"); err != nil {
		t.Fatalf("%v; the menu: %q", err, tt.Menu())
	}
	if !a.lib.Album("al1").Favorite {
		t.Error("the album is not a favorite")
	}
	// A playlist's menu has no download of its own: the head adds it.
	a.pages.fetched, a.pages.fetching, a.pages.fetchErr = map[string][]*library.Song{"playlist:p1": {a.lib.Song("s1")}}, map[string]bool{}, map[string]string{}
	a.router.Push("/playlist/p1")
	tt.Frame()
	tt.Frame()
	click(t, tt, "More")
	tt.Frame()
	if m := tt.Menu(); !slices.Contains(m, "Download") {
		t.Errorf("a narrow playlist's menu: %q", m)
	}
	// Wide, they are buttons again.
	tt.CloseMenu()
	tt.SetSize(1240, 800)
	a.router.Push("/album/al1")
	tt.Frame()
	wantTexts(t, tt, "Remove from Favorites", "Download")
}
