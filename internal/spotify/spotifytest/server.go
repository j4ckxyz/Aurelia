// Package spotifytest is a made-up Spotify, enough of its accounts
// service and Web API for the tests of Aurelia: a small library, some
// playlists, and a player that does what it is told.
package spotifytest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"aurelia/internal/spotify"
)

// Server is a made-up Spotify. Its fields are its state, which a test
// sets before and reads after, holding Mu.
type Server struct {
	*httptest.Server
	Mu sync.Mutex

	User       spotify.User
	ClientID   string
	Liked      []spotify.SavedTrack
	Albums     map[string]*spotify.Album // every album there is, with its tracks
	Saved      []string                  // the IDs of the albums saved
	Artists    map[string]*spotify.Artist
	Followed   []string
	Playlists  []*Playlist
	Recent     []spotify.PlayHistory
	TopTracks  []spotify.Track
	TopArtists []spotify.Artist
	Devices    []spotify.Device
	// Player is what plays; nil when nothing.
	Player *spotify.PlaybackState
	// UpNext is the queue after the song playing.
	UpNext []spotify.Track
	// Requests are those received, as "PUT /v1/me/player/play?…" with
	// the body after a space, in order.
	Requests []string
	// Fail answers the requests of a path with an error, as
	// {"/v1/me/player/play": 404}, with Reason.
	Fail       map[string]int
	FailReason string
	// Codes and Tokens are the codes and refresh tokens given out.
	Codes   map[string]bool
	Refresh string
}

// Playlist is a playlist and its songs.
type Playlist struct {
	spotify.Playlist
	Tracks []string // the IDs of its songs
	// Open lists the songs of a playlist of another's, as Spotify does for
	// some.
	Open bool
}

// New starts a made-up Spotify with a small library and points the
// spotify package at it; Close puts things back.
func New() *Server {
	s := &Server{
		User:     spotify.User{ID: "ada", DisplayName: "Ada"},
		ClientID: "0123456789abcdef0123456789abcdef",
		Albums:   map[string]*spotify.Album{},
		Artists:  map[string]*spotify.Artist{},
		Codes:    map[string]bool{},
		Fail:     map[string]int{},
		Refresh:  "refresh-1",
	}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	s.fill()
	return s
}

// Use points the spotify package at the server until the test ends.
func (s *Server) Use(cleanup func(func())) {
	api, accounts := spotify.APIBase, spotify.AccountsBase
	spotify.APIBase, spotify.AccountsBase = s.URL+"/v1", s.URL
	cleanup(func() {
		spotify.APIBase, spotify.AccountsBase = api, accounts
		s.Close()
	})
}

// Session returns a session of the server's user that needs no sign-in.
func (s *Server) Session() spotify.Session {
	return spotify.Session{ClientID: s.ClientID, AccessToken: "token", RefreshToken: s.Refresh, Expiry: time.Now().Add(time.Hour), UserID: s.User.ID, UserName: s.User.DisplayName}
}

func img(h string) []spotify.Image {
	return []spotify.Image{{URL: "https://i.scdn.co/image/640" + h, Width: 640, Height: 640}, {URL: "https://i.scdn.co/image/300" + h, Width: 300, Height: 300}}
}

// fill makes the library: two albums saved, one more that a liked song
// is from, two artists followed, a playlist of the user's and one they
// follow.
func (s *Server) fill() {
	ed := spotify.Artist{ID: "ed", Name: "Ed Sheeran", URI: "spotify:artist:ed"}
	bey := spotify.Artist{ID: "bey", Name: "Beyoncé", URI: "spotify:artist:bey"}
	adele := spotify.Artist{ID: "adele", Name: "Adele", URI: "spotify:artist:adele"}
	for _, a := range []spotify.Artist{ed, bey, adele} {
		full := a
		full.Images = img(a.ID)
		s.Artists[a.ID] = &full
	}
	album := func(id, name, date string, by spotify.Artist, tracks ...string) *spotify.Album {
		al := &spotify.Album{ID: id, Name: name, URI: "spotify:album:" + id, AlbumType: "album", ReleaseDate: date, Images: img(id), Artists: []spotify.Artist{by}, TotalTracks: len(tracks), Tracks: &spotify.Paging[spotify.Track]{}}
		for i, t := range tracks {
			al.Tracks.Items = append(al.Tracks.Items, spotify.Track{ID: id + "-" + strconv.Itoa(i+1), Name: t, URI: "spotify:track:" + id + "-" + strconv.Itoa(i+1), Type: "track", DurationMS: 200000 + 1000*i, TrackNumber: i + 1, DiscNumber: 1, Artists: []spotify.Artist{by}})
		}
		al.Tracks.Total = len(tracks)
		s.Albums[id] = al
		return al
	}
	album("divide", "Divide", "2017-03-03", ed, "Eraser", "Castle on the Hill", "Dive", "Shape of You")
	album("lemonade", "Lemonade", "2016-04-23", bey, "Pray You Catch Me", "Hold Up", "Formation")
	album("25", "25", "2015-11-20", adele, "Hello", "Send My Love")
	s.Saved = []string{"divide", "lemonade"}
	s.Followed = []string{"ed", "bey"}
	s.Liked = []spotify.SavedTrack{{AddedAt: time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC), Track: s.Track("25-1")}, {AddedAt: time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC), Track: s.Track("divide-4")}}
	own := &Playlist{Playlist: spotify.Playlist{ID: "road", Name: "Road trip", URI: "spotify:playlist:road", Owner: s.User, Images: img("road"), SnapshotID: "1"}, Tracks: []string{"divide-2", "25-1", "lemonade-3"}}
	other := &Playlist{Playlist: spotify.Playlist{ID: "hits", Name: "Today's Hits", URI: "spotify:playlist:hits", Owner: spotify.User{ID: "spotify", DisplayName: "Spotify"}, Images: img("hits")}, Tracks: []string{"25-2", "divide-1"}}
	open := &Playlist{Playlist: spotify.Playlist{ID: "chill", Name: "Calm Evening", URI: "spotify:playlist:chill", Owner: spotify.User{ID: "friend", DisplayName: "A friend"}, Images: img("chill")}, Tracks: []string{"lemonade-1", "25-2"}, Open: true}
	s.Playlists = []*Playlist{own, other, open}
	s.Recent = []spotify.PlayHistory{
		{Track: s.Track("25-2"), PlayedAt: time.Now().Add(-time.Hour), Context: &spotify.Context{Type: "album", URI: "spotify:album:25"}},
		{Track: s.Track("lemonade-3"), PlayedAt: time.Now().Add(-2 * time.Hour)},
	}
	s.TopTracks = []spotify.Track{s.Track("lemonade-3"), s.Track("divide-4")}
	s.TopArtists = []spotify.Artist{*s.Artists["bey"], *s.Artists["ed"]}
	vol := 60
	s.Devices = []spotify.Device{{ID: "dev-mac", Name: "Studio Mac", Type: "Computer", VolumePercent: &vol, SupportsVol: true}}
}

// Track returns a track of the catalog, with its album, by ID.
func (s *Server) Track(id string) spotify.Track {
	for _, al := range s.Albums {
		for _, t := range al.Tracks.Items {
			if t.ID == id {
				simple := *al
				simple.Tracks = nil
				t.Album = &simple
				return t
			}
		}
	}
	return spotify.Track{}
}

func (s *Server) json(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func page[T any](r *http.Request, all []T) spotify.Paging[T] {
	off, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	n, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if n == 0 {
		n = 20
	}
	off = min(off, len(all))
	end := min(off+n, len(all))
	p := spotify.Paging[T]{Items: all[off:end], Total: len(all), Offset: off}
	if p.Items == nil {
		p.Items = []T{}
	}
	if end < len(all) {
		q := r.URL.Query()
		q.Set("offset", strconv.Itoa(end))
		q.Set("limit", strconv.Itoa(n))
		p.Next = "http://" + r.Host + r.URL.Path + "?" + q.Encode()
	}
	return p
}

func apiError(w http.ResponseWriter, status int, reason string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"status": status, "message": http.StatusText(status), "reason": reason}})
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	var body []byte
	if r.Body != nil {
		body = make([]byte, 0, 256)
		buf := make([]byte, 4096)
		for {
			n, err := r.Body.Read(buf)
			body = append(body, buf[:n]...)
			if err != nil {
				break
			}
		}
	}
	line := r.Method + " " + r.URL.Path
	if r.URL.RawQuery != "" {
		line += "?" + r.URL.RawQuery
	}
	if len(body) > 0 && !strings.HasPrefix(r.URL.Path, "/api/token") {
		line += " " + string(body)
	}
	s.Requests = append(s.Requests, line)
	switch {
	case r.URL.Path == "/authorize":
		q := r.URL.Query()
		if q.Get("client_id") != s.ClientID {
			http.Error(w, "INVALID_CLIENT: Invalid client", 400)
			return
		}
		code := fmt.Sprint("code-", len(s.Codes))
		s.Codes[code] = true
		http.Redirect(w, r, q.Get("redirect_uri")+"?"+url.Values{"code": {code}, "state": {q.Get("state")}}.Encode(), http.StatusFound)
		return
	case r.URL.Path == "/api/token":
		form, _ := url.ParseQuery(string(body))
		ok := form.Get("client_id") == s.ClientID
		switch form.Get("grant_type") {
		case "authorization_code":
			ok = ok && s.Codes[form.Get("code")] && form.Get("code_verifier") != ""
			delete(s.Codes, form.Get("code"))
		case "refresh_token":
			ok = ok && form.Get("refresh_token") == s.Refresh
		default:
			ok = false
		}
		if !ok {
			w.WriteHeader(400)
			s.json(w, map[string]string{"error": "invalid_grant"})
			return
		}
		n, _ := strconv.Atoi(strings.TrimPrefix(s.Refresh, "refresh-"))
		s.Refresh = fmt.Sprint("refresh-", n+1)
		s.json(w, map[string]any{"access_token": "token", "refresh_token": s.Refresh, "expires_in": 3600})
		return
	}
	if r.Header.Get("Authorization") != "Bearer token" {
		apiError(w, 401, "")
		return
	}
	if code := s.Fail[r.URL.Path]; code != 0 {
		apiError(w, code, s.FailReason)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/v1")
	q := r.URL.Query()
	var in map[string]any
	json.Unmarshal(body, &in)
	switch {
	case r.Method == "GET" && path == "/me":
		s.json(w, s.User)
	case r.Method == "GET" && path == "/me/tracks":
		s.json(w, page(r, s.Liked))
	case r.Method == "GET" && path == "/me/albums":
		var list []spotify.SavedAlbum
		for _, id := range s.Saved {
			al := *s.Albums[id]
			list = append(list, spotify.SavedAlbum{AddedAt: time.Date(2026, 1, len(list)+1, 0, 0, 0, 0, time.UTC), Album: al})
		}
		s.json(w, page(r, list))
	case r.Method == "GET" && path == "/me/following":
		var list []spotify.Artist
		for _, id := range s.Followed {
			list = append(list, *s.Artists[id])
		}
		s.json(w, map[string]any{"artists": map[string]any{"items": list, "next": nil, "cursors": map[string]any{"after": nil}}})
	case r.Method == "GET" && path == "/me/playlists":
		var list []spotify.Playlist
		for _, p := range s.Playlists {
			pl := p.Playlist
			pl.Items = &struct {
				Total int `json:"total"`
			}{len(p.Tracks)}
			list = append(list, pl)
		}
		s.json(w, page(r, list))
	case r.Method == "GET" && strings.HasPrefix(path, "/playlists/") && strings.HasSuffix(path, "/items"):
		p := s.playlist(strings.TrimSuffix(strings.TrimPrefix(path, "/playlists/"), "/items"))
		switch {
		case p == nil:
			apiError(w, 404, "")
		case p.Owner.ID != s.User.ID && !p.Collaborative && !p.Open:
			apiError(w, 403, "")
		default:
			var items []spotify.PlaylistItem
			for _, id := range p.Tracks {
				t := s.Track(id)
				items = append(items, spotify.PlaylistItem{Item: &t})
			}
			s.json(w, page(r, items))
		}
	case r.Method == "GET" && strings.HasPrefix(path, "/albums/"):
		al := s.Albums[strings.TrimPrefix(path, "/albums/")]
		if al == nil {
			apiError(w, 404, "")
			return
		}
		s.json(w, al)
	case r.Method == "GET" && strings.HasPrefix(path, "/artists/") && strings.HasSuffix(path, "/albums"):
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/artists/"), "/albums")
		if n, _ := strconv.Atoi(q.Get("limit")); n > spotify.ArtistAlbumsLimit {
			apiError(w, 400, "Invalid limit")
			return
		}
		var list []spotify.Album
		for _, al := range s.Albums {
			if al.Artists[0].ID == id {
				simple := *al
				simple.Tracks = nil
				list = append(list, simple)
			}
		}
		slices.SortFunc(list, func(a, b spotify.Album) int { return strings.Compare(b.ReleaseDate, a.ReleaseDate) })
		s.json(w, page(r, list))
	case r.Method == "GET" && strings.HasPrefix(path, "/artists/"):
		ar := s.Artists[strings.TrimPrefix(path, "/artists/")]
		if ar == nil {
			apiError(w, 404, "")
			return
		}
		s.json(w, ar)
	case r.Method == "GET" && path == "/search":
		term := strings.ToLower(q.Get("q"))
		var res spotify.Results
		var tracks []spotify.Track
		var albums []spotify.Album
		var artists []spotify.Artist
		for _, al := range s.Albums {
			if strings.Contains(strings.ToLower(al.Name+" "+al.Artists[0].Name), term) {
				simple := *al
				simple.Tracks = nil
				albums = append(albums, simple)
			}
			for _, t := range al.Tracks.Items {
				if strings.Contains(strings.ToLower(t.Name+" "+al.Artists[0].Name), term) {
					tracks = append(tracks, s.Track(t.ID))
				}
			}
		}
		for _, ar := range s.Artists {
			if strings.Contains(strings.ToLower(ar.Name), term) {
				artists = append(artists, *ar)
			}
		}
		slices.SortFunc(tracks, func(a, b spotify.Track) int { return strings.Compare(a.ID, b.ID) })
		slices.SortFunc(albums, func(a, b spotify.Album) int { return strings.Compare(a.ID, b.ID) })
		slices.SortFunc(artists, func(a, b spotify.Artist) int { return strings.Compare(a.ID, b.ID) })
		res.Tracks, res.Albums, res.Artists = page(r, tracks), page(r, albums), page(r, artists)
		s.json(w, res)
	case r.Method == "GET" && path == "/me/player/recently-played":
		s.json(w, page(r, s.Recent))
	case r.Method == "GET" && path == "/me/top/tracks":
		s.json(w, page(r, s.TopTracks))
	case r.Method == "GET" && path == "/me/top/artists":
		s.json(w, page(r, s.TopArtists))
	case path == "/me/library":
		uris := strings.Split(q.Get("uris"), ",")
		for _, u := range uris {
			s.setSaved(u, r.Method == "PUT")
		}
		w.WriteHeader(200)
	case r.Method == "GET" && path == "/me/library/contains":
		var out []bool
		for _, u := range strings.Split(q.Get("uris"), ",") {
			out = append(out, s.saved(u))
		}
		s.json(w, out)
	case r.Method == "POST" && path == "/me/playlists":
		name, _ := in["name"].(string)
		p := &Playlist{Playlist: spotify.Playlist{ID: fmt.Sprint("new", len(s.Playlists)), Name: name, Owner: s.User}}
		p.URI = "spotify:playlist:" + p.ID
		s.Playlists = append(s.Playlists, p)
		w.WriteHeader(201)
		s.json(w, p.Playlist)
	case strings.HasPrefix(path, "/playlists/") && strings.HasSuffix(path, "/items"):
		p := s.playlist(strings.TrimSuffix(strings.TrimPrefix(path, "/playlists/"), "/items"))
		if p == nil {
			apiError(w, 404, "")
			return
		}
		switch r.Method {
		case "POST":
			at := len(p.Tracks)
			if pos, ok := in["position"].(float64); ok {
				at = min(int(pos), at)
			}
			for _, u := range in["uris"].([]any) {
				p.Tracks = slices.Insert(p.Tracks, at, spotify.IDOf(u.(string)))
				at++
			}
		case "DELETE":
			for _, it := range in["items"].([]any) {
				id := spotify.IDOf(it.(map[string]any)["uri"].(string))
				p.Tracks = slices.DeleteFunc(p.Tracks, func(t string) bool { return t == id })
			}
		case "PUT":
			from, before := int(in["range_start"].(float64)), int(in["insert_before"].(float64))
			t := p.Tracks[from]
			if before > from {
				before--
			}
			p.Tracks = slices.Insert(slices.Delete(p.Tracks, from, from+1), before, t)
		}
		s.json(w, map[string]string{"snapshot_id": "2"})
	case r.Method == "PUT" && strings.HasPrefix(path, "/playlists/"):
		if p := s.playlist(strings.TrimPrefix(path, "/playlists/")); p != nil {
			p.Name, _ = in["name"].(string)
		}
		w.WriteHeader(200)
	case strings.HasPrefix(path, "/me/player"):
		s.player(w, r, path, q, in)
	default:
		apiError(w, 404, "")
	}
}

func (s *Server) playlist(id string) *Playlist {
	for _, p := range s.Playlists {
		if p.ID == id {
			return p
		}
	}
	return nil
}

func (s *Server) saved(uri string) bool {
	id := spotify.IDOf(uri)
	switch spotify.KindOf(uri) {
	case "track":
		return slices.ContainsFunc(s.Liked, func(t spotify.SavedTrack) bool { return t.Track.ID == id })
	case "album":
		return slices.Contains(s.Saved, id)
	case "artist":
		return slices.Contains(s.Followed, id)
	case "playlist":
		return s.playlist(id) != nil
	}
	return false
}

func (s *Server) setSaved(uri string, on bool) {
	id := spotify.IDOf(uri)
	if s.saved(uri) == on {
		return
	}
	switch spotify.KindOf(uri) {
	case "track":
		if on {
			s.Liked = append([]spotify.SavedTrack{{AddedAt: time.Now(), Track: s.Track(id)}}, s.Liked...)
		} else {
			s.Liked = slices.DeleteFunc(s.Liked, func(t spotify.SavedTrack) bool { return t.Track.ID == id })
		}
	case "album":
		if on {
			s.Saved = append(s.Saved, id)
		} else {
			s.Saved = slices.DeleteFunc(s.Saved, func(x string) bool { return x == id })
		}
	case "artist":
		if on {
			s.Followed = append(s.Followed, id)
		} else {
			s.Followed = slices.DeleteFunc(s.Followed, func(x string) bool { return x == id })
		}
	case "playlist":
		if !on {
			s.Playlists = slices.DeleteFunc(s.Playlists, func(p *Playlist) bool { return p.ID == id })
		}
	}
}

// player does what the player is told, as far as a test needs: what
// plays, paused or not, where, and the queue.
func (s *Server) player(w http.ResponseWriter, r *http.Request, path string, q url.Values, in map[string]any) {
	dev := q.Get("device_id")
	needDevice := func() bool {
		if s.Player == nil && dev == "" {
			apiError(w, 404, spotify.ReasonNoDevice)
			return false
		}
		return true
	}
	device := func(id string) spotify.Device {
		for _, d := range s.Devices {
			if d.ID == id {
				d.IsActive = true
				return d
			}
		}
		return spotify.Device{ID: id, Name: id, IsActive: true}
	}
	switch {
	case r.Method == "GET" && path == "/me/player/devices":
		list := slices.Clone(s.Devices)
		for i := range list {
			list[i].IsActive = s.Player != nil && s.Player.Device.ID == list[i].ID
		}
		s.json(w, map[string]any{"devices": list})
	case r.Method == "GET" && path == "/me/player":
		if s.Player == nil {
			w.WriteHeader(204)
			return
		}
		s.json(w, s.Player)
	case r.Method == "GET" && path == "/me/player/queue":
		var cur *spotify.Track
		if s.Player != nil {
			cur = s.Player.Item
		}
		s.json(w, spotify.Queue{CurrentlyPlaying: cur, Queue: s.UpNext})
	case r.Method == "PUT" && path == "/me/player/play":
		if !needDevice() {
			return
		}
		if dev == "" {
			dev = s.Player.Device.ID
		}
		if in == nil {
			s.Player.IsPlaying = true
			break
		}
		var uris []string
		if ctx, _ := in["context_uri"].(string); ctx != "" {
			if al := s.Albums[spotify.IDOf(ctx)]; al != nil {
				for _, t := range al.Tracks.Items {
					uris = append(uris, t.URI)
				}
			} else if p := s.playlist(spotify.IDOf(ctx)); p != nil {
				for _, id := range p.Tracks {
					uris = append(uris, spotify.TrackURI(id))
				}
			}
		} else {
			for _, u := range in["uris"].([]any) {
				uris = append(uris, u.(string))
			}
		}
		start := 0
		if off, ok := in["offset"].(map[string]any); ok {
			if p, ok := off["position"].(float64); ok {
				start = int(p)
			}
			if u, ok := off["uri"].(string); ok {
				start = max(0, slices.Index(uris, u))
			}
		}
		if start >= len(uris) {
			apiError(w, 400, "")
			return
		}
		pos, _ := in["position_ms"].(float64)
		t := s.Track(spotify.IDOf(uris[start]))
		s.Player = &spotify.PlaybackState{Device: device(dev), Item: &t, IsPlaying: true, ProgressMS: int(pos), RepeatState: "off", Timestamp: time.Now().UnixMilli()}
		s.UpNext = nil
		for _, u := range uris[start+1:] {
			s.UpNext = append(s.UpNext, s.Track(spotify.IDOf(u)))
		}
	case r.Method == "PUT" && path == "/me/player/pause":
		if needDevice() {
			s.Player.IsPlaying = false
		}
	case r.Method == "POST" && (path == "/me/player/next" || path == "/me/player/previous"):
		if !needDevice() {
			return
		}
		if path == "/me/player/next" && len(s.UpNext) > 0 {
			t := s.UpNext[0]
			s.UpNext = s.UpNext[1:]
			s.Player.Item, s.Player.ProgressMS = &t, 0
		} else {
			s.Player.ProgressMS = 0
		}
	case r.Method == "PUT" && path == "/me/player/seek":
		if needDevice() {
			s.Player.ProgressMS, _ = strconv.Atoi(q.Get("position_ms"))
		}
	case r.Method == "PUT" && path == "/me/player/volume":
		if needDevice() {
			v, _ := strconv.Atoi(q.Get("volume_percent"))
			s.Player.Device.VolumePercent = &v
		}
	case r.Method == "PUT" && path == "/me/player/shuffle":
		if needDevice() {
			s.Player.ShuffleState = q.Get("state") == "true"
		}
	case r.Method == "PUT" && path == "/me/player/repeat":
		if needDevice() {
			s.Player.RepeatState = q.Get("state")
		}
	case r.Method == "POST" && path == "/me/player/queue":
		if needDevice() {
			s.UpNext = append(s.UpNext, s.Track(spotify.IDOf(q.Get("uri"))))
		}
	case r.Method == "PUT" && path == "/me/player":
		ids, _ := in["device_ids"].([]any)
		if len(ids) == 1 {
			d := device(ids[0].(string))
			if s.Player == nil {
				s.Player = &spotify.PlaybackState{RepeatState: "off"}
			}
			s.Player.Device = d
			if play, _ := in["play"].(bool); play {
				s.Player.IsPlaying = true
			}
		}
	default:
		apiError(w, 404, "")
		return
	}
	if w.Header().Get("Content-Type") == "" {
		w.WriteHeader(204)
	}
}

// Has reports whether a request was received that begins with prefix.
func (s *Server) Has(prefix string) bool {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	for _, r := range s.Requests {
		if strings.HasPrefix(r, prefix) {
			return true
		}
	}
	return false
}

// Last returns the last request that begins with prefix, "" for none.
func (s *Server) Last(prefix string) string {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	for i := len(s.Requests) - 1; i >= 0; i-- {
		if strings.HasPrefix(s.Requests[i], prefix) {
			return s.Requests[i]
		}
	}
	return ""
}
