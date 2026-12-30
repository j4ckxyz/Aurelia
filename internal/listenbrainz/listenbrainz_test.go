package listenbrainz

import (
	"testing"
	"time"
)

// feed plays a song for secs seconds of the scrobbler's clock, a second at
// a time, as the start-th song the player began, and returns what it
// asked for.
func feed(sc *Scrobbler, at *time.Time, id string, start int, dur time.Duration, secs int, playing bool) (acts []Act) {
	for i := 0; i < secs; i++ {
		*at = at.Add(time.Second)
		if act := sc.Step(*at, id, start, dur, playing); act != Nothing {
			acts = append(acts, act)
		}
	}
	return
}

func TestScrobbleCountsHalfTheSong(t *testing.T) {
	var sc Scrobbler
	now := time.Now()
	acts := feed(&sc, &now, "a", 0, 200*time.Second, 99, true)
	if len(acts) != 1 || acts[0] != Started {
		t.Fatalf("in the first half the acts were %v, want the start only", acts)
	}
	acts = feed(&sc, &now, "a", 0, 200*time.Second, 5, true)
	if len(acts) != 1 || acts[0] != Heard {
		t.Errorf("past half the acts were %v, want it heard once", acts)
	}
	if acts = feed(&sc, &now, "a", 0, 200*time.Second, 50, true); len(acts) != 0 {
		t.Errorf("sent again: %v", acts)
	}
}

func TestScrobbleFourMinutesOfALongSong(t *testing.T) {
	var sc Scrobbler
	now := time.Now()
	feed(&sc, &now, "long", 0, 20*time.Minute, 239, true)
	if acts := feed(&sc, &now, "long", 0, 20*time.Minute, 2, true); len(acts) != 1 || acts[0] != Heard {
		t.Errorf("at four minutes the acts were %v", acts)
	}
}

func TestScrobbleSkippedAndShortSongs(t *testing.T) {
	var sc Scrobbler
	now := time.Now()
	// Skipped after twenty seconds: the start was told, the play is not.
	acts := feed(&sc, &now, "a", 0, 200*time.Second, 20, true)
	acts = append(acts, feed(&sc, &now, "b", 1, 200*time.Second, 20, true)...)
	for _, a := range acts {
		if a == Heard {
			t.Error("a song skipped early was counted")
		}
	}
	if len(acts) != 2 {
		t.Errorf("each song's start is told: %v", acts)
	}
	// Under thirty seconds long never counts.
	sc = Scrobbler{}
	for _, a := range feed(&sc, &now, "jingle", 0, 20*time.Second, 20, true) {
		if a == Heard {
			t.Error("a song under thirty seconds was counted")
		}
	}
}

func TestScrobbleCountsOnlyWhatPlays(t *testing.T) {
	var sc Scrobbler
	now := time.Now()
	feed(&sc, &now, "a", 0, 100*time.Second, 30, true)
	// Paused for ten minutes: nothing is heard.
	if acts := feed(&sc, &now, "a", 0, 100*time.Second, 600, false); len(acts) != 0 {
		t.Errorf("paused: %v", acts)
	}
	if sc.Played > 31*time.Second {
		t.Errorf("heard %v while it was paused", sc.Played)
	}
	// A window that stopped for a minute adds no more than three seconds.
	now = now.Add(time.Minute)
	sc.Step(now, "a", 0, 100*time.Second, true)
	if sc.Played > 35*time.Second {
		t.Errorf("a stall counted for %v", sc.Played)
	}
}

func TestScrobbleRepeatCountsAgain(t *testing.T) {
	var sc Scrobbler
	now := time.Now()
	feed(&sc, &now, "a", 0, 60*time.Second, 40, true) // heard, and sent
	acts := feed(&sc, &now, "a", 1, 60*time.Second, 40, true)
	var started, heard int
	for _, a := range acts {
		if a == Started {
			started++
		} else if a == Heard {
			heard++
		}
	}
	if started != 1 || heard != 1 {
		t.Errorf("a song played again: started %d, heard %d", started, heard)
	}
}

// The same song goes on being one listen, until the player says that it
// began again.
func TestScrobbleSeekBackIsTheSameListen(t *testing.T) {
	var sc Scrobbler
	now := time.Now()
	feed(&sc, &now, "a", 4, 60*time.Second, 40, true) // heard, and sent
	if acts := feed(&sc, &now, "a", 4, 60*time.Second, 40, true); len(acts) != 0 {
		t.Errorf("after a seek back to the start: %v", acts)
	}
	if acts := feed(&sc, &now, "a", 5, 60*time.Second, 40, true); len(acts) != 2 {
		t.Errorf("begun again: %v", acts)
	}
}
