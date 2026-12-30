package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"aurelia/internal/audio"
	"aurelia/internal/library"
	"aurelia/internal/soloist"
)

// The live tests play by Spotify's own Soloist, muted, when
// AURELIA_SOLOIST names a directory to keep it in. Set it up there first,
// with TestLiveSoloistSetUp: AURELIA_SOLOIST_FROM is Spotify's download of
// it, and AURELIA_SOLOIST_KEY a file with the key.
func liveSoloist(t *testing.T) *App {
	t.Helper()
	dir := os.Getenv("AURELIA_SOLOIST")
	if dir == "" {
		t.Skip("AURELIA_SOLOIST is not set")
	}
	a := testAppWith(t, streams)
	withSpotify(t, a, true)
	a.here.standIn = nil
	a.dirs.data, a.dirs.cache = dir, filepath.Join(dir, "cache")
	a.findSoloist()
	a.settings.Muted, a.settings.AudioCacheMB = true, 200
	engine, err := audio.NewEngine(44100, "", func(ev audio.Event) { a.update(func() { a.player.onEvent(ev) }) })
	if err != nil {
		t.Logf("no sound card: %v", err)
		engine = audio.NewClock(44100, func(ev audio.Event) { a.update(func() { a.player.onEvent(ev) }) })
	}
	a.player.engine = engine
	a.player.applyVolume()
	{
		var said []string
		last, began := "", time.Now()
		a.voice.trace = func() {
			v, p := &a.voice, a.player
			var s soloist.State
			if v.sp != nil {
				s = v.sp.State()
			}
			line := fmt.Sprintf("there %v starting %v waiting %v err %q run %d sounding %v loading %v ended %v silent %q index %d cold %v paused %v finished %v: %s of %s, signed in %v active %v, refused %q",
				v.sp != nil, v.starting, !v.waiting.IsZero(), v.err, v.run, v.sounding, v.loading, v.ended, a.jam.silent, p.index, p.cold, p.paused, p.finished, s.Status, s.URI, s.LoggedIn, s.Active, s.Refused)
			if line != last {
				last = line
				said = append(said, fmt.Sprintf("%v: %s; Soloist at %v, engine at %v", time.Since(began).Round(time.Millisecond), line, s.Now(time.Now()).Round(time.Millisecond), p.engine.State().Position.Round(time.Millisecond)))
			}
		}
		t.Cleanup(func() {
			if t.Failed() {
				t.Log(strings.Join(said, "\n"))
			}
		})
	}
	t.Cleanup(func() {
		if a.voice.sp != nil {
			a.voice.sp.Close()
		}
		engine.Close()
	})
	return a
}

func TestLiveSoloistSetUp(t *testing.T) {
	from, key := os.Getenv("AURELIA_SOLOIST_FROM"), os.Getenv("AURELIA_SOLOIST_KEY")
	if from == "" || key == "" {
		t.Skip("AURELIA_SOLOIST_FROM or AURELIA_SOLOIST_KEY is not set")
	}
	a := liveSoloist(t)
	a.installSoloist(from)
	wait(t, a, "Soloist taken in", func() bool { return !a.voice.installing })
	b, err := os.ReadFile(key)
	if err != nil {
		t.Fatal(err)
	}
	a.voice.keyEdit = strings.TrimSpace(string(b))
	a.saveSoloistKey()
	for end := time.Now().Add(15 * time.Minute); !a.soloistReady(); time.Sleep(100 * time.Millisecond) {
		a.drain()
		if a.voice.err != "" || time.Now().After(end) {
			t.Fatalf("not set up: %q", a.voice.err)
		}
	}
	t.Logf("%s is signed in", soloistName())
}

// follows logs how a's Soloist keeps to its engine until it does.
func follows(t *testing.T, apps []*App, a *App, what, song string) {
	t.Helper()
	began := time.Now()
	ticking(t, apps, what, func() bool {
		if a.voice.sp == nil || a.voice.loading || !a.voice.sounding {
			return false
		}
		s := a.voice.sp.State()
		off := a.player.engine.State().Position - s.Now(time.Now())
		return s.Playing() && a.voice.uri == "spotify:track:"+song && off < 400*time.Millisecond && off > -400*time.Millisecond
	})
	took := time.Since(began)
	run(apps, 3*time.Second)
	s := a.voice.sp.State()
	off := a.player.engine.State().Position - s.Now(time.Now())
	t.Logf("%s: after %v; 3 s on, at %v, %v from the engine", what, took.Round(time.Millisecond), s.Now(time.Now()).Round(time.Millisecond), off.Round(time.Millisecond))
	if off > 400*time.Millisecond || off < -400*time.Millisecond || !s.Playing() {
		t.Errorf("%s: out of step: %+v", what, s)
	}
}

// run runs the apps for a while.
func run(apps []*App, d time.Duration) {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		for _, a := range apps {
			a.drain()
			a.jamTick()
			a.voiceTick()
		}
	}
}

func TestLiveSoloist(t *testing.T) {
	a := liveSoloist(t)
	a.settings.SoloistKey, a.settings.SoloistPaired = true, true
	apps := []*App{a}
	p := a.player
	songs := a.lib.AddSongs(spot)
	p.play([]*library.Song{songs[0], songs[1]}, 0)
	follows(t, apps, a, "the first song", spot[0].ID)
	p.seek(100 * time.Second)
	follows(t, apps, a, "moved", spot[0].ID)
	p.toggle()
	run(apps, time.Second)
	if s := a.voice.sp.State(); s.Playing() {
		t.Errorf("not paused: %+v", s)
	}
	p.toggle()
	follows(t, apps, a, "played on", spot[0].ID)
	st := p.state()
	p.seek(st.Duration - 5*time.Second)
	ticking(t, apps, "the next song", func() bool { return p.index == 1 })
	follows(t, apps, a, "the next song", spot[1].ID)
	if p.failures > 0 || len(toasts) > 0 {
		t.Errorf("told: %+v", toasts)
	}
	p.play([]*library.Song{a.lib.Song("s1")}, 0)
	run(apps, time.Second)
	if s := a.voice.sp.State(); s.Playing() {
		t.Errorf("not quiet: %+v", s)
	}
}

// In a Jam, the real Soloist as the host's and then as the guest's, the
// other's being the stand-in: one account of Spotify plays in one place at
// a time.
func TestLiveSoloistJam(t *testing.T) {
	for _, hosts := range []bool{true, false} {
		real := liveSoloist(t)
		real.settings.SoloistKey, real.settings.SoloistPaired = true, true
		other := testAppWith(t, streams)
		withSoloist(t, other)
		host, guest := real, other
		if !hosts {
			host, guest = other, real
		}
		host.primary().ServerID, guest.primary().ServerID = "srv", "srv2"
		guest.settings.Jam = true
		host.startJam()
		h := host.jam.host
		guest.joinJam("127.0.0.1:"+strconv.Itoa(h.Port()), h.Code())
		apps := []*App{host, guest}
		both(t, apps, "the Jam", func() bool { return guest.jam.guest != nil && len(host.jam.members) > 0 })
		songs := host.lib.AddSongs(spot)
		host.player.play([]*library.Song{songs[0], songs[1]}, 0)
		check := func(what, song string) {
			t.Helper()
			follows(t, apps, host, what+", the host", song)
			follows(t, apps, guest, what+", the guest", song)
			run(apps, 3*time.Second)
			hs, gs := host.voice.sp.State(), guest.voice.sp.State()
			now := time.Now()
			off := gs.Now(now) - hs.Now(now)
			t.Logf("real host %v: %s: the guest is %v from the host", hosts, what, off.Round(time.Millisecond))
			if off > 250*time.Millisecond || off < -250*time.Millisecond {
				t.Errorf("%s: out of step", what)
			}
		}
		check("the song", spot[0].ID)
		host.player.seek(90 * time.Second)
		check("moved", spot[0].ID)
		guest.player.skip()
		check("the next", spot[1].ID)
		guest.player.toggle()
		ticking(t, apps, "both paused", func() bool {
			hs, gs := host.voice.sp.State(), guest.voice.sp.State()
			return !hs.Playing() && !gs.Playing()
		})
		guest.stopJam()
		host.stopJam()
		real.stopSoloist()
		real.player.engine.Pause()
		time.Sleep(time.Second)
	}
}
