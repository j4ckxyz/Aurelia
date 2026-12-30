package app

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"aurelia/internal/library"
	"aurelia/internal/listenbrainz"
)

// scrobbleTick is called every second, whether or not the window draws.
func (a *App) scrobbleTick(now time.Time) {
	sb := &a.scrobble
	if !a.settings.Scrobble || a.settings.ListenBrainzToken == "" {
		sb.sc = listenbrainz.Scrobbler{}
		return
	}
	s := a.player.current()
	st := a.player.state()
	id, dur := "", time.Duration(0)
	if s != nil && a.player.far == nil {
		id, dur = s.ID, s.Duration()
	}
	switch sb.sc.Step(now, id, a.player.starts, dur, s != nil && !st.Paused && a.player.far == nil) {
	case listenbrainz.Started:
		a.sendListen("playing_now", listenOf(s, 0))
	case listenbrainz.Heard:
		a.sendListen("single", listenOf(s, now.Add(-sb.sc.Played).Unix()))
	}
	// What could not be sent is tried again every minute.
	if len(sb.pending) > 0 && !sb.sending && now.Sub(sb.tried) > time.Minute {
		sb.tried = now
		a.sendListen("", listenbrainz.Listen{})
	}
}

func listenOf(s *library.Song, at int64) listenbrainz.Listen {
	return listenbrainz.Listen{At: at, Artist: s.Artist, Title: s.Name, Album: s.Album, Duration: s.Duration()}
}

// sendListen tells ListenBrainz, in the background; listens it did not
// take are kept, up to a hundred, for later.
func (a *App) sendListen(kind string, l listenbrainz.Listen) {
	sb := &a.scrobble
	switch kind {
	case "single":
		sb.pending = append(sb.pending, l)
		if len(sb.pending) > 100 {
			sb.pending = sb.pending[len(sb.pending)-100:]
		}
	case "playing_now":
		base, token := a.settings.ListenBrainzURL, a.settings.ListenBrainzToken
		go func() { // it matters only now: not kept, not retried
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			listenbrainz.Call(ctx, base, token, "POST", "/1/submit-listens", map[string]any{"listen_type": "playing_now", "payload": []any{l.Payload(appVersion())}}, nil)
		}()
		return
	}
	if sb.sending || len(sb.pending) == 0 {
		return
	}
	sb.sending = true
	batch := append([]listenbrainz.Listen(nil), sb.pending...)
	base, token := a.settings.ListenBrainzURL, a.settings.ListenBrainzToken
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var payload []any
		for _, b := range batch {
			payload = append(payload, b.Payload(appVersion()))
		}
		kind := "single"
		if len(payload) > 1 {
			kind = "import"
		}
		err := listenbrainz.Call(ctx, base, token, "POST", "/1/submit-listens", map[string]any{"listen_type": kind, "payload": payload}, nil)
		a.update(func() {
			sb.sending = false
			if err != nil {
				sb.err = err.Error()
				return
			}
			sb.err = ""
			sb.pending = sb.pending[min(len(batch), len(sb.pending)):]
		})
	}()
}

// scrobbleState is what the app holds of scrobbling.
type scrobbleState struct {
	sc       listenbrainz.Scrobbler
	pending  []listenbrainz.Listen
	sending  bool
	tried    time.Time
	err      string
	checking bool
	user     string // who the token belongs to, once checked
	checkErr string
}

// checkListenBrainz asks whom the token belongs to.
func (a *App) checkListenBrainz() {
	sb := &a.scrobble
	if sb.checking || a.settings.ListenBrainzToken == "" {
		return
	}
	sb.checking, sb.user, sb.checkErr = true, "", ""
	base, token := a.settings.ListenBrainzURL, strings.TrimSpace(a.settings.ListenBrainzToken)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var res struct {
			Valid    bool   `json:"valid"`
			UserName string `json:"user_name"`
			Message  string `json:"message"`
		}
		err := listenbrainz.Call(ctx, base, token, "GET", "/1/validate-token", nil, &res)
		a.update(func() {
			sb.checking = false
			switch {
			case err != nil:
				sb.checkErr = err.Error()
			case !res.Valid:
				sb.checkErr = "The token is not one of ListenBrainz's."
			default:
				sb.user = res.UserName
			}
		})
	}()
}

// scrobbleSettings are the rows of the settings for scrobbling.
func (a *App) scrobbleSettings(c *ui.Context) {
	sb := &a.scrobble
	a.setting(c, "Send plays to ListenBrainz", "Songs you listen to are sent to ListenBrainz (or a server that speaks as it does) once half has played, and the one playing now as it begins.", func() {
		if ui.Switch(c.Key("scrobble"), &a.settings.Scrobble).Label("Send plays to ListenBrainz").Changed() {
			a.saveSettings()
			if a.settings.Scrobble && sb.user == "" {
				a.checkListenBrainz()
			}
		}
	})
	if !a.settings.Scrobble {
		return
	}
	help := "Your user token, from listenbrainz.org/settings."
	switch {
	case sb.checking:
		help = "Checking the token…"
	case sb.user != "":
		help = "Signed in as " + sb.user + "."
	case sb.checkErr != "":
		help = sb.checkErr
	}
	if sb.err != "" {
		help += " Last send failed: " + sb.err
	}
	a.setting(c, "ListenBrainz token", help, func() {
		in := ui.TextInput(c.Key("lbtoken"), &a.settings.ListenBrainzToken).Width(250).Password().Placeholder("User token").Label("ListenBrainz token")
		if in.Changed() {
			a.settings.ListenBrainzToken = strings.TrimSpace(a.settings.ListenBrainzToken)
			sb.user, sb.checkErr = "", ""
			a.lbDirty = true
		}
		if a.lbDirty && !in.Focused() {
			a.lbDirty = false
			a.saveSettings()
			a.checkListenBrainz()
		}
		if a.pillButton(c, "check", "Check", false).Clicked() {
			a.saveSettings()
			a.checkListenBrainz()
		}
	})
	a.setting(c, "ListenBrainz server", "Empty uses listenbrainz.org. Another address suits a server of your own.", func() {
		in := ui.TextInput(c.Key("lburl"), &a.settings.ListenBrainzURL).Width(250).Placeholder(listenbrainz.URL).Label("ListenBrainz server")
		if in.Changed() {
			a.lbDirty = true
		}
		if a.lbDirty && !in.Focused() {
			a.lbDirty = false
			a.saveSettings()
		}
	})
}
