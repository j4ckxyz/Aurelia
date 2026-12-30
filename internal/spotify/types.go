package spotify

import (
	"slices"
	"strconv"
	"strings"
	"time"
)

// Paging is a page of a list of the Web API.
type Paging[T any] struct {
	Items  []T    `json:"items"`
	Next   string `json:"next"`
	Total  int    `json:"total"`
	Offset int    `json:"offset"`
}

// Image is a picture at one size.
type Image struct {
	URL    string `json:"url"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// User is a user of Spotify.
type User struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
}

// Artist is an artist; the simplified one of an album or a track has no
// pictures.
type Artist struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	URI    string   `json:"uri"`
	Images []Image  `json:"images"`
	Genres []string `json:"genres"`
}

// Album is an album; Tracks is there only when the album is read whole.
type Album struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	URI         string         `json:"uri"`
	AlbumType   string         `json:"album_type"`
	TotalTracks int            `json:"total_tracks"`
	ReleaseDate string         `json:"release_date"`
	Images      []Image        `json:"images"`
	Artists     []Artist       `json:"artists"`
	Genres      []string       `json:"genres"`
	Tracks      *Paging[Track] `json:"tracks"`
}

// Year is the year the album came out, 0 when Spotify does not say.
func (a *Album) Year() int {
	y, _ := strconv.Atoi(strings.SplitN(a.ReleaseDate, "-", 2)[0])
	return y
}

// Track is a song. Its Album is absent from an album's own tracks.
type Track struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	URI         string   `json:"uri"`
	Type        string   `json:"type"` // "track", or "episode" in playlists
	DurationMS  int      `json:"duration_ms"`
	TrackNumber int      `json:"track_number"`
	DiscNumber  int      `json:"disc_number"`
	Explicit    bool     `json:"explicit"`
	IsLocal     bool     `json:"is_local"`
	IsPlayable  *bool    `json:"is_playable"`
	Artists     []Artist `json:"artists"`
	Album       *Album   `json:"album"`
}

// Duration is the length of the track.
func (t *Track) Duration() time.Duration { return time.Duration(t.DurationMS) * time.Millisecond }

// SavedTrack is a track of the user's Liked Songs.
type SavedTrack struct {
	AddedAt time.Time `json:"added_at"`
	Track   Track     `json:"track"`
}

// SavedAlbum is an album the user saved.
type SavedAlbum struct {
	AddedAt time.Time `json:"added_at"`
	Album   Album     `json:"album"`
}

// Playlist is a playlist of the user's library.
type Playlist struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	URI           string  `json:"uri"`
	Description   string  `json:"description"`
	Images        []Image `json:"images"`
	Owner         User    `json:"owner"`
	Collaborative bool    `json:"collaborative"`
	Public        *bool   `json:"public"`
	SnapshotID    string  `json:"snapshot_id"`
	// Items counts the songs. Spotify renamed it from tracks in 2026, and
	// still sends both for a time.
	Items *struct {
		Total int `json:"total"`
	} `json:"items"`
	Tracks *struct {
		Total int `json:"total"`
	} `json:"tracks"`
}

// Count is the number of songs, as far as Spotify tells.
func (p *Playlist) Count() int {
	switch {
	case p.Items != nil:
		return p.Items.Total
	case p.Tracks != nil:
		return p.Tracks.Total
	}
	return 0
}

// PlaylistItem is an entry of a playlist: a track, or an episode.
type PlaylistItem struct {
	AddedAt time.Time `json:"added_at"`
	IsLocal bool      `json:"is_local"`
	// Item is the track; Track is its name before 2026.
	Item  *Track `json:"item"`
	Track *Track `json:"track"`
}

// Song is the entry's track, nil for an episode or nothing.
func (it *PlaylistItem) Song() *Track {
	t := it.Item
	if t == nil {
		t = it.Track
	}
	if t == nil || t.ID == "" || t.Type == "episode" {
		return nil
	}
	return t
}

// PlayHistory is a song the user played.
type PlayHistory struct {
	Track    Track     `json:"track"`
	PlayedAt time.Time `json:"played_at"`
	Context  *Context  `json:"context"`
}

// Context is what a song was played from: an album, a playlist, an
// artist.
type Context struct {
	Type string `json:"type"`
	URI  string `json:"uri"`
}

// Device is a place Spotify plays on: its app on a computer or a phone, a
// speaker.
type Device struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Type          string `json:"type"` // "Computer", "Smartphone", "Speaker", …
	IsActive      bool   `json:"is_active"`
	IsRestricted  bool   `json:"is_restricted"`
	VolumePercent *int   `json:"volume_percent"`
	SupportsVol   bool   `json:"supports_volume"`
}

// PlaybackState is what the user's Spotify plays, and where.
type PlaybackState struct {
	Device       Device   `json:"device"`
	RepeatState  string   `json:"repeat_state"` // "off", "track", "context"
	ShuffleState bool     `json:"shuffle_state"`
	Context      *Context `json:"context"`
	Timestamp    int64    `json:"timestamp"`
	ProgressMS   int      `json:"progress_ms"`
	IsPlaying    bool     `json:"is_playing"`
	Item         *Track   `json:"item"`
	Type         string   `json:"currently_playing_type"`
}

// Queue is the song playing and those that follow it.
type Queue struct {
	CurrentlyPlaying *Track  `json:"currently_playing"`
	Queue            []Track `json:"queue"`
}

// ImageTag packs the sizes of a picture into a short text that names it,
// which ImageURL takes back: "640=hash|300=hash", where a hash stands for
// a picture of Spotify's own address and anything else is the address.
func ImageTag(images []Image) string {
	if len(images) == 0 {
		return ""
	}
	list := slices.Clone(images)
	slices.SortFunc(list, func(a, b Image) int { return b.Width - a.Width })
	var parts []string
	for _, im := range list {
		if im.URL == "" {
			continue
		}
		u := im.URL
		if h, ok := strings.CutPrefix(u, scdn); ok && !strings.ContainsAny(h, "/?|=") {
			u = h
		}
		parts = append(parts, strconv.Itoa(im.Width)+"="+u)
	}
	return strings.Join(parts, "|")
}

const scdn = "https://i.scdn.co/image/"

// ImageURL returns the address of the picture of a tag that is the least
// as large as px, or the largest there is.
func ImageURL(tag string, px int) string {
	best := ""
	for part := range strings.SplitSeq(tag, "|") {
		w, u, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		width, _ := strconv.Atoi(w)
		if !strings.Contains(u, "://") {
			u = scdn + u
		}
		// The parts go from the largest down: the last that is large
		// enough is the smallest that is, and the first is the largest.
		if best == "" || width >= px {
			best = u
		}
	}
	return best
}

// ValidID reports whether an ID is of the form of Spotify's: 22 letters
// and digits.
func ValidID(id string) bool {
	if len(id) != 22 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z') {
			return false
		}
	}
	return true
}

// URIs of things, from their IDs.
func TrackURI(id string) string    { return "spotify:track:" + id }
func AlbumURI(id string) string    { return "spotify:album:" + id }
func ArtistURI(id string) string   { return "spotify:artist:" + id }
func PlaylistURI(id string) string { return "spotify:playlist:" + id }

// IDOf returns the ID of a URI, as "abc" of "spotify:album:abc".
func IDOf(uri string) string {
	if i := strings.LastIndexByte(uri, ':'); i >= 0 {
		return uri[i+1:]
	}
	return uri
}

// KindOf returns the kind of a URI, as "album" of "spotify:album:abc".
func KindOf(uri string) string {
	parts := strings.Split(uri, ":")
	if len(parts) >= 3 {
		return parts[len(parts)-2]
	}
	return ""
}
