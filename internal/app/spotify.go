package app

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"aurelia/internal/jellyfin"
	"aurelia/internal/library"
	"aurelia/internal/network"
	"aurelia/internal/spotify"
)

// Aurelia signed in to Spotify in place of a server. The library is the
// user's Spotify library, read through the Web API with an app of their
// own; the sound is Spotify's, which plays on a device of Spotify
// Connect: its app on this computer or another, or a speaker. Aurelia
// tells it what to play and shows what it plays, as it does a Jellyfin
// device it plays on (remote.go).

// spotState is what is known of the user's Spotify beyond the library.
type spotState struct {
	// signing is set while the browser is out for the sign-in, and
	// cancel ends the wait.
	signing bool
	cancel  context.CancelFunc
	// services opens links: the sign-in's page, Spotify's app.
	services ui.Services

	polling  bool
	polledAt time.Time
	// trackID is the song Spotify last told of: when another plays, its
	// queue is read again.
	trackID string

	devices   []spotify.Device
	fetching  bool
	fetchedAt time.Time
	seeking   bool // looking for a device to play on
	// closed holds the playlists whose songs Spotify does not list.
	closed map[string]bool
	// shuffleAfter turns Spotify's shuffle on (1) or off (-1) once the
	// next play begins.
	shuffleAfter int
	artists      map[string]bool
	searches     map[string]*spotSearch
	searchWait   *time.Timer
	searchFor    string // the words the wait is for
}

// spotSearch is what Spotify found for a search, as the library has it.
type spotSearch struct {
	songs   []*library.Song
	albums  []*library.Album
	artists []*library.Artist
	err     string
}

// keepSpotify keeps a session whose tokens were renewed: the refresh
// token Spotify gave before is no longer good.
func (a *App) keepSpotify(s spotify.Session) {
	a.update(func() {
		for _, ac := range a.settings.Accounts {
			if cur := ac.Spotify; cur != nil && cur.UserID == s.UserID {
				*cur = s
				a.saveSettings()
			}
		}
	})
}

// signInSpotify signs in to Spotify with the client ID of the form: the
// browser shows Spotify's page, and comes back here.
func (a *App) signInSpotify() {
	f := &a.login
	st := &a.spotty
	id := strings.TrimSpace(f.clientID)
	if f.busy {
		return
	}
	if !spotify.ValidClientID(id) {
		f.err = "That is not a client ID: it is the 32 letters and digits under the app's name in Spotify's dashboard."
		return
	}
	a.settings.SpotifyClientID = id
	a.saveSettings()
	f.busy, f.err = true, ""
	st.signing = true
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	st.cancel = cancel
	services := st.services
	go func() {
		defer cancel()
		sess, err := spotify.Authorize(ctx, id, func(u string) {
			a.update(func() { services.OpenURL(u) })
		})
		a.update(func() {
			f.busy, st.signing, st.cancel = false, false, nil
			if err != nil {
				switch {
				case errors.Is(err, context.Canceled):
				case errors.Is(err, context.DeadlineExceeded):
					f.err = "Spotify did not come back. Sign in again, and agree on Spotify's page."
				default:
					f.err = network.Friendly(err)
				}
				return
			}
			a.signedInTo(Account{Spotify: sess})
		})
	}()
}

// cancelSpotifySignIn stops waiting for the browser.
func (a *App) cancelSpotifySignIn() {
	if st := &a.spotty; st.cancel != nil {
		st.cancel()
	}
}

// spotifyStart looks, once signed in, at what Spotify plays: what plays
// on another device shows here at once.
func (a *App) spotifyStart() {
	a.spotty.polledAt = time.Time{}
	a.pollSpotify()
}

// spotifyTick asks Spotify what plays, as often as it changes: every
// two seconds while something plays here, and less often otherwise, for
// what plays on a device the user turned to meanwhile.
func (a *App) spotifyTick() {
	every := 10 * time.Second
	p := a.player
	if f := p.far; f != nil {
		every = 6 * time.Second
		if !p.paused {
			every = 2 * time.Second
		}
		if f.hand && !p.paused && !p.finished {
			// The last of a run of Spotify's: what follows plays here as
			// it ends, with no wait for Spotify to tell it ended.
			st := p.state()
			if p.current() == f.last && st.Duration > 0 && st.Position >= st.Duration-300*time.Millisecond {
				a.runEnded()
				return
			}
		}
	}
	if time.Since(a.spotty.polledAt) >= every {
		a.pollSpotify()
	}
}

// runEnded goes on from a run of Spotify's songs, which ended, to what
// follows it in the queue: a song that plays here. With nothing after
// it, the queue has ended.
func (a *App) runEnded() {
	p := a.player
	f := p.far
	if !f.isSpotify() || !f.hand {
		return
	}
	if cur := p.current(); cur != nil {
		cur.Plays++
		cur.LastPlayed = time.Now().Unix()
		a.favGen++
	}
	next := p.following()
	if next >= 0 && !a.connectSong(p.queue[next]) {
		p.failures = 0
		p.playIndex(next) // and Spotify is paused
		return
	}
	if next >= 0 {
		// Repeated, onto Spotify's again.
		p.playIndex(next)
		return
	}
	a.handBack()
	p.finished, p.paused = true, true
}

// handBack takes back from Spotify the queue it played a run of, and
// pauses it: what follows plays here.
func (a *App) handBack() {
	p := a.player
	f := p.far
	if !f.isSpotify() {
		return
	}
	if sc := a.spotNow(); sc != nil && f.dev.Playing != nil && !p.paused {
		// Of a run ended here a moment early: what Spotify says of a
		// pause it had no need of matters to nobody.
		dev := f.dev.ID
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			sc.Pause(ctx, dev)
		}()
	}
	if f.volumeTimer != nil {
		f.volumeTimer.Stop()
	}
	p.far = nil
	a.spotty.trackID = ""
	p.applyVolume()
}

// spotifyFavorite saves to or takes from the user's library: a song to
// Liked Songs, an album, an artist followed.
func (a *App) spotifyFavorite(sc *spotify.Client, id string, fav *bool, on bool) {
	uri := spotify.TrackURI(id)
	if al := a.lib.Album(id); al != nil && fav == &al.Favorite {
		uri = spotify.AlbumURI(id)
	} else if ar := a.lib.Artist(id); ar != nil && fav == &ar.Favorite {
		uri = spotify.ArtistURI(id)
	}
	*fav = on
	a.favGen++
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var err error
		if on {
			err = sc.Save(ctx, []string{uri})
		} else {
			err = sc.Remove(ctx, []string{uri})
		}
		if err != nil {
			a.update(func() {
				*fav = !on
				a.favGen++
				a.toastError("Could not change your Spotify library", err)
			})
		}
	}()
}

// spotifySongs converts tracks, without episodes and files of the
// user's own computer, which Spotify cannot play elsewhere.
func spotifySongs(tracks []spotify.Track, al *spotify.Album) []library.Song {
	out := make([]library.Song, 0, len(tracks))
	for i := range tracks {
		if t := &tracks[i]; t.ID != "" && !t.IsLocal && t.Type != "episode" {
			out = append(out, library.SpotifySong(t, al))
		}
	}
	return out
}

// spotifyAlbumSongs reads an album whole from Spotify; the library takes
// it in with adopt, on the interface's goroutine.
func (a *App) spotifyAlbumSongs(id string, then func([]*library.Song)) {
	var album *spotify.Album
	a.fetch("album:"+id, func(ctx context.Context) ([]*library.Song, error) {
		sc := a.spotNow()
		if sc == nil {
			return nil, spotify.ErrUnauthorized
		}
		al, err := sc.Album(ctx, id)
		if err != nil {
			return nil, err
		}
		album = al
		songs := spotifySongs(al.Tracks.Items, al)
		out := make([]*library.Song, len(songs))
		for i := range songs {
			out[i] = &songs[i]
		}
		return out, nil
	}, func(songs []*library.Song) {
		if album != nil {
			own := make([]library.Song, len(songs))
			for i, s := range songs {
				own[i] = *s
			}
			info := library.SpotifyAlbum(album)
			if cur := a.lib.Album(id); cur != nil {
				info.Favorite, info.Added = cur.Favorite, cur.Added
			}
			list := a.lib.AddAlbum(info, own)
			album = nil
			a.pages.fetched["album:"+id] = list
			a.favGen++
			songs = list
		}
		if then != nil {
			then(songs)
		}
	})
}

// spotifyPlaylistSongs reads the songs of a playlist of the user's.
// Spotify does not tell those of others' playlists, which only play
// whole (playContext).
func (a *App) spotifyPlaylistSongs(id string, then func([]*library.Song)) {
	adopted, refused := false, false
	a.fetch("playlist:"+id, func(ctx context.Context) ([]*library.Song, error) {
		sc := a.spotNow()
		if sc == nil {
			return nil, spotify.ErrUnauthorized
		}
		items, err := sc.PlaylistItems(ctx, id)
		var se *spotify.Error
		if errors.As(err, &se) && se.Status == http.StatusForbidden {
			// Spotify lists the songs of the user's own playlists, and of
			// some others': this one it plays only whole.
			refused = true
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		var out []*library.Song
		for i := range items {
			if t := items[i].Song(); t != nil && !t.IsLocal {
				s := library.SpotifySong(t, nil)
				s.Entry = spotEntry(t.URI, i)
				out = append(out, &s)
			}
		}
		return out, nil
	}, func(songs []*library.Song) {
		if refused {
			if a.spotty.closed == nil {
				a.spotty.closed = map[string]bool{}
			}
			a.spotty.closed[id] = true
		}
		if !adopted {
			// The songs the library lacks come to be known, so that they
			// show as they play. The page shows the library's own.
			adopted = true
			for _, s := range songs {
				cp := *s
				cp.Entry = ""
				a.lib.AddSongs([]library.Song{cp})
			}
		}
		if then != nil {
			then(songs)
		}
	})
}

// spotifyArtist reads an artist from Spotify once a session, with their
// albums and singles, for their page.
func (a *App) spotifyArtist(id string) {
	st := &a.spotty
	sc := a.spotNow()
	if sc == nil || st.artists[id] {
		return
	}
	if st.artists == nil {
		st.artists = map[string]bool{}
	}
	st.artists[id] = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		ar, err := sc.Artist(ctx, id)
		if err != nil {
			a.update(func() { delete(st.artists, id) })
			return
		}
		albums, _ := sc.ArtistAlbums(ctx, id, 50)
		a.update(func() {
			a.lib.AddArtists([]library.Artist{library.SpotifyArtist(ar)})
			list := make([]library.Album, 0, len(albums))
			for i := range albums {
				list = append(list, library.SpotifyAlbum(&albums[i]))
			}
			a.lib.AddPartialAlbums(list)
			a.favGen++
		})
	}()
}

// openSpotifyArtist goes to an artist's page, which reads them from
// Spotify when the library does not know them.
func (a *App) openSpotifyArtist(ar *spotify.Artist) {
	a.lib.AddArtists([]library.Artist{library.SpotifyArtist(ar)})
	a.goTo("/artist/" + ar.ID)
}

// spotifySearch returns what Spotify finds for a search beyond the
// library, nil until it has answered. It asks once the words rest for a
// moment: not at every key.
func (a *App) spotifySearch(q string) *spotSearch {
	st := &a.spotty
	sc := a.spotNow()
	q = strings.TrimSpace(q)
	if sc == nil || q == "" {
		return nil
	}
	if st.searches == nil {
		st.searches = map[string]*spotSearch{}
	}
	if r, ok := st.searches[q]; ok {
		return r
	}
	if st.searchFor == q && st.searchWait != nil {
		return nil // waiting for the words to rest
	}
	if st.searchWait != nil {
		st.searchWait.Stop()
	}
	st.searchFor = q
	st.searchWait = time.AfterFunc(350*time.Millisecond, func() {
		a.update(func() {
			if st.searchFor == q {
				st.searchWait, st.searchFor = nil, ""
			}
			if strings.TrimSpace(a.search.query) != q {
				return
			}
			if _, ok := st.searches[q]; ok {
				return
			}
			st.searches[q] = nil // asked
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				r, err := sc.Search(ctx, q, 0)
				a.update(func() {
					if len(st.searches) > 30 {
						clear(st.searches) // the last few are worth keeping
					}
					res := &spotSearch{}
					if err != nil {
						res.err = network.Friendly(err)
						st.searches[q] = res
						return
					}
					var artists []library.Artist
					for i := range r.Artists.Items {
						artists = append(artists, library.SpotifyArtist(&r.Artists.Items[i]))
					}
					a.lib.AddArtists(artists)
					for _, ar := range artists {
						res.artists = append(res.artists, a.lib.Artist(ar.ID))
					}
					var albums []library.Album
					for i := range r.Albums.Items {
						albums = append(albums, library.SpotifyAlbum(&r.Albums.Items[i]))
						for j := range r.Albums.Items[i].Artists {
							artists = append(artists, library.SpotifyArtist(&r.Albums.Items[i].Artists[j]))
						}
					}
					var songs []library.Song
					for i := range r.Tracks.Items {
						t := &r.Tracks.Items[i]
						if t.Album != nil {
							albums = append(albums, library.SpotifyAlbum(t.Album))
						}
						for j := range t.Artists {
							artists = append(artists, library.SpotifyArtist(&t.Artists[j]))
						}
					}
					songs = spotifySongs(r.Tracks.Items, nil)
					a.lib.AddArtists(artists)
					a.lib.AddPartialAlbums(albums)
					for i := range r.Albums.Items {
						if al := a.lib.Album(r.Albums.Items[i].ID); al != nil {
							res.albums = append(res.albums, al)
						}
					}
					res.songs = a.lib.AddSongs(songs)
					st.searches[q] = res
				})
			}()
		})
	})
	return nil
}

// Playing, through Spotify Connect.

// spotDevice is a device of Spotify's as the player knows devices.
func spotDevice(d spotify.Device) jellyfin.Device {
	return jellyfin.Device{ID: d.ID, DeviceID: d.ID, Name: d.Name, Client: "Spotify"}
}

// isSpotifyFar reports whether the device that plays is Spotify's.
func (f *far) isSpotify() bool { return f != nil && f.spot }

// spotifySend sends Spotify's player an order off the interface's
// goroutine, and asks after what came of it.
func (a *App) spotifySend(what string, fn func(ctx context.Context, sc *spotify.Client, device string) error) {
	sc := a.spotNow()
	f := a.player.far
	if sc == nil || f == nil {
		return
	}
	f.quiet = time.Now().Add(spotifyQuiet)
	dev := f.dev.ID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := fn(ctx, sc, dev)
		cancel()
		if err != nil {
			a.update(func() {
				if spotify.IsReason(err, spotify.ReasonNoDevice) || isStatus(err, 404) {
					// The device went: the next play looks for one.
					if a.player.far == f {
						a.player.far = nil
						a.player.paused = true
					}
					a.toastError("Could not "+what, errors.New(f.dev.Name+" is no longer playing Spotify. Open Spotify there, or choose another device."))
					return
				}
				a.toastError("Could not "+what+" on "+f.dev.Name, err)
			})
			return
		}
		time.Sleep(spotifyQuiet + spotifyQuiet/4) // asked once it is believed
		a.update(func() {
			a.spotty.trackID = "" // the queue may have changed
			a.pollSpotify()
		})
	}()
}

// spotifyQuiet is how long what Spotify tells is not believed after an
// order: it takes a moment to hear of it.
var spotifyQuiet = 1000 * time.Millisecond

func isStatus(err error, status int) bool {
	var e *spotify.Error
	return errors.As(err, &e) && e.Status == status
}

// pollSpotify asks Spotify what plays, and where, unless it is being
// asked; and the queue too, when the song changed.
func (a *App) pollSpotify() {
	st := &a.spotty
	sc := a.spotNow()
	if sc == nil || st.polling {
		return
	}
	st.polling = true
	known := st.trackID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		state, err := sc.State(ctx)
		var queue *spotify.Queue
		if err == nil && state != nil && state.Item != nil && state.Item.ID != known {
			queue, _ = sc.Queue(ctx)
		}
		a.update(func() {
			st.polling, st.polledAt = false, time.Now()
			if a.spotNow() != sc {
				return // signed out meanwhile
			}
			if f := a.player.far; f != nil {
				f.polledAt = st.polledAt
			}
			switch {
			case errors.Is(err, spotify.ErrUnauthorized):
				for _, ac := range a.accounts() {
					if ac.sp == sc {
						a.signedOut(ac)
					}
				}
			case err != nil:
				return // the next time may answer
			default:
				a.mirrorSpotify(state, queue)
			}
		})
	}()
}

// mirrorSpotify makes the player show what Spotify plays.
func (a *App) mirrorSpotify(state *spotify.PlaybackState, queue *spotify.Queue) {
	p := a.player
	st := &a.spotty
	f := p.far
	if state == nil || state.Item == nil || state.Item.ID == "" {
		if f.isSpotify() && f.hand && time.Now().After(f.quiet) && !p.paused && !p.finished && p.current() == f.last {
			f.dev.Playing = nil // Spotify ended the run before it was seen to
			a.runEnded()
			return
		}
		// Nothing plays: the queue waits, where it was.
		if f != nil && time.Now().After(f.quiet) && f.dev.Playing != nil {
			f.dev.Playing, f.queueKey = nil, ""
			f.position, f.at = p.state().Position, time.Now()
			p.paused = true
		}
		return
	}
	if f == nil {
		if a.jam.in() {
			return // the Jam is what plays here
		}
		if cur := p.current(); cur != nil && !a.connectSong(cur) {
			return // a server's queue is here, which Spotify does not take
		}
		// Spotify plays elsewhere, begun there: it shows here.
		f = &far{dev: spotDevice(state.Device), spot: true, volume: -1, at: time.Now()}
		p.far = f
		p.cold = false
	}
	if state.Device.ID != "" && state.Device.ID != f.dev.ID {
		f.dev = spotDevice(state.Device) // moved, in Spotify's app
	}
	if time.Now().Before(f.quiet) {
		return // it has yet to hear of what it was just told
	}
	if v := state.Device.VolumePercent; v != nil && f.volumeTimer == nil && !f.muted {
		f.volume = *v
	}
	if f.hand && a.mirrorRun(state) {
		return
	}
	a.settings.Shuffle = state.ShuffleState
	switch state.RepeatState {
	case "track":
		a.settings.Repeat = repeatOne
	case "context":
		a.settings.Repeat = repeatAll
	default:
		a.settings.Repeat = repeatOff
	}
	song := a.lib.AddSongs(spotifySongs([]spotify.Track{*state.Item}, nil))
	if len(song) == 0 {
		return // an episode: not shown
	}
	cur := song[0]
	f.dev.Playing = &jellyfin.DevicePlaying{}
	f.queueKey = "spotify"
	switch {
	case queue != nil:
		// Spotify's own queue, which its shuffle has ordered.
		list := []*library.Song{cur}
		list = append(list, a.lib.AddSongs(spotifySongs(queue.Queue, nil))...)
		p.queue, p.unshuffled, p.index = list, slices.Clone(list), 0
		st.trackID = state.Item.ID
	case p.current() != cur:
		if i := slices.Index(p.queue, cur); i >= 0 {
			p.index = i
		} else {
			p.queue, p.unshuffled, p.index = []*library.Song{cur}, []*library.Song{cur}, 0
			st.trackID = "" // the queue is read the next time
		}
	}
	p.finished = false
	p.paused = !state.IsPlaying
	f.position, f.at = time.Duration(state.ProgressMS)*time.Millisecond, time.Now()
}

// mirrorRun makes the player show what Spotify plays of a run of a queue
// that has others' songs too, and reports whether it was of the run.
// Spotify playing something else, begun in its own app, ends the run:
// Spotify's queue is then shown, as when it is all there is.
func (a *App) mirrorRun(state *spotify.PlaybackState) bool {
	p := a.player
	f := p.far
	lo, hi := p.spotRun(max(0, p.index))
	at := -1
	for i := lo; i < hi && i < len(p.queue); i++ {
		if p.queue[i].ID == state.Item.ID {
			at = i
			break
		}
	}
	if at < 0 {
		f.hand = false
		return false
	}
	pos := time.Duration(state.ProgressMS) * time.Millisecond
	if !state.IsPlaying && !p.paused && p.queue[at] == f.last && (pos == 0 || pos >= p.queue[at].Duration()-3*time.Second) {
		f.dev.Playing = nil // the last of the run, at its end
		a.runEnded()
		return true
	}
	if at != p.index {
		p.countPlay()
		p.goTo(at)
		a.saveQueue()
	}
	f.dev.Playing = &jellyfin.DevicePlaying{}
	f.queueKey = "spotify"
	p.finished = false
	p.paused = !state.IsPlaying
	f.position, f.at = pos, time.Now()
	return true
}

// spotifyDevice finds a device to play on and plays there, then: the one
// active, else Spotify's app on this computer, else another. With none,
// Spotify's app is opened here and looked for a little while.
func (a *App) spotifyDevice(then func()) {
	p := a.player
	st := &a.spotty
	sc := a.spotNow()
	if p.far != nil {
		then()
		return
	}
	if sc == nil || st.seeking {
		return
	}
	st.seeking = true
	services := st.services
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		opened := false
		for {
			devices, err := sc.Devices(ctx)
			if err == nil {
				if d, ok := chooseDevice(devices, deviceName()); ok {
					a.update(func() {
						st.seeking = false
						st.devices, st.fetchedAt = devices, time.Now()
						if a.spotNow() != sc {
							return
						}
						if p.far == nil {
							p.far = &far{dev: spotDevice(d), spot: true, volume: -1, at: time.Now()}
							if d.VolumePercent != nil {
								p.far.volume = *d.VolumePercent
							}
							p.cold = false
						}
						then()
					})
					return
				}
			}
			if err != nil && !unreachable(err) {
				a.update(func() {
					st.seeking = false
					a.toastError("Could not reach Spotify", err)
				})
				return
			}
			if !opened {
				// Spotify's app, where it is installed, makes a device of
				// this computer once it is open.
				opened = true
				a.update(func() {
					a.toast("Opening Spotify: Aurelia plays through it")
					services.OpenURL("spotify:")
				})
			}
			select {
			case <-ctx.Done():
				a.update(func() {
					st.seeking = false
					a.toastError("No Spotify to play on", errors.New("Open Spotify on this computer, a phone or a speaker, signed in as you: Aurelia plays through it."))
				})
				return
			case <-time.After(2 * time.Second):
			}
		}
	}()
}

// chooseDevice picks where to play: the device active, else this
// computer's Spotify, else a computer, else any that takes orders.
func chooseDevice(devices []spotify.Device, host string) (spotify.Device, bool) {
	var usable []spotify.Device
	for _, d := range devices {
		if d.ID != "" && !d.IsRestricted {
			usable = append(usable, d)
		}
	}
	host = strings.ToLower(strings.TrimSuffix(host, ".local"))
	for _, pick := range []func(spotify.Device) bool{
		func(d spotify.Device) bool { return d.IsActive },
		func(d spotify.Device) bool {
			return d.Type == "Computer" && host != "" && strings.Contains(strings.ToLower(strings.ReplaceAll(d.Name, " ", "-")), strings.ReplaceAll(host, " ", "-"))
		},
		func(d spotify.Device) bool { return d.Type == "Computer" },
		func(spotify.Device) bool { return true },
	} {
		for _, d := range usable {
			if pick(d) {
				return d, true
			}
		}
	}
	return spotify.Device{}, false
}

// spotifyPlay has Spotify play the queue from the song playing, at a
// place in it: the songs around it, as many as an order takes.
func (p *player) spotifyPlay(at time.Duration) {
	f := p.far
	if f == nil || p.index < 0 || p.index >= len(p.queue) {
		return
	}
	from, to := max(0, p.index-20), min(len(p.queue), p.index+180)
	if !f.hand && p.mixed() {
		f.hand = true
	}
	if f.hand {
		// Of a queue that has others' songs too: the run of Spotify's
		// about the song, which Aurelia goes on from.
		lo, hi := p.spotRun(p.index)
		from, to = max(lo, from), min(hi, to)
		f.last = p.queue[to-1]
	}
	uris := make([]string, 0, to-from)
	offset := 0
	for i, s := range p.queue[from:to] {
		if from+i == p.index {
			offset = len(uris)
		}
		uris = append(uris, spotify.TrackURI(s.ID))
	}
	p.paused, p.finished = false, false
	f.position, f.at = at, time.Now()
	f.dev.Playing, f.queueKey = &jellyfin.DevicePlaying{}, "spotify"
	p.app.spotty.trackID = p.queue[p.index].ID // the queue is this one
	shuffle := p.app.spotty.shuffleAfter
	p.app.spotty.shuffleAfter = 0
	p.app.spotifySend("play", func(ctx context.Context, sc *spotify.Client, dev string) error {
		if err := sc.PlayOn(ctx, dev, spotify.Play{URIs: uris, Offset: offset, Position: at}); err != nil {
			return err
		}
		if shuffle != 0 {
			return sc.SetShuffle(ctx, dev, shuffle > 0)
		}
		return nil
	})
}

// playContext has Spotify play a playlist whole, as one whose songs it
// does not tell: from its start, or shuffled.
func (a *App) playContext(uri string, shuffled bool) {
	if a.jam.in() {
		a.toast("Spotify does not tell this playlist's songs, so it can't play in a Jam")
		return
	}
	a.spotifyDevice(func() {
		p := a.player
		f := p.far
		if p.track != nil {
			// What played here stops.
			p.reportStop()
			if p.engine != nil {
				p.engine.Stop()
			}
			p.track, p.next, p.nextIndex = nil, nil, -1
		}
		p.paused, p.finished = false, false
		f.position, f.at = 0, time.Now()
		f.dev.Playing, f.queueKey = &jellyfin.DevicePlaying{}, "spotify"
		a.spotty.trackID = ""
		a.spotifySend("play", func(ctx context.Context, sc *spotify.Client, dev string) error {
			if err := sc.PlayOn(ctx, dev, spotify.Play{ContextURI: uri}); err != nil {
				return err
			}
			if shuffled {
				return sc.SetShuffle(ctx, dev, true)
			}
			return nil
		})
	})
}

// spotifyPlaystate sends Spotify's player a command of playing.
func (a *App) spotifyPlaystate(command string, at time.Duration) {
	what := map[string]string{"Pause": "pause", "Unpause": "play", "NextTrack": "skip", "PreviousTrack": "go back", "Seek": "seek"}[command]
	a.spotifySend(what, func(ctx context.Context, sc *spotify.Client, dev string) error {
		switch command {
		case "Pause":
			return sc.Pause(ctx, dev)
		case "Unpause":
			return sc.Resume(ctx, dev)
		case "NextTrack":
			return sc.Next(ctx, dev)
		case "PreviousTrack":
			return sc.Previous(ctx, dev)
		case "Seek":
			return sc.Seek(ctx, dev, at)
		}
		return nil
	})
}

// spotifyAdd puts songs in Spotify's queue, one order each: they play
// after the song playing, before the rest.
func (a *App) spotifyAdd(songs []*library.Song) {
	uris := make([]string, 0, len(songs))
	for _, s := range songs[:min(len(songs), 50)] {
		uris = append(uris, spotify.TrackURI(s.ID))
	}
	a.spotifySend("add to the queue", func(ctx context.Context, sc *spotify.Client, dev string) error {
		for _, u := range uris {
			if err := sc.AddToQueue(ctx, dev, u); err != nil {
				return err
			}
		}
		return nil
	})
}

// refreshSpotifyDevices asks Spotify where it can play, unless it just
// did.
func (a *App) refreshSpotifyDevices() {
	st := &a.spotty
	sc := a.spotNow()
	if sc == nil || st.fetching || time.Since(st.fetchedAt) < 2*time.Second {
		return
	}
	st.fetching = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		devices, err := sc.Devices(ctx)
		a.update(func() {
			st.fetching, st.fetchedAt = false, time.Now()
			if err == nil {
				st.devices = devices
			}
		})
	}()
}

// spotifyPlayOn moves what plays to a device of Spotify's, or makes it
// the one to play on next.
func (a *App) spotifyPlayOn(d spotify.Device) {
	p := a.player
	f := p.far
	if f != nil && f.dev.ID == d.ID {
		return
	}
	playing := f != nil && f.dev.Playing != nil
	resume := p.playing()
	st := p.state()
	here := f == nil && resume && p.track != nil
	if f == nil {
		if p.track != nil {
			// What plays here goes on there.
			p.reportStop()
			if p.engine != nil {
				p.engine.Stop()
			}
			p.track, p.next, p.nextIndex = nil, nil, -1
		}
		f = &far{spot: true, volume: -1, at: time.Now()}
		p.far = f
		p.cold = false
		if p.current() != nil {
			p.paused = true
		}
	}
	f.dev = spotDevice(d)
	if d.VolumePercent != nil {
		f.volume = *d.VolumePercent
	}
	if playing {
		a.spotifySend("move the music", func(ctx context.Context, sc *spotify.Client, dev string) error {
			return sc.Transfer(ctx, dev, resume)
		})
	} else if cur := p.current(); here && cur != nil && a.spotifySong(cur) {
		p.farPlay(st.Position)
	} else {
		f.position = st.Position
	}
	a.toast("Playing on " + d.Name)
}

// spotifyDeviceMenu lists the devices of Spotify's in the menu of the
// player's bar.
func (a *App) spotifyDeviceMenu(m *ui.Menu) {
	f := a.player.far
	a.refreshSpotifyDevices()
	if a.playsSpotify() {
		// Aurelia plays Spotify's songs too.
		if m.Item("This Computer").Checked(f == nil).Chosen() && f != nil {
			a.spotifyToHere()
		}
		m.Separator()
	}
	shown := 0
	for _, d := range a.spotty.devices {
		if d.ID == "" || d.IsRestricted || d.Name == soloistName() && a.playsSpotify() {
			continue // or this computer, by its other name
		}
		shown++
		if m.Item(d.Name).Checked(f != nil && f.dev.ID == d.ID).Chosen() {
			a.spotifyPlayOn(d)
		}
	}
	if shown == 0 {
		m.Item("No Spotify devices").Disabled(true)
		m.Item("Open Spotify on this computer, a phone or a speaker").Disabled(true)
	}
	m.Separator()
	if m.Item("Open Spotify").Chosen() {
		a.spotty.services.OpenURL("spotify:")
	}
}
