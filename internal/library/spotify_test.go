package library_test

import (
	"context"
	"testing"

	"aurelia/internal/library"
	"aurelia/internal/spotify"
	"aurelia/internal/spotify/spotifytest"
)

// The library of a Spotify account: the albums saved, with their songs;
// the liked songs as favorites, with the albums they are from known in
// part; the followed artists as favorites; the playlists, those of others
// marked as followed; and what was played lately and most.
func TestSyncSpotify(t *testing.T) {
	s := spotifytest.New()
	s.Use(t.Cleanup)
	c := spotify.New(s.Session(), nil)
	var partial *library.Data
	d, err := library.SyncSpotify(context.Background(), c, nil, nil, func(p *library.Data) { partial = p })
	if err != nil {
		t.Fatal(err)
	}
	if partial == nil || len(partial.Albums) != 2 {
		t.Errorf("partial: %+v", partial)
	}
	l := library.Build(*d)
	if len(l.Albums) != 2 || l.Album("divide") == nil || !l.Album("divide").Favorite || l.Album("divide").Year != 2017 {
		t.Errorf("albums: %+v", l.Albums)
	}
	if got := l.AlbumSongs("divide"); len(got) != 4 || got[3].Name != "Shape of You" || !got[3].Favorite || got[0].Favorite {
		t.Errorf("Divide's songs: %+v", got)
	}
	// "Hello" is liked, of an album not saved: in the library, its album
	// known in part and not listed.
	hello := l.Song("25-1")
	if hello == nil || !hello.Favorite || hello.Album != "25" || hello.ImageItem != "25" {
		t.Fatalf("Hello: %+v", hello)
	}
	if al := l.Album("25"); al == nil || !al.Partial || al.Songs != 2 {
		t.Errorf("25: %+v", al)
	}
	if len(l.Songs) != 8 {
		t.Errorf("%d songs, want 8 (7 of the albums saved, and Hello)", len(l.Songs))
	}
	// The artists: those followed, favorites with pictures, and those of
	// the albums saved; Adele only beyond the library.
	if len(l.Artists) != 2 || !l.Artist("ed").Favorite || l.Artist("ed").ImageTag == "" {
		t.Errorf("artists: %+v", l.Artists)
	}
	if ad := l.Artist("adele"); ad == nil {
		t.Errorf("Adele: %+v", ad)
	}
	if len(l.Playlists) != 3 || l.Playlist("road").Followed || !l.Playlist("hits").Followed || !l.Playlist("chill").Followed || l.Playlist("road").Songs != 3 {
		t.Errorf("playlists: %+v", l.Playlists)
	}
	// Played lately: Send My Love, beyond the library, an hour ago.
	if sml := l.Song("25-2"); sml == nil || sml.LastPlayed == 0 {
		t.Errorf("Send My Love: %+v", sml)
	}
	if len(d.TopSongs) != 2 || d.TopSongs[0] != "lemonade-3" || len(d.TopArtists) != 2 || d.TopArtists[0] != "bey" {
		t.Errorf("top: %v %v", d.TopSongs, d.TopArtists)
	}
	// An album read whole later takes the place of the part.
	al := s.Albums["25"]
	var songs []library.Song
	for i := range al.Tracks.Items {
		songs = append(songs, library.SpotifySong(&al.Tracks.Items[i], al))
	}
	list := l.AddAlbum(library.SpotifyAlbum(al), songs)
	if len(list) != 2 || list[0] != hello || l.Album("25").Partial || len(l.AlbumSongs("25")) != 2 {
		t.Errorf("after AddAlbum: %+v", list)
	}
}
