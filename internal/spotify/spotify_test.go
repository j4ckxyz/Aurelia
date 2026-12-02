package spotify_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"aurelia/internal/spotify"
	"aurelia/internal/spotify/spotifytest"
)

func server(t *testing.T) *spotifytest.Server {
	s := spotifytest.New()
	s.Use(t.Cleanup)
	return s
}

// Signing in goes to Spotify's page with the client ID and a challenge,
// comes back to this computer with a code, and trades it for tokens.
func TestAuthorize(t *testing.T) {
	s := server(t)
	old := spotify.RedirectAddr
	spotify.RedirectAddr = "127.0.0.1:0"
	t.Cleanup(func() { spotify.RedirectAddr = old })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var asked string
	sess, err := spotify.Authorize(ctx, " "+s.ClientID+" ", func(u string) {
		asked = u
		// The browser: Spotify's page sends it back with a code.
		go func() {
			if resp, err := http.Get(u); err == nil {
				resp.Body.Close()
			}
		}()
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"code_challenge_method=S256", "client_id=" + s.ClientID, "user-modify-playback-state", "redirect_uri=http%3A%2F%2F127.0.0.1%3A"} {
		if !strings.Contains(asked, want) {
			t.Errorf("the page asked for lacks %q: %s", want, asked)
		}
	}
	if sess.UserID != "ada" || sess.UserName != "Ada" || sess.RefreshToken != "refresh-2" || sess.AccessToken != "token" || sess.ClientID != s.ClientID {
		t.Errorf("session %+v", sess)
	}
}

// A refusal on Spotify's page is told as one.
func TestAuthorizeDenied(t *testing.T) {
	old := spotify.RedirectAddr
	spotify.RedirectAddr = "127.0.0.1:0"
	t.Cleanup(func() { spotify.RedirectAddr = old })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := spotify.Authorize(ctx, "0123456789abcdef0123456789abcdef", func(u string) {
		go func() {
			i := strings.Index(u, "redirect_uri=")
			redirect := u[i+len("redirect_uri="):]
			redirect, _, _ = strings.Cut(redirect, "&")
			redirect = strings.NewReplacer("%3A", ":", "%2F", "/").Replace(redirect)
			state := u[strings.Index(u, "state=")+6:]
			state, _, _ = strings.Cut(state, "&")
			if resp, err := http.Get(redirect + "?error=access_denied&state=" + state); err == nil {
				resp.Body.Close()
			}
		}()
	})
	if !errors.Is(err, spotify.ErrDenied) {
		t.Errorf("got %v", err)
	}
}

// A token that runs out is renewed, and the new refresh token is kept.
func TestRenewal(t *testing.T) {
	s := server(t)
	sess := s.Session()
	sess.Expiry = time.Now().Add(-time.Minute)
	var kept spotify.Session
	c := spotify.New(sess, func(n spotify.Session) { kept = n })
	if _, err := c.Me(context.Background()); err != nil {
		t.Fatal(err)
	}
	if kept.RefreshToken != "refresh-2" || time.Until(kept.Expiry) < 50*time.Minute {
		t.Errorf("kept %+v", kept)
	}
	// A refresh token that was revoked asks for a new sign-in.
	sess.RefreshToken = "revoked"
	c = spotify.New(sess, nil)
	if _, err := c.Me(context.Background()); !errors.Is(err, spotify.ErrUnauthorized) {
		t.Errorf("revoked: %v", err)
	}
}

func TestLibraryReads(t *testing.T) {
	s := server(t)
	c := spotify.New(s.Session(), nil)
	ctx := context.Background()
	var liked []spotify.SavedTrack
	if err := c.SavedTracks(ctx, func(p []spotify.SavedTrack, _ int) { liked = append(liked, p...) }); err != nil || len(liked) != 2 || liked[0].Track.Album == nil {
		t.Errorf("liked: %v %+v", err, liked)
	}
	var albums []spotify.SavedAlbum
	if err := c.SavedAlbums(ctx, func(p []spotify.SavedAlbum, _ int) { albums = append(albums, p...) }); err != nil || len(albums) != 2 || len(albums[0].Album.Tracks.Items) == 0 {
		t.Errorf("albums: %v %+v", err, albums)
	}
	if ar, err := c.FollowedArtists(ctx); err != nil || len(ar) != 2 {
		t.Errorf("artists: %v %+v", err, ar)
	}
	pls, err := c.Playlists(ctx)
	if err != nil || len(pls) != 2 || pls[0].Count() != 3 {
		t.Fatalf("playlists: %v %+v", err, pls)
	}
	if items, err := c.PlaylistItems(ctx, "road"); err != nil || len(items) != 3 || items[0].Song() == nil {
		t.Errorf("items: %v %+v", err, items)
	}
	// Spotify keeps the songs of others' playlists to itself.
	var e *spotify.Error
	if _, err := c.PlaylistItems(ctx, "hits"); !errors.As(err, &e) || e.Status != 403 {
		t.Errorf("others' playlist: %v", err)
	}
	if r, err := c.Search(ctx, "hello", 0); err != nil || len(r.Tracks.Items) != 1 {
		t.Errorf("search: %v %+v", err, r)
	}
}

// The library's calls take URIs, forty at a time, in the query.
func TestSaveInBatches(t *testing.T) {
	s := server(t)
	c := spotify.New(s.Session(), nil)
	var uris []string
	for i := range 45 {
		uris = append(uris, spotify.TrackURI(strings.Repeat("x", i+1)))
	}
	if err := c.Save(context.Background(), uris); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, r := range s.Requests {
		if strings.HasPrefix(r, "PUT /v1/me/library?uris=") {
			n++
		}
	}
	if n != 2 {
		t.Errorf("%d requests, want 2: %q", n, s.Requests)
	}
	ok, err := c.Contains(context.Background(), []string{spotify.AlbumURI("divide"), spotify.AlbumURI("25")})
	if err != nil || len(ok) != 2 || !ok[0] || ok[1] {
		t.Errorf("contains: %v %v", ok, err)
	}
}

// The player: songs from one of them, on a device; no device is told as
// Spotify tells it.
func TestPlayer(t *testing.T) {
	s := server(t)
	c := spotify.New(s.Session(), nil)
	ctx := context.Background()
	if err := c.Pause(ctx, ""); !spotify.IsReason(err, spotify.ReasonNoDevice) {
		t.Errorf("no device: %v", err)
	}
	err := c.PlayOn(ctx, "dev-mac", spotify.Play{URIs: []string{"spotify:track:divide-1", "spotify:track:divide-2"}, Offset: 1, Position: 3 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Last("PUT /v1/me/player/play"); !strings.Contains(got, `"offset":{"position":1}`) || !strings.Contains(got, `"position_ms":3000`) || !strings.Contains(got, "device_id=dev-mac") {
		t.Errorf("play: %s", got)
	}
	st, err := c.State(ctx)
	if err != nil || st == nil || st.Item.ID != "divide-2" || !st.IsPlaying || st.Device.Name != "Studio Mac" {
		t.Fatalf("state: %v %+v", err, st)
	}
	if err := c.Pause(ctx, "dev-mac"); err != nil {
		t.Error(err)
	}
	if st, _ := c.State(ctx); st.IsPlaying {
		t.Error("still playing after Pause")
	}
}

func TestImageTag(t *testing.T) {
	tag := spotify.ImageTag([]spotify.Image{{URL: "https://i.scdn.co/image/small", Width: 64}, {URL: "https://i.scdn.co/image/big", Width: 640}, {URL: "https://i.scdn.co/image/mid", Width: 300}})
	if tag != "640=big|300=mid|64=small" {
		t.Fatalf("tag %q", tag)
	}
	for px, want := range map[int]string{48: "small", 96: "mid", 300: "mid", 320: "big", 2000: "big"} {
		if got := spotify.ImageURL(tag, px); got != "https://i.scdn.co/image/"+want {
			t.Errorf("%d px: %s", px, got)
		}
	}
	mosaic := spotify.ImageTag([]spotify.Image{{URL: "https://mosaic.scdn.co/640/abc"}})
	if spotify.ImageURL(mosaic, 300) != "https://mosaic.scdn.co/640/abc" {
		t.Errorf("mosaic %q", mosaic)
	}
}
