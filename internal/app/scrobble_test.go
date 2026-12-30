package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"aurelia/internal/audio"
	"aurelia/internal/library"
)

// newServer starts a server for the test.
func newServer(t *testing.T, h http.Handler) *httptest.Server {
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

// A seek back, however far, begins no song: only one begun again is
// another listen.
func TestSeekBackBeginsNoSong(t *testing.T) {
	a := testApp(t)
	p := a.player
	p.play([]*library.Song{a.lib.Song("s1"), a.lib.Song("s2"), a.lib.Song("s3")}, 1)
	start := p.starts
	p.seek(0)
	p.seek(90 * time.Second)
	if p.starts != start {
		t.Errorf("a seek began the song again: %d, then %d", start, p.starts)
	}
	p.previous() // barely begun: the song before
	if p.starts != start+1 || p.current().ID != "s1" {
		t.Errorf("Previous: %d songs begun, playing %s", p.starts-start, p.current().ID)
	}
	p.previous() // the first: from its start again
	if p.starts != start+2 || p.current().ID != "s1" {
		t.Errorf("Previous on the first: %d songs begun, playing %s", p.starts-start, p.current().ID)
	}
	p.onEvent(audio.Event{Kind: audio.Ended, TrackID: "s1"})
	if p.starts != start+3 {
		t.Errorf("the next song: %d songs begun", p.starts-start)
	}
}

// listenBrainz is a server that keeps what it is sent.
type listenBrainz struct {
	mu   sync.Mutex
	got  []map[string]any
	auth []string
}

func (lb *listenBrainz) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	lb.mu.Lock()
	defer lb.mu.Unlock()
	lb.auth = append(lb.auth, r.Header.Get("Authorization"))
	switch r.URL.Path {
	case "/1/validate-token":
		if r.Header.Get("Authorization") != "Token good" {
			w.Write([]byte(`{"valid":false,"message":"Invalid token."}`))
			return
		}
		w.Write([]byte(`{"valid":true,"user_name":"robin"}`))
	case "/1/submit-listens":
		if r.Header.Get("Authorization") != "Token good" {
			http.Error(w, `{"code":401,"error":"Invalid authorization token."}`, 401)
			return
		}
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		json.Unmarshal(b, &m)
		lb.got = append(lb.got, m)
		w.Write([]byte(`{"status":"ok"}`))
	default:
		http.NotFound(w, r)
	}
}

func (lb *listenBrainz) count() int {
	lb.mu.Lock()
	defer lb.mu.Unlock()
	return len(lb.got)
}

func TestSendingListens(t *testing.T) {
	lb := &listenBrainz{}
	srv := newServer(t, lb)
	a := testApp(t)
	a.settings.Scrobble, a.settings.ListenBrainzToken, a.settings.ListenBrainzURL = true, "good", srv.URL
	s := a.lib.Song("s1")
	at := int64(1700000000)
	a.sendListen("playing_now", listenOf(s, 0))
	wait(t, a, "the song playing now", func() bool { return lb.count() == 1 })
	a.sendListen("single", listenOf(s, at))
	wait(t, a, "the listen", func() bool { return lb.count() == 2 })
	wait(t, a, "the listen to be forgotten", func() bool { return len(a.scrobble.pending) == 0 })

	lb.mu.Lock()
	defer lb.mu.Unlock()
	now, single := lb.got[0], lb.got[1]
	if now["listen_type"] != "playing_now" {
		t.Errorf("the first is %v", now["listen_type"])
	}
	if _, has := now["payload"].([]any)[0].(map[string]any)["listened_at"]; has {
		t.Error("a song playing now has a time it was listened at")
	}
	if single["listen_type"] != "single" {
		t.Errorf("the second is %v", single["listen_type"])
	}
	p := single["payload"].([]any)[0].(map[string]any)
	meta := p["track_metadata"].(map[string]any)
	if p["listened_at"].(float64) != float64(at) || meta["track_name"] != s.Name || meta["artist_name"] != s.Artist || meta["release_name"] != s.Album {
		t.Errorf("the listen is %v", p)
	}
	info := meta["additional_info"].(map[string]any)
	if info["media_player"] != "Aurelia" || info["duration_ms"].(float64) <= 0 {
		t.Errorf("its additional info is %v", info)
	}
	for _, auth := range lb.auth {
		if auth != "Token good" {
			t.Errorf("the authorization was %q", auth)
		}
	}
}

func TestListensAreKeptWhenTheServerFails(t *testing.T) {
	lb := &listenBrainz{}
	srv := newServer(t, lb)
	a := testApp(t)
	a.settings.Scrobble, a.settings.ListenBrainzToken, a.settings.ListenBrainzURL = true, "wrong", srv.URL
	s := a.lib.Song("s1")
	a.sendListen("single", listenOf(s, 1700000000))
	wait(t, a, "the failure", func() bool { return a.scrobble.err != "" })
	if len(a.scrobble.pending) != 1 {
		t.Fatalf("the listen was not kept: %d pending", len(a.scrobble.pending))
	}
	if !strings.Contains(a.scrobble.err, "Invalid authorization token") {
		t.Errorf("the error is %q", a.scrobble.err)
	}
	// With the right token the kept listen goes, together with a new one.
	a.settings.ListenBrainzToken = "good"
	a.sendListen("single", listenOf(a.lib.Song("s2"), 1700000100))
	wait(t, a, "both listens", func() bool { return lb.count() == 1 && len(a.scrobble.pending) == 0 })
	lb.mu.Lock()
	defer lb.mu.Unlock()
	if lb.got[0]["listen_type"] != "import" || len(lb.got[0]["payload"].([]any)) != 2 {
		t.Errorf("the batch was %v", lb.got[0])
	}
}

func TestCheckingTheToken(t *testing.T) {
	lb := &listenBrainz{}
	srv := newServer(t, lb)
	a := testApp(t)
	a.settings.ListenBrainzURL = srv.URL
	a.settings.ListenBrainzToken = "bad"
	a.checkListenBrainz()
	wait(t, a, "the check", func() bool { return !a.scrobble.checking })
	if a.scrobble.user != "" || a.scrobble.checkErr == "" {
		t.Errorf("a bad token: user %q, error %q", a.scrobble.user, a.scrobble.checkErr)
	}
	a.settings.ListenBrainzToken = "good"
	a.checkListenBrainz()
	wait(t, a, "the check", func() bool { return !a.scrobble.checking })
	if a.scrobble.user != "robin" {
		t.Errorf("the user is %q", a.scrobble.user)
	}
}
