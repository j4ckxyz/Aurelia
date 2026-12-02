package library

import "testing"

// Two users of one server and a Spotify account, merged: what the users
// share is had once, liked and played as by either; what another service
// has is had beside it.
func TestMerge(t *testing.T) {
	ada := Build(Data{
		Artists:   []Artist{{ID: "ar1", Name: "Nova"}},
		Albums:    []Album{{ID: "al1", Name: "Tides", ArtistIDs: []string{"ar1"}}},
		Songs:     []Song{{ID: "s1", Name: "Shore", AlbumID: "al1", ArtistIDs: []string{"ar1"}, Plays: 2, LastPlayed: 100}},
		Playlists: []Playlist{{ID: "p1", Name: "Ada's"}, {ID: "p2", Name: "Shared", Others: true}},
	})
	bo := Build(Data{
		Artists:   []Artist{{ID: "ar1", Name: "Nova", Favorite: true}},
		Albums:    []Album{{ID: "al1", Name: "Tides", ArtistIDs: []string{"ar1"}}},
		Songs:     []Song{{ID: "s1", Name: "Shore", AlbumID: "al1", ArtistIDs: []string{"ar1"}, Plays: 3, LastPlayed: 50, Favorite: true}},
		Playlists: []Playlist{{ID: "p2", Name: "Shared"}},
	})
	spot := Build(Data{
		Source:    "spotify",
		Albums:    []Album{{ID: "4uLU6hMCjMI75M1A2tKUQC", Name: "Tides"}},
		Songs:     []Song{{ID: "6rqhFgbbKwnb9MLmUQDhG6", Name: "Shore", AlbumID: "4uLU6hMCjMI75M1A2tKUQC"}},
		MoreSongs: []Song{{ID: "s1"}, {ID: "7ouMYWpwJ422jRcDASZB7P", Name: "Lately"}},
		TopSongs:  []string{"6rqhFgbbKwnb9MLmUQDhG6"},
	})
	l := Merge([]*Library{ada, bo, spot})
	if len(l.Songs) != 2 || len(l.Albums) != 2 || len(l.Artists) != 1 || len(l.Playlists) != 2 {
		t.Fatalf("merged: %d songs, %d albums, %d artists, %d playlists", len(l.Songs), len(l.Albums), len(l.Artists), len(l.Playlists))
	}
	s := l.Song("s1")
	if s.Owners != Of(0)|Of(1) || s.Liked != Of(1) || !s.Favorite || s.Plays != 5 || s.LastPlayed != 100 {
		t.Errorf("the shared song: %+v", *s)
	}
	if ar := l.Artist("ar1"); ar.Owners != Of(0)|Of(1) || ar.Liked != Of(1) || !ar.Favorite {
		t.Errorf("the shared artist: %+v", *ar)
	}
	if p := l.Playlist("p2"); p.Owners != Of(0)|Of(1) || p.Others {
		t.Errorf("a playlist one of them owns: %+v", *p)
	}
	if sp := l.Song("6rqhFgbbKwnb9MLmUQDhG6"); sp == nil || sp.Owners != Of(2) {
		t.Errorf("Spotify's song: %+v", sp)
	}
	// Beyond the library, once, and not what a library has.
	if len(l.MoreSongs) != 1 || l.MoreSongs[0].ID != "7ouMYWpwJ422jRcDASZB7P" || l.Song("7ouMYWpwJ422jRcDASZB7P").Owners != Of(2) {
		t.Errorf("beyond: %+v", l.MoreSongs)
	}
	if len(l.AlbumSongs("al1")) != 1 || len(l.ArtistAlbums("ar1")) != 1 {
		t.Errorf("indexes: %d songs of the album, %d albums of the artist", len(l.AlbumSongs("al1")), len(l.ArtistAlbums("ar1")))
	}
	if len(l.TopSongs) != 1 {
		t.Errorf("top: %v", l.TopSongs)
	}
	// The parts are as they were.
	if ada.Song("s1").Favorite || ada.Song("s1").Plays != 2 {
		t.Error("a part changed")
	}
	// One part is itself, marked.
	if one := Merge([]*Library{bo}); one != bo || bo.Song("s1").Owners != Of(0) || bo.Song("s1").Liked != Of(0) {
		t.Error("a merge of one")
	}
	if o := Of(3) | Of(5); o.First() != 3 || !o.Has(5) || o.Has(4) || Owners(0).First() != -1 {
		t.Error("owners")
	}
}
