package jam

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"github.com/coder/websocket"
)

// What comes over the network is anyone's word. A few bytes of JSON can
// ask for a great deal of memory, as "[{},{},…" does of a list of songs,
// and an ID may be made to be a path: what a guest says is read here, no
// more of it than a guest has reason to say, and songs are cleaned.

// guestMsg is Msg as the host reads it: of what a guest says, only.
type guestMsg struct {
	T     string    `json:"t"`
	Hello *Hello    `json:"hello"`
	T0    int64     `json:"t0"`
	Ask   *guestAsk `json:"ask"`
}

// guestAsk is Ask as the host reads it.
type guestAsk struct {
	Ask
	Songs askSongs `json:"songs"` // in place of Ask's
}

func (g *guestAsk) ask() Ask {
	a := g.Ask
	a.Songs = g.Songs
	return a
}

const (
	maxAskSongs  = 100 // of an ask to add
	maxAskPlaces = 300 // of an ask to move: more than a state has
)

// askSongs reads the first songs of a list, and passes over the rest.
type askSongs []Song

func (l *askSongs) UnmarshalJSON(b []byte) error {
	*l = nil
	d := json.NewDecoder(bytes.NewReader(b))
	if t, err := d.Token(); err != nil || t != json.Delim('[') {
		return err // null, as of none
	}
	for d.More() && len(*l) < maxAskSongs {
		var s Song
		if err := d.Decode(&s); err != nil {
			return err
		}
		s.clean()
		*l = append(*l, s)
	}
	return nil
}

func readGuest(ctx context.Context, c *websocket.Conn) (guestMsg, error) {
	var m guestMsg
	_, data, err := c.Read(ctx)
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return m, err
	}
	if m.Ask != nil && (len(m.Ask.At) > maxAskPlaces || len(m.Ask.Keys) > maxAskPlaces+1) {
		return m, errors.New("jam: an ask of more places than a queue sent has")
	}
	return m, nil
}

// clean makes a song that came over the network one that can be shown,
// and whose IDs can be part of a file's name and of an address.
func (s *Song) clean() {
	if s == nil {
		return
	}
	s.Server, s.ID, s.ImageItem = cleanID(s.Server), cleanID(s.ID), cleanID(s.ImageItem)
	if s.Server == SpotifyServer {
		// Its album and artists are the same for all, and so its picture.
		s.AlbumID, s.ArtistIDs, s.AlbumArtistIDs = cleanID(s.AlbumID), cleanIDs(s.ArtistIDs), cleanIDs(s.AlbumArtistIDs)
		if !spotifyPicture(s.ImageTag) {
			s.ImageTag = ""
		}
	} else {
		s.AlbumID, s.ArtistIDs, s.AlbumArtistIDs = "", nil, nil // of a library of their own
	}
	s.Name, s.Album, s.Artist = short(s.Name), short(s.Album), short(s.Artist)
	if len(s.ImageTag) > 1000 {
		s.ImageTag = ""
	}
	if !(s.Seconds >= 0 && s.Seconds < 7*24*3600) {
		s.Seconds = 0
	}
	s.SortKey, s.ArtistKey, s.AlbumKey = "", "", "" // made anew
}

// cleanID is an ID of a server, a song or a picture, "" when it is not one:
// letters, digits, and - and _ between them.
func cleanID(id string) string {
	if len(id) > 64 {
		return ""
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || c == '-' || c == '_') {
			return ""
		}
	}
	return id
}

func cleanIDs(ids []string) []string {
	var out []string
	for _, id := range ids[:min(len(ids), 20)] {
		if id = cleanID(id); id != "" {
			out = append(out, id)
		}
	}
	return out
}

// spotifyPicture reports whether the picture a tag names is at Spotify's,
// and not anywhere someone would have the others ask: its parts are
// widths and names of files, or the whole addresses of some.
func spotifyPicture(tag string) bool {
	for part := range strings.SplitSeq(tag, "|") {
		_, name, _ := strings.Cut(part, "=")
		if !strings.Contains(name, ":") {
			continue
		}
		u, err := url.Parse(name)
		if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" ||
			!strings.HasSuffix(u.Hostname(), ".scdn.co") && !strings.HasSuffix(u.Hostname(), ".spotifycdn.com") {
			return false
		}
	}
	return true
}

func short(s string) string {
	const most = 400
	if len(s) <= most {
		return s
	}
	return strings.ToValidUTF8(s[:most], "")
}
