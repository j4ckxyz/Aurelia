package library

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"aurelia/internal/spotify"
)

// A Spotify library is what the user keeps in Spotify's own: the albums
// they saved, with all their songs; their Liked Songs, which are the
// favorites; the artists they follow, the favorite artists; and their
// playlists, with those of others they follow. The albums and artists of
// liked songs, and the songs played lately, are known beyond it (the
// More lists), so that their pages and Home can show them.

// SpotifyAlbum converts an album of Spotify's. Its songs are counted from
// the tracks that come with it, or Spotify's count when none do.
func SpotifyAlbum(a *spotify.Album) Album {
	al := Album{ID: a.ID, Name: a.Name, Year: a.Year(), ImageTag: spotify.ImageTag(a.Images), Songs: a.TotalTracks, Genres: a.Genres}
	names := make([]string, 0, len(a.Artists))
	for _, ar := range a.Artists {
		al.ArtistIDs = append(al.ArtistIDs, ar.ID)
		names = append(names, ar.Name)
	}
	al.Artist = strings.Join(names, ", ")
	return al
}

// SpotifyArtist converts an artist of Spotify's.
func SpotifyArtist(a *spotify.Artist) Artist {
	return Artist{ID: a.ID, Name: a.Name, ImageTag: spotify.ImageTag(a.Images)}
}

// SpotifySong converts a track of Spotify's; al is its album, when the
// track came without one, as an album's own tracks do.
func SpotifySong(t *spotify.Track, al *spotify.Album) Song {
	if t.Album != nil {
		al = t.Album
	}
	s := Song{ID: t.ID, Name: t.Name, Track: t.TrackNumber, Disc: t.DiscNumber, Seconds: t.Duration().Seconds()}
	names := make([]string, 0, len(t.Artists))
	for _, ar := range t.Artists {
		s.ArtistIDs = append(s.ArtistIDs, ar.ID)
		names = append(names, ar.Name)
	}
	s.Artist = strings.Join(names, ", ")
	if al != nil {
		s.Album, s.AlbumID, s.Year = al.Name, al.ID, al.Year()
		for _, ar := range al.Artists {
			s.AlbumArtistIDs = append(s.AlbumArtistIDs, ar.ID)
		}
		s.ImageItem, s.ImageTag = al.ID, spotify.ImageTag(al.Images)
		if s.ImageTag == "" {
			s.ImageItem = ""
		}
	}
	return s
}

// spotifyBuild gathers a Spotify library as it is read.
type spotifyBuild struct {
	d          *Data
	albums     map[string]int // index in d.Albums
	moreAlbums map[string]int
	artists    map[string]int
	more       map[string]int // index in d.MoreArtists
	songs      map[string]int
	moreSongs  map[string]int
}

func (b *spotifyBuild) album(a *spotify.Album, added int64) {
	if _, ok := b.albums[a.ID]; ok {
		return
	}
	al := SpotifyAlbum(a)
	al.Added = added
	b.albums[a.ID] = len(b.d.Albums)
	b.d.Albums = append(b.d.Albums, al)
	if a.Tracks != nil {
		for i := range a.Tracks.Items {
			s := SpotifySong(&a.Tracks.Items[i], a)
			s.Added = added
			b.song(s, true)
		}
	}
	for i := range a.Artists {
		b.artist(&a.Artists[i], true)
	}
}

// song puts a song in the library, or among those known beyond it.
func (b *spotifyBuild) song(s Song, own bool) *Song {
	if i, ok := b.songs[s.ID]; ok {
		return &b.d.Songs[i]
	}
	if i, ok := b.moreSongs[s.ID]; ok {
		if !own {
			return &b.d.MoreSongs[i]
		}
		// Known beyond the library until now: it moves in.
		s.LastPlayed = max(s.LastPlayed, b.d.MoreSongs[i].LastPlayed)
		b.d.MoreSongs[i].ID = ""
		delete(b.moreSongs, s.ID)
	}
	if own {
		b.songs[s.ID] = len(b.d.Songs)
		b.d.Songs = append(b.d.Songs, s)
		return &b.d.Songs[len(b.d.Songs)-1]
	}
	b.moreSongs[s.ID] = len(b.d.MoreSongs)
	b.d.MoreSongs = append(b.d.MoreSongs, s)
	return &b.d.MoreSongs[len(b.d.MoreSongs)-1]
}

// moreAlbum makes an album known, in part, for a song of it beyond the
// saved albums.
func (b *spotifyBuild) moreAlbum(a *spotify.Album) {
	if a == nil || a.ID == "" {
		return
	}
	if _, ok := b.albums[a.ID]; ok {
		return
	}
	if _, ok := b.moreAlbums[a.ID]; ok {
		return
	}
	al := SpotifyAlbum(a)
	al.Partial = true
	b.moreAlbums[a.ID] = len(b.d.MoreAlbums)
	b.d.MoreAlbums = append(b.d.MoreAlbums, al)
	for i := range a.Artists {
		b.artist(&a.Artists[i], false)
	}
}

// artist makes an artist known: among the library's when own, else
// beyond it. A picture fills in one known without.
func (b *spotifyBuild) artist(a *spotify.Artist, own bool) {
	ar := SpotifyArtist(a)
	if i, ok := b.artists[a.ID]; ok {
		if b.d.Artists[i].ImageTag == "" {
			b.d.Artists[i].ImageTag = ar.ImageTag
		}
		return
	}
	if i, ok := b.more[a.ID]; ok {
		if !own {
			if b.d.MoreArtists[i].ImageTag == "" {
				b.d.MoreArtists[i].ImageTag = ar.ImageTag
			}
			return
		}
		if ar.ImageTag == "" {
			ar.ImageTag = b.d.MoreArtists[i].ImageTag
		}
		b.d.MoreArtists[i].ID = ""
		delete(b.more, a.ID)
	}
	if own {
		b.artists[a.ID] = len(b.d.Artists)
		b.d.Artists = append(b.d.Artists, ar)
		return
	}
	b.more[a.ID] = len(b.d.MoreArtists)
	b.d.MoreArtists = append(b.d.MoreArtists, ar)
}

// trackBeyond makes a song known that may not be of the library, with
// its album and artists.
func (b *spotifyBuild) trackBeyond(t *spotify.Track) *Song {
	if t == nil || t.ID == "" || t.IsLocal {
		return nil
	}
	b.moreAlbum(t.Album)
	for i := range t.Artists {
		b.artist(&t.Artists[i], false)
	}
	return b.song(SpotifySong(t, nil), false)
}

// artistPictures is the most artists asked for their pictures in one
// reading of the library: Spotify gives them one at a time now.
const artistPictures = 150

// SyncSpotify reads the user's library from Spotify, as Sync does from a
// server; prev is the library read before, whose artists' pictures are
// kept rather than asked for again.
func SyncSpotify(ctx context.Context, c *spotify.Client, prev *Library, progress func(Progress), partial func(*Data)) (*Data, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		mu       sync.Mutex
		firstErr error
		saved    []spotify.SavedAlbum
		liked    []spotify.SavedTrack
		followed []spotify.Artist
		lists    []spotify.Playlist
		recent   []spotify.PlayHistory
		top      []spotify.Track
		topAr    []spotify.Artist
		done     int
		totals   = map[string]int{}
	)
	report := func(kind string, n, total int) {
		mu.Lock()
		defer mu.Unlock()
		done += n
		totals[kind] = total
		if progress != nil {
			all := 0
			for _, t := range totals {
				all += t
			}
			progress(Progress{Done: min(done, all), Total: max(all, done)})
		}
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, 3)
	run := func(fn func() error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if ctx.Err() != nil {
				return
			}
			if err := fn(); err != nil {
				mu.Lock()
				if firstErr == nil {
					firstErr = err
					cancel()
				}
				mu.Unlock()
			}
		}()
	}
	// What can be missed without losing the library: what was played
	// lately and most. An account Spotify will not tell them of still
	// has its library.
	optional := func(fn func() error) func() error {
		return func() error {
			fn()
			return nil
		}
	}
	run(func() error {
		return c.SavedAlbums(ctx, func(p []spotify.SavedAlbum, total int) {
			mu.Lock()
			saved = append(saved, p...)
			mu.Unlock()
			report("albums", len(p), total)
		})
	})
	run(func() (err error) { followed, err = c.FollowedArtists(ctx); return })
	run(func() (err error) { lists, err = c.Playlists(ctx); return })
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	// The albums with more songs than come with them.
	for i := range saved {
		if al := &saved[i].Album; al.Tracks != nil && al.Tracks.Next != "" {
			run(func() error { return c.RestOfAlbum(ctx, al) })
		}
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	me := c.Session().UserID
	d := &Data{Version: dataVersion, Source: "spotify"}
	b := &spotifyBuild{d: d, albums: map[string]int{}, moreAlbums: map[string]int{}, artists: map[string]int{}, more: map[string]int{}, songs: map[string]int{}, moreSongs: map[string]int{}}
	for i := range followed {
		b.artist(&followed[i], true)
		d.Artists[len(d.Artists)-1].Favorite = true
	}
	for i := range saved {
		b.album(&saved[i].Album, saved[i].AddedAt.Unix())
		d.Albums[len(d.Albums)-1].Favorite = true
	}
	for _, p := range lists {
		if p.ID == "" {
			continue
		}
		pl := Playlist{ID: p.ID, Name: p.Name, ImageTag: spotify.ImageTag(p.Images), Songs: p.Count(), OwnerName: p.Owner.DisplayName}
		pl.Followed = p.Owner.ID != me && !p.Collaborative
		d.Playlists = append(d.Playlists, pl)
	}
	if partial != nil {
		first := *d
		first.Albums, first.Artists, first.Playlists, first.Songs = slices.Clone(d.Albums), slices.Clone(d.Artists), slices.Clone(d.Playlists), slices.Clone(d.Songs)
		partial(&first)
	}
	run(func() error {
		return c.SavedTracks(ctx, func(p []spotify.SavedTrack, total int) {
			mu.Lock()
			liked = append(liked, p...)
			mu.Unlock()
			report("liked", len(p), total)
		})
	})
	run(optional(func() (err error) { recent, err = c.RecentlyPlayed(ctx); return }))
	run(optional(func() (err error) { top, err = c.TopTracks(ctx, "medium_term"); return }))
	run(optional(func() (err error) { topAr, err = c.TopArtists(ctx, "medium_term"); return }))
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	// Liked songs are the favorites; those of albums not saved come into
	// the library with them, their albums known in part.
	for i := range liked {
		t := &liked[i].Track
		if t.ID == "" || t.IsLocal {
			continue
		}
		b.moreAlbum(t.Album)
		for j := range t.Artists {
			b.artist(&t.Artists[j], false)
		}
		s := SpotifySong(t, nil)
		s.Added = liked[i].AddedAt.Unix()
		got := b.song(s, true)
		got.Favorite = true
	}
	for i := range topAr {
		b.artist(&topAr[i], false)
		d.TopArtists = append(d.TopArtists, topAr[i].ID)
	}
	for i := range top {
		if s := b.trackBeyond(&top[i]); s != nil {
			d.TopSongs = append(d.TopSongs, s.ID)
		}
	}
	for i := range recent {
		if s := b.trackBeyond(&recent[i].Track); s != nil {
			s.LastPlayed = max(s.LastPlayed, recent[i].PlayedAt.Unix())
		}
	}
	// What moved into the library left an empty place beyond it.
	d.MoreSongs = slices.DeleteFunc(d.MoreSongs, func(s Song) bool { return s.ID == "" })
	d.MoreArtists = slices.DeleteFunc(d.MoreArtists, func(a Artist) bool { return a.ID == "" })
	// Albums known in part count the songs Spotify says they have.
	for i := range d.MoreAlbums {
		d.MoreAlbums[i].Seconds = 0
	}

	// The pictures of the library's artists, which come with followed
	// ones only: those known before are kept, the rest asked for, a few.
	var missing []*Artist
	for i := range d.Artists {
		ar := &d.Artists[i]
		if ar.ImageTag == "" && prev != nil {
			if old := prev.Artist(ar.ID); old != nil {
				ar.ImageTag = old.ImageTag
			}
		}
		if ar.ImageTag == "" {
			missing = append(missing, ar)
		}
	}
	missing = missing[:min(len(missing), artistPictures)]
	pics := make([]string, len(missing))
	sem2 := make(chan struct{}, 2)
	var wg2 sync.WaitGroup
	for i, ar := range missing {
		wg2.Add(1)
		go func() {
			defer wg2.Done()
			sem2 <- struct{}{}
			defer func() { <-sem2 }()
			if ctx.Err() != nil {
				return
			}
			if full, err := c.Artist(ctx, ar.ID); err == nil {
				pics[i] = spotify.ImageTag(full.Images)
			}
		}()
	}
	wg2.Wait()
	for i, ar := range missing {
		if pics[i] != "" {
			ar.ImageTag = pics[i]
		}
	}
	d.SyncedAt = time.Now()
	return d, nil
}
