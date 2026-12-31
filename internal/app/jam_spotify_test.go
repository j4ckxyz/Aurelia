package app

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"aurelia/internal/audio"
	"aurelia/internal/jam"
	"aurelia/internal/jam/jamtest"
	"aurelia/internal/library"
	"aurelia/internal/spotify"
)

// spot are songs of Spotify's, with IDs of its form.
var spot = []library.Song{
	{ID: "4uLU6hMCjMI75M1A2tKUQC", Name: "Never Gonna Give You Up", Artist: "Rick Astley", Album: "Whenever", AlbumID: "6N9PS4QXF1D0OWPk0Sxtb4", ImageItem: "6N9PS4QXF1D0OWPk0Sxtb4", ImageTag: "640=ab67616d0000b273aa|64=ab67616d00004851aa", Seconds: 213},
	{ID: "7GhIk7Il098yCjg4BQjzvb", Name: "Never Too Much", Artist: "Luther Vandross", Album: "Never Too Much", ImageItem: "2gNPnKP1PDkB5SZz3IMKuX", ImageTag: "640=ab67616d0000b273bb", Seconds: 226},
}

// withSpotify signs a in to Spotify too, playing its songs in Aurelia when
// here is set; the songs it asked Spotify for are sent to the channel.
func withSpotify(t *testing.T, a *App, here bool) (asked chan string) {
	t.Helper()
	if len(a.accounts()) > 0 {
		// The songs the library has are the server's, as a merge has them.
		for i := range a.lib.Songs {
			a.lib.Songs[i].Owners = library.Of(a.accounts()[0].slot)
		}
	}
	useAccount(a, Account{Spotify: &spotify.Session{ClientID: strings.Repeat("0", 32), AccessToken: "t", UserID: "u", UserName: "Ada", Expiry: time.Now().Add(time.Hour)}})
	asked = make(chan string, 20)
	a.settings.SpotifyHere = here
	a.here.standIn = func(id string) (*audio.File, error) {
		asked <- id
		return a.player.cache.Open("standin-"+id, func(ctx context.Context) (*http.Request, error) { return nil, errors.New("a stand-in") })
	}
	return asked
}

// jammed is a host and a guest of a server of its own, in its Jam.
func jammed(t *testing.T, hostSpotify bool) (host, guest *App, apps []*App) {
	t.Helper()
	host = testAppWith(t, streams)
	if hostSpotify {
		withSpotify(t, host, true)
	}
	host.startJam()
	if host.jam.host == nil {
		t.Fatal("no Jam")
	}
	t.Cleanup(host.stopJam)
	guest = guestOf(t, host, "Bo", "srv2")
	return host, guest, []*App{host, guest}
}

// The host plays Spotify's songs in a Jam, and a guest with Spotify too
// plays them from there, itself: no sound of theirs goes over the Jam.
func TestJamSpotify(t *testing.T) {
	host, guest, apps := jammed(t, true)
	asked := withSpotify(t, guest, true)
	songs := host.lib.AddSongs(spot)
	queue := []*library.Song{songs[0], host.lib.Song("s1"), songs[1]}
	host.player.play(queue, 0)
	if len(host.player.queue) != 3 || host.player.far != nil {
		t.Fatalf("the host plays %d of 3 songs, on another device %v", len(host.player.queue), host.player.far != nil)
	}
	host.jamPublish()
	gp := guest.player
	both(t, apps, "the song", func() bool { return gp.current() != nil })
	cur := gp.current()
	if cur.ID != spot[0].ID || guest.foreign(cur) || !guest.spotifySong(cur) || guest.songKey(cur) != "spotify/"+spot[0].ID || !gp.playing() || guest.jam.silent != "" || gp.track == nil {
		t.Fatalf("the guest plays %+v, key %s, foreign %v, silent %q", cur, guest.songKey(cur), guest.foreign(cur), guest.jam.silent)
	}
	if f, err := gp.track.Open(); err == nil {
		defer f.Close()
	}
	if id := <-asked; id != spot[0].ID {
		t.Errorf("asked Spotify for %s", id)
	}
	// Its file is no guest's to ask of the host, nor of a guest.
	for _, a := range apps {
		if rc, _, err := a.jam.share.openMedia("spotify/" + spot[0].ID); err == nil {
			rc.Close()
			t.Error("a Jam gives away a song of Spotify's")
		}
	}
	resp, err := jam.Client().Get(guest.jam.guest.MediaURL("spotify/" + spot[0].ID))
	if err != nil || resp.StatusCode == http.StatusOK {
		t.Errorf("asked of the host: %v %v", resp, err)
	}
	// The host's song between them comes through the host.
	host.player.skip()
	host.jamPublish()
	both(t, apps, "the host's own song", func() bool { return gp.current() != nil && gp.current().Name == "Shape of You" })
	if !guest.foreign(gp.current()) {
		t.Error("the host's own song is taken for the guest's")
	}
	// The guest adds one of Spotify's.
	gp.enqueue(guest.lib.AddSongs(spot[1:]))
	both(t, apps, "the guest's song", func() bool { return len(host.player.queue) == 4 })
	if s := host.player.queue[2]; s.ID != spot[1].ID || !host.spotifySong(s) || host.foreign(s) || host.jam.by[s] != "Bo" {
		t.Errorf("added: %+v by %q", s, host.jam.by[s])
	}
	// A guest who leaves takes none of Spotify's songs away.
	guest.leaveJam(true)
	both(t, apps, "the guest gone", func() bool { return len(host.jam.members) == 0 })
	if len(host.player.queue) != 4 {
		t.Errorf("%d songs left", len(host.player.queue))
	}
}

// A guest who does not play Spotify's songs is told why it hears nothing,
// sees where the Jam is, and hears the next song that is not Spotify's; as
// it turns Spotify on, it hears the song that plays.
func TestJamSpotifyUnheard(t *testing.T) {
	for _, account := range []bool{false, true} {
		host, guest, apps := jammed(t, true)
		if account {
			withSpotify(t, guest, false)
		}
		toasts = nil
		songs := host.lib.AddSongs(spot)
		host.player.play([]*library.Song{songs[0], host.lib.Song("s1")}, 0)
		host.jamPublish()
		gp := guest.player
		both(t, apps, "the song", func() bool { return gp.current() != nil })
		at := gp.state().Position
		time.Sleep(20 * time.Millisecond)
		guest.jamTick()
		if gp.current().Name != spot[0].Name || gp.track != nil || gp.far != nil || !gp.playing() || guest.jam.silent != jamHearSpotify || gp.state().Position <= at {
			t.Fatalf("account %v: plays %v, silent %q, from %v to %v", account, gp.track, guest.jam.silent, at, gp.state().Position)
		}
		if n := len(toasts); n != 1 || toasts[0].Description != jamHearSpotify {
			t.Errorf("told %d times: %+v", n, toasts)
		}
		if u := guest.imageURL(gp.current().ImageItem, gp.current().ImageTag, 300); u != "https://i.scdn.co/image/ab67616d0000b273aa" {
			t.Errorf("its picture is at %q", u)
		}
		// What Spotify plays elsewhere does not take the Jam's place.
		guest.mirrorSpotify(&spotify.PlaybackState{IsPlaying: true, Item: &spotify.Track{ID: spot[1].ID, Type: "track"}, Device: spotify.Device{ID: "phone"}}, nil)
		if gp.far != nil {
			t.Error("Spotify's app takes the player over in a Jam")
		}
		gt := ui.NewTester(guest.view, 1240, 900)
		guest.openJam()
		gt.Frame()
		wantTexts(t, gt, jamHearSpotify)
		if account {
			guest.settings.SpotifyHere = true
			guest.jamTick()
			if gp.track == nil || guest.jam.silent != "" || !gp.playing() {
				t.Errorf("turned on: plays %v, silent %q", gp.track, guest.jam.silent)
			}
		}
		host.player.skip()
		host.jamPublish()
		both(t, apps, "the next song", func() bool { return gp.current() != nil && gp.current().Name == "Shape of You" })
		if gp.track == nil || guest.jam.silent != "" {
			t.Errorf("the next song: plays %v, silent %q", gp.track, guest.jam.silent)
		}
	}
}

// A host who does not play Spotify's songs in Aurelia has none in its Jam:
// they are left out of its queue, and a guest cannot add them.
func TestJamHostWithoutSpotify(t *testing.T) {
	host := testAppWith(t, streams)
	withSpotify(t, host, false)
	songs := host.lib.AddSongs(spot)
	p := host.player
	p.queue, p.index = []*library.Song{songs[0], host.lib.Song("s1"), songs[1], host.lib.Song("s2")}, 1
	host.startJam()
	t.Cleanup(host.stopJam)
	if len(p.queue) != 2 || p.index != 0 || p.current().ID != "s1" {
		t.Fatalf("%d songs, at %d", len(p.queue), p.index)
	}
	guest := guestOf(t, host, "Bo", "srv2")
	withSpotify(t, guest, true)
	apps := []*App{host, guest}
	host.jamPublish()
	both(t, apps, "the queue", func() bool { return guest.jam.state != nil && len(guest.player.queue) == 2 })
	toasts = nil
	guest.player.enqueue(guest.lib.AddSongs(spot))
	if len(toasts) != 1 || !strings.Contains(toasts[0].Title, "does not play Spotify") {
		t.Errorf("told: %+v", toasts)
	}
	// One that says so anyway is not heeded.
	guest.jam.guest.Ask(jam.Ask{Op: jam.OpAdd, Songs: []jam.Song{{Server: jam.SpotifyServer, Song: spot[0]}, {Server: "srv2", Song: library.Song{ID: "s4", Name: "The A Team"}}}})
	both(t, apps, "the other song", func() bool { return len(p.queue) == 3 })
	if p.queue[1].ID != "s4" {
		t.Errorf("added %+v", p.queue[1])
	}
}

// Signed in to Spotify alone, a Jam is held and joined.
func TestJamSpotifyOnly(t *testing.T) {
	host := newTestApp(t)
	withSpotify(t, host, true)
	host.startJam()
	if host.jam.host == nil || host.jamName() != "Ada" {
		t.Fatalf("no Jam of %s's", host.jamName())
	}
	t.Cleanup(host.stopJam)
	guest := guestOf(t, host, "Bo", "srv2")
	apps := []*App{host, guest}
	host.player.play(host.lib.AddSongs(spot), 1)
	host.jamPublish()
	both(t, apps, "the song", func() bool { return guest.player.current() != nil })
	// A server's song from the guest plays through it, though Spotify is
	// the host's only account.
	guest.player.enqueue(songsOf(guest, "s4"))
	both(t, apps, "the guest's song", func() bool { return len(host.player.queue) == 3 })
	s := host.player.queue[2]
	if !host.foreign(s) || host.spotifySong(s) {
		t.Fatalf("a server's song is taken for Spotify's")
	}
	if got := readAll(t, host.player.trackOf(s).Open); !strings.HasPrefix(got, "the file of s4") {
		t.Errorf("the guest's song: %.20q", got)
	}
}

// A song that does not play for a guest is waited out, not skipped: the
// host says what plays.
func TestJamSongFails(t *testing.T) {
	host, guest, apps := jammed(t, false)
	host.player.play(host.lib.AlbumSongs("al1"), 0)
	host.jamPublish()
	gp := guest.player
	both(t, apps, "the song", func() bool { return gp.current() != nil })
	toasts = nil
	for range 3 {
		gp.onEvent(audio.Event{Kind: audio.Failed, TrackID: gp.current().ID, Err: errors.New("no")})
		guest.jamTick()
	}
	if gp.index != 0 || len(toasts) != 1 || guest.jam.silent == "" || gp.track != nil {
		t.Fatalf("at %d, told %d times, silent %q", gp.index, len(toasts), guest.jam.silent)
	}
	guest.jam.failed[guest.songKey(gp.current())] = time.Now().Add(-jamRetry)
	guest.jamTick()
	if gp.track == nil || guest.jam.silent != "" {
		t.Error("it is not tried again")
	}
}

// No ask of a guest's ends the host's app: places, moves and modes are any
// numbers.
func TestJamWildAsks(t *testing.T) {
	host := testAppWith(t, streams)
	host.startJam()
	t.Cleanup(host.stopJam)
	h := host.jam.host
	var songs []*library.Song
	for range 12 {
		songs = append(songs, host.lib.Song("s1"), host.lib.Song("s2"))
	}
	const least, most = -1 << 63, 1<<63 - 1
	for _, op := range []string{jam.OpPlay, jam.OpRemove, jam.OpMove, jam.OpSeek, jam.OpRepeat, jam.OpAdd, jam.OpNext, jam.OpShuffle, jam.OpSkip, jam.OpPrevious, jam.OpClear, "?"} {
		for _, at := range []int{least, least + 5, -1, 0, 30, most - 1, most} {
			for _, key := range []string{"srv/s1", "nothing", ""} {
				host.player.play(songs, 0)
				host.player.playIndex(22) // past where what is published begins
				host.jamPublish()
				if host.jam.pubBase == 0 {
					t.Fatal("the whole queue is published")
				}
				host.jamAsked(h, jam.Member{Name: "Bo"}, jam.Ask{Op: op, At: []int{at, at}, Keys: []string{key, key, key}, To: at, Position: int64(at), Mode: at, Songs: []jam.Song{{}, {Server: "x"}}})
				if d := host.player.state().Position; d < 0 {
					t.Errorf("%s to %d: at %v", op, at, d)
				}
			}
		}
	}
}

// A guest through a relay plays the host's songs and sees their pictures
// by the app's own clients, as the player and the pages ask for them.
func TestJamThroughRelay(t *testing.T) {
	rs := httptest.NewServer(&jamtest.Relay{})
	defer rs.Close()
	old := publicRelay
	publicRelay = rs.URL
	defer func() { publicRelay = old }()
	var pictures atomic.Int64
	host := testAppWith(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/Items/") {
			pictures.Add(1)
			io.WriteString(w, "a picture")
			return
		}
		streams(w, r)
	}))
	host.startJam()
	t.Cleanup(host.stopJam)
	both(t, []*App{host}, "the relay", func() bool { return host.jam.relayAddr != "" })
	guest := testAppWith(t, streams)
	guest.primary().ServerID = "srv2"
	target, ok := jam.ParseTarget(host.jamInvite())
	if !ok || target.Via == "" {
		t.Fatalf("the invite %s", host.jamInvite())
	}
	target.Addr = "" // another network: the relay is all there is
	guest.joinTarget(target)
	apps := []*App{host, guest}
	both(t, apps, "the guest in", func() bool { return guest.jam.guest != nil })
	t.Cleanup(guest.stopJam)
	s := host.lib.Song("s2")
	s.ImageItem, s.ImageTag = "al1", "tag"
	host.player.play([]*library.Song{s}, 0)
	host.jamPublish()
	both(t, apps, "the song", func() bool { return guest.player.current() != nil })
	cur := guest.player.current()
	if got := readAll(t, guest.player.trackOf(cur).Open); !strings.HasPrefix(got, "the file of s2") {
		t.Errorf("the song through the relay: %.20q", got)
	}
	u := guest.imageURL(cur.ImageItem, cur.ImageTag, 300)
	resp, err := http.Get(u) // as the pictures are asked for: by the default transport
	if err != nil {
		t.Fatalf("the picture through the relay: %v", err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "a picture" || pictures.Load() != 1 {
		t.Errorf("the picture: %q", b)
	}
	// With the code alone, on another network, the host is asked.
	third := testAppWith(t, streams)
	third.joinTarget(jam.Target{Via: strings.SplitN(target.Via, "#", 2)[0], Code: host.jam.host.Code()})
	apps = append(apps, third)
	both(t, apps, "the host asked", func() bool { return len(host.jam.requests) == 1 && third.jam.waiting })
	host.answerJam(host.jam.requests[0].ID, true)
	both(t, apps, "let in", func() bool { return third.jam.guest != nil && len(host.jam.members) == 2 })
	third.stopJam()
}
