package spotify

import (
	"context"
	"net/url"
	"strconv"
	"strings"
)

// Me returns the user signed in.
func (c *Client) Me(ctx context.Context) (*User, error) {
	var u User
	if err := c.get(ctx, "/me", nil, &u); err != nil {
		return nil, err
	}
	return &u, nil
}

func limit(n int) url.Values { return url.Values{"limit": {strconv.Itoa(n)}} }

// SavedTracks reads the user's Liked Songs, every page, calling each with
// a page as it comes.
func (c *Client) SavedTracks(ctx context.Context, each func(page []SavedTrack, total int)) error {
	return pages(ctx, c, "/me/tracks", limit(50), each)
}

// SavedAlbums reads the albums the user saved, with their first tracks.
func (c *Client) SavedAlbums(ctx context.Context, each func(page []SavedAlbum, total int)) error {
	return pages(ctx, c, "/me/albums", limit(50), each)
}

// FollowedArtists reads the artists the user follows. Their list goes by
// a cursor, not by pages.
func (c *Client) FollowedArtists(ctx context.Context) ([]Artist, error) {
	var all []Artist
	q := url.Values{"type": {"artist"}, "limit": {"50"}}
	for {
		var out struct {
			Artists struct {
				Items   []Artist `json:"items"`
				Cursors struct {
					After string `json:"after"`
				} `json:"cursors"`
				Next string `json:"next"`
			} `json:"artists"`
		}
		if err := c.get(ctx, "/me/following", q, &out); err != nil {
			return nil, err
		}
		all = append(all, out.Artists.Items...)
		if out.Artists.Next == "" || out.Artists.Cursors.After == "" || len(out.Artists.Items) == 0 {
			return all, nil
		}
		q.Set("after", out.Artists.Cursors.After)
	}
}

// Playlists reads the playlists of the user's library: their own, and
// those they follow.
func (c *Client) Playlists(ctx context.Context) ([]Playlist, error) {
	var all []Playlist
	err := pages(ctx, c, "/me/playlists", limit(50), func(p []Playlist, _ int) { all = append(all, p...) })
	return all, err
}

// Playlist reads a playlist's details.
func (c *Client) Playlist(ctx context.Context, id string) (*Playlist, error) {
	var p Playlist
	q := url.Values{"fields": {"id,name,uri,description,images,owner(id,display_name),collaborative,public,snapshot_id,items(total),tracks(total)"}}
	if err := c.get(ctx, "/playlists/"+url.PathEscape(id), q, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// PlaylistItems reads the entries of a playlist, in order. Spotify gives
// them only for the user's own playlists and those they collaborate on:
// for others it answers 403.
func (c *Client) PlaylistItems(ctx context.Context, id string) ([]PlaylistItem, error) {
	var all []PlaylistItem
	q := limit(50)
	q.Set("additional_types", "track")
	err := pages(ctx, c, "/playlists/"+url.PathEscape(id)+"/items", q, func(p []PlaylistItem, _ int) { all = append(all, p...) })
	return all, err
}

// Album reads an album, with all of its tracks.
func (c *Client) Album(ctx context.Context, id string) (*Album, error) {
	var a Album
	if err := c.get(ctx, "/albums/"+url.PathEscape(id), nil, &a); err != nil {
		return nil, err
	}
	if err := c.RestOfAlbum(ctx, &a); err != nil {
		return nil, err
	}
	return &a, nil
}

// RestOfAlbum reads the tracks of an album past the first page, which is
// all that comes with it.
func (c *Client) RestOfAlbum(ctx context.Context, a *Album) error {
	if a.Tracks == nil || a.Tracks.Next == "" {
		return nil
	}
	n, err := url.Parse(a.Tracks.Next)
	if err != nil {
		return nil
	}
	path := strings.TrimPrefix(n.Path, mustPath(c.api))
	err = pages(ctx, c, path, n.Query(), func(p []Track, _ int) { a.Tracks.Items = append(a.Tracks.Items, p...) })
	a.Tracks.Next = ""
	return err
}

// Artist reads an artist, with their pictures.
func (c *Client) Artist(ctx context.Context, id string) (*Artist, error) {
	var a Artist
	if err := c.get(ctx, "/artists/"+url.PathEscape(id), nil, &a); err != nil {
		return nil, err
	}
	return &a, nil
}

// ArtistAlbumsLimit is the most of an artist's albums Spotify gives at
// once: more is refused.
const ArtistAlbumsLimit = 10

// ArtistAlbums reads an artist's albums and singles, without their
// tracks, up to most.
func (c *Client) ArtistAlbums(ctx context.Context, id string, most int) ([]Album, error) {
	var all []Album
	q := url.Values{"include_groups": {"album,single,compilation"}, "limit": {strconv.Itoa(ArtistAlbumsLimit)}}
	path := "/artists/" + url.PathEscape(id) + "/albums"
	for len(all) < most {
		var p Paging[Album]
		q.Set("offset", strconv.Itoa(len(all)))
		if err := c.get(ctx, path, q, &p); err != nil {
			return nil, err
		}
		all = append(all, p.Items...)
		if p.Next == "" || len(p.Items) == 0 {
			break
		}
	}
	return all[:min(len(all), most)], nil
}

// Results is what a search finds of each kind.
type Results struct {
	Tracks  Paging[Track]  `json:"tracks"`
	Albums  Paging[Album]  `json:"albums"`
	Artists Paging[Artist] `json:"artists"`
}

// SearchLimit is the most of each kind Spotify gives at once.
const SearchLimit = 10

// Search looks for songs, albums and artists in all of Spotify.
func (c *Client) Search(ctx context.Context, term string, offset int) (*Results, error) {
	var r Results
	q := url.Values{"q": {term}, "type": {"track,album,artist"}, "limit": {strconv.Itoa(SearchLimit)}, "offset": {strconv.Itoa(offset)}}
	if err := c.get(ctx, "/search", q, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// SearchTracks looks for songs only, up to most of them.
func (c *Client) SearchTracks(ctx context.Context, term string, most int) ([]Track, error) {
	var all []Track
	q := url.Values{"q": {term}, "type": {"track"}, "limit": {strconv.Itoa(SearchLimit)}}
	for len(all) < most {
		var r Results
		q.Set("offset", strconv.Itoa(len(all)))
		if err := c.get(ctx, "/search", q, &r); err != nil {
			return nil, err
		}
		all = append(all, r.Tracks.Items...)
		if r.Tracks.Next == "" || len(r.Tracks.Items) == 0 {
			break
		}
	}
	return all[:min(len(all), most)], nil
}

// RecentlyPlayed returns the last songs the user played, up to fifty,
// the last first.
func (c *Client) RecentlyPlayed(ctx context.Context) ([]PlayHistory, error) {
	var p Paging[PlayHistory]
	err := c.get(ctx, "/me/player/recently-played", limit(50), &p)
	return p.Items, err
}

// TopTracks returns the songs the user plays most, the most first, over
// a span: "short_term" (four weeks), "medium_term" (six months) or
// "long_term" (a year).
func (c *Client) TopTracks(ctx context.Context, span string) ([]Track, error) {
	var p Paging[Track]
	q := limit(50)
	q.Set("time_range", span)
	err := c.get(ctx, "/me/top/tracks", q, &p)
	return p.Items, err
}

// TopArtists returns the artists the user plays most, as TopTracks.
func (c *Client) TopArtists(ctx context.Context, span string) ([]Artist, error) {
	var p Paging[Artist]
	q := limit(50)
	q.Set("time_range", span)
	err := c.get(ctx, "/me/top/artists", q, &p)
	return p.Items, err
}

// libraryBatch is the most URIs a call on the library takes.
const libraryBatch = 40

// Save puts songs, albums, artists (followed) or playlists in the user's
// library, by their URIs.
func (c *Client) Save(ctx context.Context, uris []string) error {
	return batches(uris, libraryBatch, func(part []string) error {
		return c.do(ctx, "PUT", "/me/library", url.Values{"uris": {strings.Join(part, ",")}}, nil, nil)
	})
}

// Remove takes songs, albums, artists or playlists out of the library;
// a playlist is unfollowed, which for one's own is what deleting it is.
func (c *Client) Remove(ctx context.Context, uris []string) error {
	return batches(uris, libraryBatch, func(part []string) error {
		return c.do(ctx, "DELETE", "/me/library", url.Values{"uris": {strings.Join(part, ",")}}, nil, nil)
	})
}

// Contains reports which of uris are in the library.
func (c *Client) Contains(ctx context.Context, uris []string) ([]bool, error) {
	var all []bool
	err := batches(uris, libraryBatch, func(part []string) error {
		var out []bool
		if err := c.get(ctx, "/me/library/contains", url.Values{"uris": {strings.Join(part, ",")}}, &out); err != nil {
			return err
		}
		all = append(all, out...)
		return nil
	})
	return all, err
}

func batches(list []string, n int, fn func([]string) error) error {
	for len(list) > 0 {
		part := list[:min(n, len(list))]
		list = list[len(part):]
		if err := fn(part); err != nil {
			return err
		}
	}
	return nil
}

// CreatePlaylist makes a private playlist of the user's, with songs, and
// returns it.
func (c *Client) CreatePlaylist(ctx context.Context, name string, uris []string) (*Playlist, error) {
	var p Playlist
	if err := c.do(ctx, "POST", "/me/playlists", nil, map[string]any{"name": name, "public": false}, &p); err != nil {
		return nil, err
	}
	if len(uris) > 0 {
		if err := c.AddToPlaylist(ctx, p.ID, uris); err != nil {
			return &p, err
		}
	}
	return &p, nil
}

// AddToPlaylist puts songs at the end of a playlist.
func (c *Client) AddToPlaylist(ctx context.Context, id string, uris []string) error {
	return batches(uris, 100, func(part []string) error {
		return c.do(ctx, "POST", "/playlists/"+url.PathEscape(id)+"/items", nil, map[string]any{"uris": part}, nil)
	})
}

// InsertInPlaylist adds songs to a playlist at a place: before the entry
// that is at that place now.
func (c *Client) InsertInPlaylist(ctx context.Context, id string, uris []string, at int) error {
	return c.do(ctx, "POST", "/playlists/"+url.PathEscape(id)+"/items", nil, map[string]any{"uris": uris, "position": at}, nil)
}

// RemoveFromPlaylist takes every entry of songs out of a playlist.
func (c *Client) RemoveFromPlaylist(ctx context.Context, id string, uris []string) error {
	return batches(uris, 100, func(part []string) error {
		items := make([]map[string]string, len(part))
		for i, u := range part {
			items[i] = map[string]string{"uri": u}
		}
		return c.do(ctx, "DELETE", "/playlists/"+url.PathEscape(id)+"/items", nil, map[string]any{"items": items}, nil)
	})
}

// RenamePlaylist gives a playlist a new name.
func (c *Client) RenamePlaylist(ctx context.Context, id, name string) error {
	return c.do(ctx, "PUT", "/playlists/"+url.PathEscape(id), nil, map[string]any{"name": name}, nil)
}

// MovePlaylistItem moves the entry at from to the place before the
// entry at before, of the order as it was.
func (c *Client) MovePlaylistItem(ctx context.Context, id string, from, before int) error {
	return c.do(ctx, "PUT", "/playlists/"+url.PathEscape(id)+"/items", nil, map[string]any{"range_start": from, "insert_before": before, "range_length": 1}, nil)
}
