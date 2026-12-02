package main

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"aurelia/internal/library"
	"aurelia/internal/spotify"
)

// The pages, and parts of pages, that are Spotify's alone.

func trackURIs(songs []*library.Song) []string {
	out := make([]string, len(songs))
	for i, s := range songs {
		out[i] = spotify.TrackURI(s.ID)
	}
	return out
}

// refreshSpotifyPlaylists reads the user's playlists from Spotify again,
// and shows them.
func (a *App) refreshSpotifyPlaylists(sc *spotify.Client, then func()) {
	me := sc.Session().UserID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		lists, err := sc.Playlists(ctx)
		a.update(func() {
			if err != nil {
				a.toastError("Could not read the playlists", err)
				return
			}
			var list []library.Playlist
			for _, p := range lists {
				list = append(list, library.Playlist{
					ID: p.ID, Name: p.Name, ImageTag: spotify.ImageTag(p.Images), Songs: p.Count(), OwnerName: p.Owner.DisplayName,
					Followed: p.Owner.ID != me && !p.Collaborative,
				})
			}
			a.lib.SetPlaylists(list)
			a.libGen++
			for k := range a.pages.fetched {
				if strings.HasPrefix(k, "playlist:") {
					delete(a.pages.fetched, k)
				}
			}
			if then != nil {
				then()
			}
		})
	}()
}

// followedPlaylistPage shows a playlist of someone else's that the user
// follows on Spotify, which tells its songs only to their owner: it plays
// whole, in Spotify.
func (a *App) followedPlaylistPage(c *ui.Context, pl *library.Playlist) {
	rows := a.rows(c, "/playlist/"+pl.ID, "followed", func(add func(func(c *ui.Context))) {
		add(func(c *ui.Context) {
			a.hero(c, hero{
				kind: "Playlist", title: pl.Name, id: pl.ID, tag: pl.ImageTag, glyph: "list-music",
				meta: func() {
					if pl.OwnerName != "" {
						ui.Text(c, pl.OwnerName).FontWeight(600).SingleLine()
						a.metaDot(c)
					}
					a.metaText(c, count(pl.Songs, "song", "songs"))
				},
				play:    func() { a.playContext(spotify.PlaylistURI(pl.ID), false) },
				shuffle: func() { a.playContext(spotify.PlaylistURI(pl.ID), true) },
				menu: func(m *ui.Menu) {
					a.pinMenu(m, "playlist", pl.ID, pl.Name)
					m.Separator()
					if m.Item("Remove from Your Library").Chosen() {
						a.unfollowPlaylist(pl)
					}
				},
			})
		})
		add(func(c *ui.Context) {
			a.emptyState(c, "list-music", "Spotify keeps this playlist's songs to itself",
				"Spotify tells apps like Aurelia the songs of your own playlists only. This one plays whole: Play, or Shuffle, and its songs show in the queue as they come.")
		})
	})
	a.list(c, rows)
}

// unfollowPlaylist takes a playlist of someone else's out of the user's
// library.
func (a *App) unfollowPlaylist(pl *library.Playlist) {
	id, name := pl.ID, pl.Name
	a.playlistChange("Could not remove "+name, nil, func(ctx context.Context, sc *spotify.Client) error {
		return sc.Remove(ctx, []string{spotify.PlaylistURI(id)})
	}, func() {
		a.toast("Removed " + name + " from your library")
		if a.router.Path() == "/playlist/"+id {
			a.router.Back()
		}
		a.refreshPlaylists(nil)
	})
}

// spotifyResults adds to a search what Spotify has beyond the library:
// songs, albums and artists, without those the library showed already.
func (a *App) spotifyResults(add func(func(c *ui.Context)), cols int, r *spotSearch, shown map[string]bool) {
	if r == nil {
		add(func(c *ui.Context) {
			ui.Text(c, "Searching Spotify…").TextColor(a.pal.muted).Padding(18, pagePad)
		})
		return
	}
	if r.err != "" {
		add(func(c *ui.Context) {
			ui.Text(c, "Spotify did not answer: "+r.err).TextColor(a.pal.muted).Padding(18, pagePad)
		})
		return
	}
	var songs []*library.Song
	for _, s := range r.songs {
		if !shown[s.ID] {
			songs = append(songs, s)
		}
	}
	if len(songs) > 0 {
		a.section(add, "Songs on Spotify", nil)
		for i, sg := range songs {
			add(func(c *ui.Context) {
				a.songRow(c.Key("sp-"+sg.ID), songRow{song: sg, showAlbum: true, play: func() { a.player.play(songs, i) }})
			})
		}
	}
	var albums []*library.Album
	for _, al := range r.albums {
		if !shown[al.ID] {
			albums = append(albums, al)
		}
	}
	if len(albums) > 0 {
		a.section(add, "Albums on Spotify", nil)
		tileRows(add, len(albums), cols, func(c *ui.Context, i int) { a.albumTile(c, albums[i], "") })
	}
	var artists []*library.Artist
	for _, ar := range r.artists {
		if ar != nil && !shown[ar.ID] {
			artists = append(artists, ar)
		}
	}
	if len(artists) > 0 {
		a.section(add, "Artists on Spotify", nil)
		tileRows(add, len(artists), cols, func(c *ui.Context, i int) { a.artistTile(c, artists[i]) })
	}
}

// spotifyKey says how far a search of Spotify is, for the rows of the
// page to be built again when it answers.
func spotifyKey(r *spotSearch) string {
	if r == nil {
		return "…"
	}
	return fmt.Sprint(len(r.songs), len(r.albums), len(r.artists), r.err)
}

// A Spotify playlist's entry is its song's URI with the song's place in
// the playlist: the same song may be in it twice, and local files, which
// are not shown, take places too.
func spotEntry(uri string, at int) string { return uri + "#" + strconv.Itoa(at) }

// parseSpotEntry returns the URI and the place of an entry; the place is
// -1 when it does not say one.
func parseSpotEntry(e string) (uri string, at int) {
	i := strings.LastIndexByte(e, '#')
	if i < 0 {
		return e, -1
	}
	n, err := strconv.Atoi(e[i+1:])
	if err != nil {
		return e, -1
	}
	return e[:i], n
}

// spotifyMoves turns moves of a playlist's entries, as moveEntries makes
// them, into Spotify's: the place to take one from and the place to put
// it before, as the playlist is at that time, with the places of what is
// not shown in it. ok is false when an entry does not tell its place.
func spotifyMoves(entries []string, moves []entryMove) (out [][2]int, ok bool) {
	n := 0
	for _, e := range entries {
		_, at := parseSpotEntry(e)
		if at < 0 {
			return nil, false
		}
		n = max(n, at+1)
	}
	// The places of the playlist, by the place each entry had at first.
	places := make([]int, n)
	for i := range places {
		places[i] = i
	}
	where := func(e string) int {
		_, at := parseSpotEntry(e)
		return slices.Index(places, at)
	}
	shown := slices.Clone(entries)
	for _, mv := range moves {
		was := slices.Index(shown, mv.entry)
		if was < 0 {
			return nil, false
		}
		shown = slices.Delete(shown, was, was+1)
		from := where(mv.entry)
		before := 0
		switch {
		case mv.to < len(shown):
			before = where(shown[mv.to])
		case len(shown) > 0:
			before = where(shown[len(shown)-1]) + 1
		}
		shown = slices.Insert(shown, min(mv.to, len(shown)), mv.entry)
		out = append(out, [2]int{from, before})
		moved := places[from]
		places = slices.Delete(places, from, from+1)
		if before > from {
			before--
		}
		places = slices.Insert(places, before, moved)
	}
	return out, true
}
