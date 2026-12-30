package app

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	"aurelia/internal/audio"
	"aurelia/internal/library"
	"aurelia/internal/network"
	"aurelia/internal/spotplay"
)

// Aurelia playing Spotify's songs itself, when the user asks it to in
// Settings: it signs in to Spotify as a player of its own
// (internal/spotplay), and Spotify's songs play through the engine as
// every other song does, with the equalizer, crossfade, normalizing and
// the output device. Otherwise Spotify plays them, on a device of its
// own, which Aurelia controls (spotify.go).

// spotHere is the connection that plays Spotify's songs here.
type spotHere struct {
	player     atomic.Pointer[spotplay.Player]
	connecting atomic.Bool
	// signing is set while the browser is out for the sign-in, and
	// cancel ends the wait. On the UI goroutine.
	signing bool
	cancel  context.CancelFunc
	err     string
	// failedAt is when connecting last failed, for a song to wait a while
	// before it tries again.
	failedAt atomic.Int64
}

// connectSong reports whether a song is one Spotify plays on a device of
// its own, rather than the engine: one of Spotify's, unless Aurelia plays
// those itself, and is not playing on one of Spotify's devices already.
func (a *App) connectSong(s *library.Song) bool {
	return a.spotifySong(s) && (!a.settings.SpotifyHere || a.player.far.isSpotify())
}

// allConnect reports whether songs are all ones Spotify plays, which it
// then plays as a queue of its own.
func (a *App) allConnect(songs []*library.Song) bool {
	for _, s := range songs {
		if !a.connectSong(s) {
			return false
		}
	}
	return len(songs) > 0
}

// askSpotHere asks before turning on playing Spotify here, which is
// against Spotify's terms.
func (a *App) askSpotHere() {
	a.ask(promptState{
		title: "Play Spotify in Aurelia?",
		text: "Aurelia will play Spotify's songs itself, as Spotify's own apps do. Spotify's terms don't allow apps other than its own to do this, " +
			"and Spotify could suspend or close an account that does. You sign in to Spotify once more, in the browser.",
		confirm: "Turn On", danger: true,
		run: func(string) { a.setSpotHere(true) },
	})
}

// setSpotHere turns playing Spotify here on or off.
func (a *App) setSpotHere(on bool) {
	h := &a.here
	if a.settings.SpotifyHere == on {
		return
	}
	a.settings.SpotifyHere = on
	a.saveSettings()
	p := a.player
	if !on {
		if h.cancel != nil {
			h.cancel()
		}
		if cur := p.current(); cur != nil && p.far == nil && a.spotifySong(cur) {
			p.stop()
		}
		if sp := h.player.Swap(nil); sp != nil {
			sp.Close()
		}
		h.err = ""
		return
	}
	if cr := a.settings.SpotifyPlayer; cr.Valid() {
		a.spotHereConnect()
	} else {
		a.spotHereSignIn()
	}
}

// spotHereConnect connects with the credentials of the last sign-in.
func (a *App) spotHereConnect() {
	h := &a.here
	cr := a.settings.SpotifyPlayer
	if !a.settings.SpotifyHere || !cr.Valid() || h.player.Load() != nil || h.signing || !h.connecting.CompareAndSwap(false, true) {
		return
	}
	h.err = ""
	creds := *cr
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		sp, err := spotplay.Connect(ctx, creds)
		a.update(func() { a.spotHereConnected(sp, err) })
	}()
}

// spotHereSignIn signs in to Spotify as a player, in the browser.
func (a *App) spotHereSignIn() {
	h := &a.here
	if h.signing {
		return
	}
	h.signing, h.err = true, ""
	h.connecting.Store(true)
	device := spotplay.NewDeviceID()
	if cr := a.settings.SpotifyPlayer; cr.Valid() {
		device = cr.DeviceID
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	h.cancel = cancel
	services := a.spotty.services
	go func() {
		defer cancel()
		sp, err := spotplay.SignIn(ctx, device, func(u string) {
			a.update(func() { services.OpenURL(u) })
		})
		a.update(func() {
			h.signing, h.cancel = false, nil
			a.spotHereConnected(sp, err)
		})
	}()
}

// spotHereConnected takes what connecting came to.
func (a *App) spotHereConnected(sp *spotplay.Player, err error) {
	h := &a.here
	h.connecting.Store(false)
	if err != nil {
		h.failedAt.Store(time.Now().UnixNano())
		switch {
		case errors.Is(err, context.Canceled):
		case errors.Is(err, context.DeadlineExceeded) && h.signing:
			h.err = "Spotify did not come back. Sign in again, and agree on Spotify's page."
		case errors.Is(err, spotplay.ErrSignIn):
			a.settings.SpotifyPlayer = nil
			a.saveSettings()
			h.err = "Spotify asks to be signed in to again."
		case errors.Is(err, spotplay.ErrDenied):
			h.err = "The sign-in was not allowed on Spotify's page."
		default:
			h.err = network.Friendly(err)
		}
		return
	}
	if !a.settings.SpotifyHere || !a.hasSpotify() {
		sp.Close() // turned off meanwhile
		return
	}
	h.failedAt.Store(0)
	cr := sp.Credentials()
	a.settings.SpotifyPlayer = &cr
	a.saveSettings()
	if old := h.player.Swap(sp); old != nil {
		old.Close()
	}
}

// spotHereStop disconnects, as Spotify is signed out of, and forgets the
// sign-in.
func (a *App) spotHereStop() {
	h := &a.here
	if h.cancel != nil {
		h.cancel()
	}
	if sp := h.player.Swap(nil); sp != nil {
		sp.Close()
	}
	a.settings.SpotifyHere, a.settings.SpotifyPlayer = false, nil
	h.err = ""
}

// spotPlayer waits, from any goroutine, for the connection that plays
// Spotify's songs, connecting if need be.
func (a *App) spotPlayer(wait time.Duration) *spotplay.Player {
	h := &a.here
	deadline := time.Now().Add(wait)
	for {
		if sp := h.player.Load(); sp != nil && !sp.Closed() {
			return sp
		} else if sp != nil {
			h.player.CompareAndSwap(sp, nil) // gone for good: again
		}
		if !h.connecting.Load() && time.Since(time.Unix(0, h.failedAt.Load())) > 10*time.Second {
			a.update(a.spotHereConnect)
		}
		if time.Now().After(deadline) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
}

var errSpotHere = errors.New("Aurelia is not connected to Spotify: see Play Spotify in Aurelia, in Settings")

// spotTrack is a song of Spotify's that the engine plays: its file is
// downloaded to the cache as it was given, and decrypted as it is read.
// Where the file is, and its key, are asked for at once, on another
// goroutine: the engine opens tracks on the one that feeds the sound,
// which must not wait on Spotify while a song before plays out.
func (p *player) spotTrack(s *library.Song) *audio.Track {
	app := p.app
	h := &app.here
	t := &audio.Track{ID: s.ID, Duration: s.Duration(), Groove: app.grooveOf(s)}
	can := app.settings.SpotifyHere && (h.player.Load() != nil || h.connecting.Load() || app.settings.SpotifyPlayer.Valid())
	type found struct {
		sp  *spotplay.Player
		st  *spotplay.Stream
		err error
	}
	ready := make(chan found, 1)
	go func() {
		if !can {
			ready <- found{err: errSpotHere}
			return
		}
		sp := app.spotPlayer(20 * time.Second)
		if sp == nil {
			ready <- found{err: errSpotHere}
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		st, err := sp.Song(ctx, s.ID)
		ready <- found{sp, st, err}
	}()
	var got *found
	t.Open = func() (*audio.File, error) {
		if got == nil {
			r := <-ready
			got = &r
		}
		if got.err != nil {
			return nil, got.err
		}
		sp, st := got.sp, got.st
		// Spotify measures loudness as Jellyfin does, for the same level.
		t.GainDB = spotplay.GainDB(st.LoudnessDB, jellyfinLUFS)
		xor, err := spotplay.Decrypt(st.Key)
		if err != nil {
			return nil, err
		}
		f, err := p.cache.Open("spotify-"+st.FileID, func(ctx context.Context) (*http.Request, error) {
			urls, err := sp.URLs(ctx, st.FileID)
			if err != nil {
				return nil, err
			}
			return http.NewRequestWithContext(ctx, "GET", urls[0], nil)
		})
		if err != nil {
			return nil, err
		}
		f.Decrypt(xor)
		return f, nil
	}
	return t
}

// jellyfinLUFS is the loudness Jellyfin's gains bring songs to.
const jellyfinLUFS = -18

// spotHereCard is the setting of playing Spotify here, in Settings.
func (a *App) spotHereCard(c *ui.Context) {
	p := a.pal
	h := &a.here
	a.card(c, func() {
		a.setting(c, "Play Spotify in Aurelia", "Aurelia plays Spotify's songs itself, so the equalizer, normalizing, crossfade and the output device work for them too. "+
			"Spotify's terms don't allow this, and Spotify could suspend or close the account. Otherwise Spotify plays them, in its app or on a speaker, and Aurelia controls it.", func() {
			on := a.settings.SpotifyHere
			if ui.Switch(c.Key("spothere"), &on).Label("Play Spotify in Aurelia").Changed() {
				if on {
					a.askSpotHere()
				} else {
					a.setSpotHere(false)
				}
			}
		})
		if !a.settings.SpotifyHere {
			return
		}
		dot, status := p.muted, "Not connected"
		sp := h.player.Load()
		switch {
		case h.signing:
			dot, status = p.accent, "Waiting for you to agree on Spotify's page, in the browser"
		case h.connecting.Load():
			dot, status = p.accent, "Connecting to Spotify"
		case sp != nil:
			dot, status = p.success, "Playing here as "+sp.Username()
			if s := a.spotifySession(); s != nil && s.UserID != "" && s.UserID != sp.Username() {
				dot, status = p.warning, "Playing here as "+sp.Username()+", which is not the Spotify account signed in to"
			}
		case h.err != "":
			dot, status = p.warning, h.err
		}
		ui.Row(c).Padding(4, 16, 12, 16).Gap(8).Children(func() {
			ui.Box(c).Size(7, 7).Radius(4).Background(dot).Shrink(0)
			ui.Text(c, status).FontSize(12).TextColor(p.muted).Grow(1)
			switch {
			case h.signing:
				if a.pillButton(c.Key("spothere-cancel"), "x", "Cancel", false).Clicked() && h.cancel != nil {
					h.cancel()
				}
			case sp == nil && !h.connecting.Load():
				if a.pillButton(c.Key("spothere-signin"), "external-link", "Sign In", false).Clicked() {
					a.spotHereSignIn()
				}
			}
		})
	})
}

// spotifyToHere takes back what one of Spotify's devices plays, to play
// it here from where it was.
func (a *App) spotifyToHere() {
	p := a.player
	if !p.far.isSpotify() {
		return
	}
	st := p.state()
	playing := p.playing()
	a.handBack()
	if p.current() == nil {
		return
	}
	p.cold, p.paused, p.finished, p.resumeAt = true, true, false, st.Position
	if playing {
		p.toggle()
	}
	a.saveQueue()
}
