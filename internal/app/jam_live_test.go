package app

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"aurelia/internal/audio"
	"aurelia/internal/library"
	"aurelia/internal/spotplay"
)

// livePlayer has a play Spotify's songs on the sound card, silent: from
// Spotify, or for each the file of AURELIA_JAM_FILE.
func livePlayer(t *testing.T, a *App) {
	t.Helper()
	withSpotify(t, a, true)
	a.here.standIn = nil
	if creds := os.Getenv("AURELIA_SPOTPLAY_CREDS"); creds != "" {
		b, err := os.ReadFile(creds)
		if err != nil {
			t.Fatal(err)
		}
		a.settings.SpotifyPlayer = new(spotplay.Credentials)
		if err := json.Unmarshal(b, a.settings.SpotifyPlayer); err != nil {
			t.Fatal(err)
		}
	} else {
		files := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, os.Getenv("AURELIA_JAM_FILE")) }))
		t.Cleanup(files.Close)
		a.here.standIn = func(id string) (*audio.File, error) {
			return a.player.cache.Open(id, func(ctx context.Context) (*http.Request, error) {
				return http.NewRequestWithContext(ctx, "GET", files.URL, nil)
			})
		}
	}
	e, err := audio.NewEngine(44100, "", func(ev audio.Event) {
		if ev.Err != nil {
			t.Errorf("%s: %v", ev.TrackID, ev.Err)
		}
		a.update(func() { a.player.onEvent(ev) })
	})
	if err != nil {
		t.Skip("no sound card: ", err)
	}
	e.SetVolume(0)
	t.Cleanup(e.Close)
	a.player.engine = e
}

// liveFor runs an app for a while, as its window's clocks do.
func liveFor(a *App, d time.Duration, each func()) {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		a.drain()
		a.jamTick()
		if each != nil {
			each()
		}
	}
}

// TestLiveJam plays a Jam for real, a host and a guest, each a process of
// its own with the sound card, silent: they stay in step, through a skip
// and a move. With AURELIA_SPOTPLAY_CREDS naming the credentials that
// spotplay's TestLiveSong makes, the songs are Spotify's, from Spotify;
// with AURELIA_JAM_FILE naming a sound file, they are that file.
func TestLiveJam(t *testing.T) {
	if os.Getenv("AURELIA_SPOTPLAY_CREDS") == "" && os.Getenv("AURELIA_JAM_FILE") == "" {
		t.Skip("neither AURELIA_SPOTPLAY_CREDS nor AURELIA_JAM_FILE is set")
	}
	if to := os.Getenv("AURELIA_JAM_GUEST"); to != "" {
		liveGuest(t, to)
		return
	}
	host := testAppWith(t, streams)
	livePlayer(t, host)
	host.startJam()
	t.Cleanup(host.stopJam)

	cmd := exec.Command(os.Args[0], "-test.run=^TestLiveJam$", "-test.v", "-test.timeout=5m")
	cmd.Env = append(os.Environ(), "AURELIA_JAM_GUEST=127.0.0.1:"+strconv.Itoa(host.jam.host.Port())+" "+host.jam.host.Code())
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	in, _ := cmd.StdinPipe()
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	type said struct {
		at, pos time.Duration // since 1970, and in the song
		id      string
	}
	var mu sync.Mutex
	var guest said
	go func() {
		for sc := bufio.NewScanner(out); sc.Scan(); {
			f := strings.Fields(sc.Text())
			if len(f) != 4 || f[0] != "at" {
				t.Log("the guest: ", sc.Text())
				continue
			}
			at, _ := strconv.ParseInt(f[1], 10, 64)
			pos, _ := strconv.ParseInt(f[2], 10, 64)
			mu.Lock()
			guest = said{time.Duration(at), time.Duration(pos), f[3]}
			mu.Unlock()
		}
	}()
	// ahead is how far the guest is ahead of the host, now.
	ahead := func() (d time.Duration, id string, ok bool) {
		st := host.player.engine.State()
		now := time.Duration(time.Now().UnixNano())
		mu.Lock()
		defer mu.Unlock()
		return guest.pos + now - guest.at - st.Position, guest.id, !st.Buffering && now-guest.at < time.Second && guest.id == st.TrackID
	}
	inStep := func(what string, i int, from time.Duration) {
		t.Helper()
		began := time.Now()
		for {
			liveFor(host, 100*time.Millisecond, nil)
			st := host.player.engine.State()
			if _, id, ok := ahead(); ok && id == spot[i].ID && st.Position > from {
				break
			}
			if time.Since(began) > 40*time.Second {
				t.Fatalf("%s: the host plays %+v, the guest %+v", what, st, guest)
			}
		}
		t.Logf("%s: both play after %v", what, time.Since(began).Round(100*time.Millisecond))
		liveFor(host, 10*time.Second, nil) // a guest learns how late it is
		at := host.player.engine.State().Position
		var worst, last time.Duration
		liveFor(host, 5*time.Second, func() {
			d, _, ok := ahead()
			if !ok {
				t.Errorf("%s: the guest fell silent", what)
			}
			last, worst = d, max(worst, d, -d)
		})
		if went := host.player.engine.State().Position - at; went < 4*time.Second || went > 6*time.Second {
			t.Errorf("%s: the host went on by %v in 5 s", what, went)
		}
		t.Logf("%s: the guest within %v of the host, last %v", what, worst.Round(time.Millisecond), last.Round(time.Millisecond))
		if worst > 200*time.Millisecond {
			t.Errorf("%s: out of step by %v", what, worst)
		}
	}
	host.player.play(host.lib.AddSongs(append([]library.Song(nil), spot...)), 0)
	inStep("the first song", 0, 0)
	host.player.seek(90 * time.Second)
	inStep("moved", 0, 90*time.Second)
	fmt.Fprintln(in, "skip") // the guest asks, the host does
	inStep("skipped by the guest", 1, 0)
}

// liveGuest is the guest's process: it joins, and says where it is.
func liveGuest(t *testing.T, to string) {
	addr, code, _ := strings.Cut(to, " ")
	a := testAppWith(t, streams)
	a.primary().ServerID, a.primary().UserName = "srv2", "Bo"
	livePlayer(t, a)
	asked := make(chan string)
	go func() {
		for sc := bufio.NewScanner(os.Stdin); sc.Scan(); {
			asked <- sc.Text()
		}
		os.Exit(0) // the host is gone
	}()
	a.joinJam(addr, code)
	liveFor(a, 4*time.Minute, func() {
		select {
		case <-asked:
			a.player.skip()
		default:
		}
		if st := a.player.engine.State(); st.TrackID != "" && !st.Buffering && !st.Paused {
			fmt.Printf("at %d %d %s\n", time.Now().UnixNano(), int64(st.Position), st.TrackID)
		}
	})
}
