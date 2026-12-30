// Package listenbrainz tells ListenBrainz (or a server that speaks as it
// does) what was listened to: the song as it begins, and once more when
// half of it, or four minutes, has been heard.
package listenbrainz

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// URL is the server of listenbrainz.org.
const URL = "https://api.listenbrainz.org"

// Act is what the scrobbler asks to be done.
type Act int

const (
	Nothing Act = iota
	Started     // a song began: tell what plays now
	Heard       // it was heard enough: submit it
)

// Scrobbler counts how long a song is heard.
type Scrobbler struct {
	songID  string
	start   int // the player's count of songs begun, as this one began
	Played  time.Duration
	last    time.Time
	started bool
	sent    bool
}

// minHeard is how much of a song must be heard to count: half, or four
// minutes, and never under thirty seconds.
func minHeard(dur time.Duration) time.Duration {
	return min(dur/2, 4*time.Minute)
}

// Step is told, every second, what plays and the player's count of songs
// begun (the app's player.starts); it says what to tell the server.
func (sc *Scrobbler) Step(now time.Time, songID string, start int, dur time.Duration, playing bool) Act {
	if songID == "" {
		*sc = Scrobbler{}
		return Nothing
	}
	// Another song, or the same one begun again (repeat, Previous). A seek,
	// even back to the start, is the same listen going on.
	if songID != sc.songID || start != sc.start {
		*sc = Scrobbler{songID: songID, start: start, last: now}
	}
	elapsed := now.Sub(sc.last)
	sc.last = now
	if !playing {
		return Nothing
	}
	sc.Played += min(elapsed, 3*time.Second) // a stalled window does not count
	switch {
	case !sc.started:
		sc.started = true
		return Started
	case !sc.sent && dur >= 30*time.Second && sc.Played >= minHeard(dur):
		sc.sent = true
		return Heard
	}
	return Nothing
}

// Listen is a song heard, as ListenBrainz takes it.
type Listen struct {
	At                   int64 // seconds; 0 for the song playing now
	Artist, Title, Album string
	Duration             time.Duration
}

// Payload is the listen as ListenBrainz takes it, from this version of
// Aurelia.
func (l Listen) Payload(version string) map[string]any {
	info := map[string]any{
		"media_player": "Aurelia", "submission_client": "Aurelia", "submission_client_version": version,
	}
	if l.Duration > 0 {
		info["duration_ms"] = l.Duration.Milliseconds()
	}
	meta := map[string]any{"artist_name": l.Artist, "track_name": l.Title, "additional_info": info}
	if l.Album != "" {
		meta["release_name"] = l.Album
	}
	p := map[string]any{"track_metadata": meta}
	if l.At > 0 {
		p["listened_at"] = l.At
	}
	return p
}

// Call asks ListenBrainz something.
func Call(ctx context.Context, base, token, method, path string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	if base == "" {
		base = URL
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(base, "/")+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Token "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var e struct{ Error string }
		json.Unmarshal(data, &e)
		if e.Error == "" {
			e.Error = resp.Status
		}
		return fmt.Errorf("ListenBrainz: %s", e.Error)
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}
