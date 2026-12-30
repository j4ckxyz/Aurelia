package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	"aurelia/assets"
	"aurelia/internal/audio"
	"aurelia/internal/library"
	"aurelia/internal/network"
	"aurelia/internal/soloist"
	"aurelia/internal/spotplay"
)

// Aurelia playing Spotify's songs itself, when the user asks it to in
// Settings, among those of servers and in Jams: Spotify's own player,
// Soloist, makes their sound, and follows Aurelia's (soloist.go). Otherwise
// Spotify plays them on a device of its own, which Aurelia controls
// (spotify.go).
//
// Before Soloist there was, Aurelia signed in to Spotify as a player of
// its own (internal/spotplay), and those who did still play that way,
// through the engine, for as long as Spotify lets them: it is ending it.

// spotHere is the connection that plays Spotify's songs here.
type spotHere struct {
	player     atomic.Pointer[spotplay.Player]
	connecting atomic.Bool
	err        string // on the UI goroutine
	// failedAt is when connecting last failed, for a song to wait a while
	// before it tries again.
	failedAt atomic.Int64
	// standIn opens songs in place of Spotify, in tests.
	standIn func(id string) (*audio.File, error)
	// refused is set once Spotify gave this account no song's key: it is
	// not asked again until the app is started anew.
	refused bool
}

// connectSong reports whether a song is one Spotify plays on a device of
// its own, rather than the engine: one of Spotify's, unless Aurelia plays
// those itself, and is not playing on one of Spotify's devices already.
func (a *App) connectSong(s *library.Song) bool {
	return a.spotifySong(s) && (!a.playsSpotify() || a.player.far.isSpotify())
}

// playsSpotify reports whether Aurelia plays Spotify's songs itself: it is
// signed in to Spotify, was asked to play here, and has what that takes.
func (a *App) playsSpotify() bool {
	return a.settings.SpotifyHere && a.hasSpotify() && (a.here.standIn != nil || a.soloistReady() || a.spotplays())
}

// spotplays reports whether songs of Spotify's play as they did before
// Soloist.
func (a *App) spotplays() bool {
	h := &a.here
	return !h.refused && (h.player.Load() != nil || a.settings.SpotifyPlayer.Valid())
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
		switch cur := p.current(); {
		case a.jamGuest(): // it is silent for them from the next moment
		case a.jam.host != nil:
			a.jamDropSpotify()
		case cur != nil && p.far == nil && a.spotifySong(cur):
			p.stop()
		}
		a.stopSoloist()
		if sp := h.player.Swap(nil); sp != nil {
			sp.Close()
		}
		h.err = ""
		return
	}
	switch {
	case a.settings.SoloistKey && !a.settings.SoloistPaired:
		a.startSoloist() // for it to be chosen in Spotify's app
	case !a.soloistReady():
		a.spotHereConnect()
	}
}

// spotHereConnect connects with the credentials of the last sign-in.
func (a *App) spotHereConnect() {
	h := &a.here
	cr := a.settings.SpotifyPlayer
	if !a.settings.SpotifyHere || !cr.Valid() || h.player.Load() != nil || a.soloistReady() || h.refused || !h.connecting.CompareAndSwap(false, true) {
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

// spotHereConnected takes what connecting came to.
func (a *App) spotHereConnected(sp *spotplay.Player, err error) {
	h := &a.here
	h.connecting.Store(false)
	if err != nil {
		h.failedAt.Store(time.Now().UnixNano())
		switch {
		case errors.Is(err, spotplay.ErrSignIn):
			a.settings.SpotifyPlayer = nil
			a.saveSettings()
			h.err = "Spotify no longer takes the sign-in this played with."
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
	a.forgetSoloist()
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
	if h.standIn != nil {
		t.Open = func() (*audio.File, error) { return h.standIn(s.ID) }
		return t
	}
	if app.soloistReady() {
		voiceOn.Store(true)
		t.Elsewhere = true
		return t
	}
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
			if errors.Is(got.err, spotplay.ErrRefused) {
				app.update(func() { h.refused, h.err = true, got.err.Error() })
			}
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

// spotHereCard is the setting of playing Spotify here, in Settings, and
// what is left to do for it.
func (a *App) spotHereCard(c *ui.Context) {
	p := a.pal
	h, v := &a.here, &a.voice
	links := a.spotty.services
	a.card(c, func() {
		a.setting(c, "Play Spotify in Aurelia", "Spotify's songs play here, in one queue with the rest and in Jams, by Soloist, Spotify's own player for apps like this one. "+
			"It takes Spotify Premium, and a few minutes to set up. Otherwise Spotify plays them in its app or on a speaker, and Aurelia controls it.", func() {
			on := a.settings.SpotifyHere
			if ui.Switch(c.Key("spothere"), &on).Label("Play Spotify in Aurelia").Changed() {
				a.setSpotHere(on)
			}
		})
		if !a.settings.SpotifyHere {
			return
		}
		old := !a.soloistReady() && a.spotplays()
		switch {
		case a.soloistReady():
		case soloist.Archive() == "":
			ui.Text(c, "Spotify makes no Soloist for this kind of computer.").FontSize(12).TextColor(p.muted).Padding(0, 16, 12)
			return
		default:
			if old {
				ui.Text(c, "Spotify's songs play here the way they did before Soloist, which Spotify is ending. Set up Soloist to keep them playing.").FontSize(12).TextColor(p.muted).Padding(0, 16, 4)
			}
			a.soloistSteps(c, links)
		}
		dot, status := p.muted, ""
		sp := h.player.Load()
		switch {
		case v.installing:
			dot, status = p.accent, "One moment"
		case v.err != "":
			dot, status = p.warning, v.err
		case a.soloistReady():
			dot, status = p.success, "Ready. Soloist starts when a song of Spotify's plays, on the system's sound output; the equalizer and crossfade are not for its songs."
			if v.sp != nil {
				if days := v.sp.Days(); days >= 0 && days <= 14 {
					dot, status = p.warning, fmt.Sprintf("Spotify lets this version of Soloist work for %d more days. Download the new one.", days)
				}
			}
		case v.starting:
			dot, status = p.accent, "Starting Soloist"
		case h.err != "":
			dot, status = p.warning, h.err
		case old && sp != nil:
			dot, status = p.success, "Playing here as "+sp.Username()
		}
		if status == "" && !a.soloistReady() {
			return
		}
		ui.Row(c).Padding(10, 16, 12).Gap(8).Children(func() {
			ui.Box(c).Size(7, 7).Radius(4).Background(dot).Shrink(0)
			ui.Text(c, status).FontSize(12).TextColor(p.muted).Grow(1).MinWidth(0)
			if a.soloistReady() {
				if a.pillButton(c.Key("soloist-get"), "external-link", "Download", false).Clicked() {
					links.OpenURL(soloist.DownloadPage)
				}
				if a.pillButton(c.Key("soloist-update"), "", "Update…", false).Disabled(v.installing).Clicked() {
					a.getSoloist()
				}
			}
		})
	})
}

// soloistSteps is what is left to do to set Soloist up: the program, the
// key and the sign-in are Spotify's to give, each to the user alone.
func (a *App) soloistSteps(c *ui.Context, links ui.Services) {
	p := a.pal
	v := &a.voice
	step := func(n int, done bool, title, help string, control func()) {
		ui.Row(c).Padding(8, 16).Gap(12).MinHeight(48).Children(func() {
			bg, fg := p.accent.Alpha(0.16), p.accent
			if done {
				bg, fg = p.success.Alpha(0.16), p.success
			}
			ui.Box(c).Size(24, 24).Radius(12).Center().Shrink(0).Background(bg).Children(func() {
				if done {
					ui.Icon(c, assets.Icon("check")).Size(13, 13).TextColor(fg)
				} else {
					ui.Text(c, strconv.Itoa(n)).FontSize(12).FontWeight(600).TextColor(fg)
				}
			})
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, title).FontWeight(500)
				if !done {
					ui.Text(c, help).FontSize(12).TextColor(p.muted)
				}
			})
			if !done && control != nil {
				ui.Row(c).Gap(8).Shrink(0).Children(control)
			}
		})
	}
	have := v.found && !v.expired
	step(1, have, "Download Soloist from Spotify", "Take the one named "+soloist.Archive()+", then have Aurelia use it.", func() {
		if a.pillButton(c.Key("soloist-page"), "external-link", "Open Page", false).Clicked() {
			links.OpenURL(soloist.DownloadPage)
		}
		if a.pillButton(c.Key("soloist-use"), "", "Use Download", true).Disabled(v.installing).Clicked() {
			a.getSoloist()
		}
	})
	if !have {
		return
	}
	step(2, a.settings.SoloistKey, "Get your key", "Spotify makes one for each user with Premium. It stays on this computer.", func() {
		if a.pillButton(c.Key("soloist-keys"), "external-link", "Open Page", false).Clicked() {
			links.OpenURL(soloist.KeyPage)
		}
		in := ui.TextInput(c.Key("soloist-key"), &v.keyEdit).Width(170).Password().Placeholder("Key").Label("Soloist key")
		if a.pillButton(c.Key("soloist-save"), "", "Save", true).Disabled(v.installing || v.keyEdit == "").Clicked() || in.Submitted() {
			a.saveSoloistKey()
		}
	})
	if !a.settings.SoloistKey {
		return
	}
	step(3, false, "Choose “"+soloistName()+"” in Spotify", "In Spotify's app, on this computer or a phone on the same network, open the list of devices and choose it, once.", func() {
		if a.pillButton(c.Key("soloist-key-again"), "", "Another Key", false).Clicked() {
			a.stopSoloist()
			a.settings.SoloistKey = false
			a.saveSettings()
			return
		}
		if v.sp == nil && !v.starting && a.pillButton(c.Key("soloist-start"), "", "Start Soloist", true).Clicked() {
			a.startSoloist()
		}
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
