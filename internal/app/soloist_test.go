package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"aurelia/internal/audio"
	"aurelia/internal/library"
	"aurelia/internal/soloist"
	"aurelia/internal/soloist/soloisttest"
)

// withSoloist has a play Spotify's songs by a stand-in for Soloist, beside
// an engine that keeps real time on no sound card.
func withSoloist(t *testing.T, a *App) *soloisttest.Server {
	t.Helper()
	withSpotify(t, a, true)
	a.here.standIn = nil
	s := soloisttest.New()
	t.Cleanup(s.Close)
	a.voice.found = true
	a.settings.SoloistKey, a.settings.SoloistPaired = true, true
	a.voice.standIn = func(notify func()) (*soloist.Player, error) {
		return soloist.Dial(context.Background(), s.Addr(), notify)
	}
	a.player.engine = audio.NewClock(44100, func(ev audio.Event) { a.update(func() { a.player.onEvent(ev) }) })
	t.Cleanup(func() {
		if a.voice.sp != nil {
			a.voice.sp.Close()
		}
		a.player.engine.Close()
	})
	return s
}

// ticking runs apps, as their clocks do, until something holds.
func ticking(t *testing.T, apps []*App, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		for _, a := range apps {
			a.drain()
			a.jamTick()
			a.voiceTick()
		}
		if ok() {
			return
		}
		if time.Now().After(end) {
			t.Fatal("never: " + what)
		}
	}
}

// inStep reports whether Soloist plays a song, as far in it as an engine
// is.
func inStep(s *soloisttest.Server, a *App, song string, within time.Duration) bool {
	uri, status, at, _ := s.Doing()
	off := at - a.player.engine.State().Position
	return uri == "spotify:track:"+song && status == "playing" && off < within && off > -within && !a.voice.loading
}

func TestSoloistPlays(t *testing.T) {
	a := testAppWith(t, streams)
	s := withSoloist(t, a)
	apps := []*App{a}
	p := a.player
	songs := a.lib.AddSongs(spot)
	p.play([]*library.Song{songs[0], songs[1]}, 0)
	if p.far != nil || !p.track.Elsewhere {
		t.Fatalf("the song does not play here: far %v", p.far)
	}
	const near = 60 * time.Millisecond
	a.settings.Volume = 0.3
	p.applyVolume()
	ticking(t, apps, "the song", func() bool { return inStep(s, a, spot[0].ID, near) })
	// Spotify sets a volume of its own, of another device's.
	s.PressVolume(100)
	ticking(t, apps, "the volume again", func() bool { _, _, _, v := s.Doing(); return v == 30 })
	if p.state().Buffering || !p.playing() {
		t.Error("it plays, and shows as loading")
	}

	// Moved, paused, and moved while paused.
	p.seek(100 * time.Second)
	ticking(t, apps, "the move", func() bool {
		return inStep(s, a, spot[0].ID, near) && p.state().Position >= 100*time.Second
	})
	p.toggle()
	ticking(t, apps, "the pause", func() bool { _, st, _, _ := s.Doing(); return st == "paused" })
	p.seek(20 * time.Second)
	p.toggle()
	ticking(t, apps, "played on", func() bool {
		return inStep(s, a, spot[0].ID, near) && p.state().Position < 25*time.Second
	})
	// Paused and played on at once, the pause on its way still.
	p.toggle()
	a.voiceTick()
	p.toggle()
	ticking(t, apps, "played on at once", func() bool { return inStep(s, a, spot[0].ID, near) })

	// The volume, and muting.
	a.settings.Volume = 0.4
	p.applyVolume()
	ticking(t, apps, "the volume", func() bool { _, _, _, v := s.Doing(); return v == 40 })
	a.settings.Muted = true
	p.applyVolume()
	ticking(t, apps, "muted", func() bool { _, _, _, v := s.Doing(); return v == 0 })
	a.settings.Muted = false
	p.applyVolume()

	p.skip()
	ticking(t, apps, "the next song", func() bool { return inStep(s, a, spot[1].ID, near) && p.index == 1 })

	// A song of a server's: Soloist is quiet.
	p.play([]*library.Song{a.lib.Song("s1")}, 0)
	ticking(t, apps, "quiet", func() bool { _, st, _, _ := s.Doing(); return st == "paused" })
	if p.track.Elsewhere {
		t.Error("a server's song is Soloist's")
	}
}

// A song begun from its middle is not heard from its start first.
func TestSoloistFromTheMiddle(t *testing.T) {
	a := testAppWith(t, streams)
	s := withSoloist(t, a)
	s.Delay = 200 * time.Millisecond
	a.settings.Volume = 0.8
	p := a.player
	p.queue, p.index = a.lib.AddSongs(spot), 0
	p.cold, p.paused, p.resumeAt = true, true, time.Minute
	p.applyVolume()
	p.toggle()
	ticking(t, []*App{a}, "the song", func() bool {
		_, _, _, vol := s.Doing()
		return inStep(s, a, spot[0].ID, 60*time.Millisecond) && vol == 80
	})
	if at := p.state().Position; at < time.Minute || at > 65*time.Second {
		t.Errorf("it plays from %v", at)
	}
	if loud := s.Loud(); slices.Contains(loud, "spotify:track:"+spot[0].ID+"@0s") {
		t.Errorf("heard: %v", loud)
	}
}

// Songs follow each other, and nothing of Spotify's own choice after them.
func TestSoloistEnds(t *testing.T) {
	a := testAppWith(t, streams)
	s := withSoloist(t, a)
	s.Length = 1200 * time.Millisecond
	songs := a.lib.AddSongs(spot)
	songs[0].Seconds, songs[1].Seconds = 1.2, 6 // the second is shorter than the library has it
	p := a.player
	p.play(songs, 0)
	// The engine may be moved toward the song's real end as soon as it
	// begins, so it is not asked to be where Soloist is.
	ticking(t, []*App{a}, "the second song", func() bool {
		uri, status, _, _ := s.Doing()
		return p.index == 1 && uri == "spotify:track:"+spot[1].ID && status == "playing"
	})
	began := time.Now()
	ticking(t, []*App{a}, "the end", func() bool { return p.finished })
	if took := time.Since(began); took > 3*time.Second {
		t.Errorf("the end came after %v", took)
	}
	for _, l := range s.Loud() {
		if strings.Contains(l, "autoplay") {
			t.Errorf("Spotify went on by itself: %v", s.Loud())
		}
	}
	if songs[0].Plays == 0 {
		t.Error("the song heard to its end is not counted")
	}
}

// What the user does in Spotify's own app shows in Aurelia.
func TestSoloistPausedElsewhere(t *testing.T) {
	a := testAppWith(t, streams)
	s := withSoloist(t, a)
	p := a.player
	p.play(a.lib.AddSongs(spot), 0)
	ticking(t, []*App{a}, "the song", func() bool { return inStep(s, a, spot[0].ID, 60*time.Millisecond) })
	s.Press("pause")
	ticking(t, []*App{a}, "paused here too", func() bool { return p.paused })
	p.toggle()
	ticking(t, []*App{a}, "played on", func() bool { return inStep(s, a, spot[0].ID, 60*time.Millisecond) })
}

func TestSoloistFails(t *testing.T) {
	a := testAppWith(t, streams)
	s := withSoloist(t, a)
	s.Refuse = map[string]bool{"spotify:track:" + spot[0].ID: true}
	p := a.player
	toasts = nil
	p.play(a.lib.AddSongs(spot), 0)
	ticking(t, []*App{a}, "the song after", func() bool { return p.index == 1 && inStep(s, a, spot[1].ID, 60*time.Millisecond) })
	if len(toasts) == 0 || !strings.Contains(toasts[0].Description, "cannot play this") {
		t.Errorf("told: %+v", toasts)
	}
	// Signed out of in Spotify's app: Spotify's devices are used again.
	s.LogIn(false)
	ticking(t, []*App{a}, "signed out", func() bool { return !a.voice.sp.State().LoggedIn })
	a.voice.outSince = time.Now().Add(-time.Minute)
	a.voiceTick()
	if a.playsSpotify() || !a.connectSong(p.current()) {
		t.Error("signed out, it is still said to play here")
	}
}

// Host and guest each hear Spotify's songs from their own Soloist, one of
// which is slow, in step.
func TestSoloistJam(t *testing.T) {
	host, guest, apps := jammed(t, false)
	hs := withSoloist(t, host)
	gs := withSoloist(t, guest)
	gs.Delay = 400 * time.Millisecond
	songs := host.lib.AddSongs(spot)
	host.player.play([]*library.Song{songs[0], songs[1]}, 0)
	together := func(song string) func() bool {
		return func() bool {
			hu, hst, hat, _ := hs.Doing()
			gu, gst, gat, _ := gs.Doing()
			off := hat - gat
			return hu == "spotify:track:"+song && gu == hu && hst == "playing" && gst == "playing" && off < 130*time.Millisecond && off > -130*time.Millisecond &&
				!guest.voice.loading && !guest.voice.hushed
		}
	}
	ticking(t, apps, "both in step", together(spot[0].ID))
	host.player.seek(90 * time.Second)
	ticking(t, apps, "both moved", func() bool {
		_, _, at, _ := gs.Doing()
		return at > 89*time.Second && together(spot[0].ID)()
	})
	guest.player.toggle() // which pauses for all
	ticking(t, apps, "both paused", func() bool {
		_, hst, _, _ := hs.Doing()
		_, gst, _, _ := gs.Doing()
		return hst == "paused" && gst == "paused"
	})
	host.player.toggle()
	ticking(t, apps, "both on again", together(spot[0].ID))
	guest.player.skip()
	ticking(t, apps, "both at the next", together(spot[1].ID))
	// It stays so, without the guest being moved again and again.
	gs.Heard()
	for end := time.Now().Add(4 * time.Second); time.Now().Before(end); {
		ticking(t, apps, "a while", func() bool { return true })
		time.Sleep(5 * time.Millisecond)
	}
	if !together(spot[1].ID)() {
		t.Error("out of step after a while")
	}
	if h := gs.Heard(); len(h) > 2 {
		t.Errorf("the guest's Soloist was told %v", h)
	}
}

func TestSoloistForgotten(t *testing.T) {
	a := testAppWith(t, streams)
	withSoloist(t, a)
	kept := filepath.Join(a.soloistData(), "credentials")
	os.MkdirAll(filepath.Dir(kept), 0o700)
	os.WriteFile(kept, []byte("x"), 0o600)
	for _, ac := range a.accounts() {
		if ac.sp != nil {
			a.removeAccount(ac)
		}
	}
	if a.settings.SoloistKey || a.settings.SoloistPaired {
		t.Error("signed out of Spotify, its player's key is kept")
	}
	if _, err := os.Stat(kept); err == nil {
		t.Error("signed out of Spotify, what its player kept is there")
	}
}

// The settings lead through setting Soloist up: the program, the key, and
// choosing it in Spotify's app, after which Spotify's songs play here.
func TestSoloistSetUp(t *testing.T) {
	if soloist.Archive() == "" {
		t.Skip("no Soloist for this computer")
	}
	t.Setenv("AURELIA_FAKE_SOLOIST", "1") // this program is Soloist's too: TestMain
	a, _ := testSpotifyApp(t)
	tt := ui.NewTester(a.view, 1240, 1400)
	shot := func(name string) {
		if dir := os.Getenv("AURELIA_SHOTS"); dir != "" {
			savePNG(t, filepath.Join(dir, "soloist-"+name+".png"), tt.Image())
		}
	}
	a.goTo("/settings")
	tt.Frame()
	if tt.HasText("Get your key") {
		t.Error("the steps show before they are asked for")
	}
	a.setSpotHere(true)
	tt.Frame()
	wantTexts(t, tt, "Download Soloist from Spotify")
	if a.playsSpotify() || !a.connectSong(&a.lib.Songs[0]) {
		t.Error("not set up, it is said to play here")
	}
	shot("1")

	from := filepath.Join(t.TempDir(), soloist.Exe())
	exe, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(from, exe, 0o700)
	a.installSoloist(from)
	wait(t, a, "Soloist taken in", func() bool { return !a.voice.installing })
	tt.Frame()
	wantTexts(t, tt, "Get your key")
	shot("2")

	a.voice.keyEdit = "wrong"
	tt.Frame()
	click(t, tt, "Save")
	wait(t, a, "the key refused", func() bool { return !a.voice.installing && !a.settings.SoloistKey && a.voice.err != "" })
	tt.Frame()
	wantTexts(t, tt, "Get your key", a.voice.err)
	shot("3")

	a.voice.keyEdit = "a-key"
	tt.Frame()
	click(t, tt, "Save")
	wait(t, a, "Soloist signed in", func() bool { return a.soloistReady() })
	tt.Frame()
	if tt.HasText("Get your key") || a.voice.keyEdit != "" {
		t.Error("the steps stay once they are done")
	}
	shot("4")
	if !a.playsSpotify() || a.connectSong(&a.lib.Songs[0]) {
		t.Error("set up, Spotify's songs do not play here")
	}
	b, _ := os.ReadFile(a.dirs.settingsFile())
	if strings.Contains(string(b), "a-key") {
		t.Error("the key is in the settings")
	}

	// Turned off, it ends.
	sp := a.voice.sp
	a.setSpotHere(false)
	wait(t, a, "its end", func() bool { gone, _ := sp.Closed(); return gone })
	if a.playsSpotify() || a.voice.sp != nil {
		t.Error("turned off, it plays here still")
	}
}
