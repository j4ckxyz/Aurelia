package app

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	"aurelia/internal/audio"
	"aurelia/internal/soloist"
	"aurelia/internal/spotify"
)

// Spotify's songs played here by Soloist, Spotify's own player for other
// programs to control (internal/soloist). Aurelia's engine plays each as a
// silence of its length (audio.Track.Elsewhere), in its queue as any other
// song, and keeps the time; Soloist makes the sound beside it, and follows:
// it plays the song the engine has begun, moves where the engine moves,
// and pauses with it. So the queue, the seek bar, the sleep timer and a Jam
// need know nothing of it.
//
// Where the two part, one gives way. The engine does, whose silence can be
// moved unheard; but in a Jam a guest's engine is in step with the host,
// and Soloist is moved to it.

// voice is Soloist, as the player follows it. On the UI goroutine.
type voice struct {
	sp *soloist.Player
	// found is set when the program is there, and version what it is;
	// expired when it was too old to start.
	found, expired bool
	version        string
	starting       bool
	closing        chan struct{} // closed once the one before has ended
	// installing is set while a download is taken in, or a key.
	installing bool
	failedAt   time.Time
	err        string // why it does not play, for Settings
	keyEdit    string
	// cfg is what sp was started with.
	cfg soloist.Config
	// waiting is since when a song waits for Soloist to be there, and idle
	// since when it has had nothing to do.
	waiting, idle time.Time
	in            bool      // it said it is signed in
	outSince      time.Time // since when it runs signed out
	told          atomic.Bool

	// The run of the engine's it follows (audio.State.Run), and the song:
	// uri as it was asked for, and playsAs as Soloist calls it, which has
	// another of the song's releases where that one is not played.
	run          uint64
	uri, playsAs string
	before       string // what it played before it was asked
	// sounding is set from when it is told to play until it is told to
	// pause, loading until it plays where the engine is, ended once it was
	// stopped at the song's end, and hushed while its volume is down for
	// the start of a song played from its middle not to be heard.
	sounding, loading, ended, hushed bool
	// from is where the song was asked for, began when, and asked when
	// Soloist was last told anything, having told moves places then.
	from         time.Duration
	began, asked time.Time
	moves, seeks int
	refusals     int
	// vol is the volume it was told last, at volAt, and heardVol the one it
	// said last.
	vol, heardVol int
	volAt         time.Time
	// lead is how much further on a guest's Soloist is told to play, for
	// how long moving takes it, and slack how far off it is let be.
	lead, slack time.Duration
	learn       bool      // the last move tells how long one takes
	moved       time.Time // when the engine last gave way
	strayed     time.Time // since when Soloist does something else
	stop        *time.Timer
	// standIn starts another in place of Soloist, in tests.
	standIn func(notify func()) (*soloist.Player, error)
	// trace is told of every step, in tests.
	trace func()
}

// voiceOn is set while Soloist has something to follow, for the clock that
// has it follow. The clock reads it off the UI goroutine.
var voiceOn atomic.Bool

const (
	voiceStart = 15 * time.Second // the longest a song may take to begin
	voiceIdle  = 10 * time.Minute // what Soloist is kept for with nothing to play
	// voiceEnd is how long before the end of a song Soloist is told to
	// pause, which it does in a quarter of a second, going quiet.
	voiceEnd = 150 * time.Millisecond
)

// jamGuestSlack is how far from the host a guest's Soloist is let play.
const jamGuestSlack = 120 * time.Millisecond

var (
	errVoiceSetUp = errors.New("Spotify's player is not set up: see Play Spotify in Aurelia, in Settings")
	errVoiceLate  = errors.New("Spotify's player did not begin it")
)

func (a *App) soloistDir() string  { return filepath.Join(a.dirs.data, "soloist") }
func (a *App) soloistExe() string  { return filepath.Join(a.soloistDir(), "bin", soloist.Exe()) }
func (a *App) soloistData() string { return filepath.Join(a.soloistDir(), "data") }

// soloistName is what Spotify's apps call this Aurelia among the devices.
func soloistName() string { return "Aurelia (" + deviceName() + ")" }

// findSoloist looks for the program, as the app starts.
func (a *App) findSoloist() {
	i, err := os.Stat(a.soloistExe())
	a.voice.found = err == nil && i.Mode().IsRegular()
}

// soloistReady reports whether Soloist is set up: the program is there,
// has a key, and is signed in to Spotify.
func (a *App) soloistReady() bool {
	v := &a.voice
	return v.found && !v.expired && a.settings.SoloistKey && a.settings.SoloistPaired
}

// soloistConfig is how Soloist is started by the settings as they are.
func (a *App) soloistConfig() soloist.Config {
	c := soloist.Config{
		Exe: a.soloistExe(), Data: a.soloistData(), Cache: filepath.Join(a.dirs.cache, "soloist"),
		CacheMB: a.settings.AudioCacheMB, Name: soloistName(), Volume: a.voiceVolume(), Loudness: "off",
	}
	if a.settings.Normalize {
		c.Loudness = "normal"
		if l := a.settings.Level; l == "loud" || l == "quiet" {
			c.Loudness = l
		}
	}
	return c
}

// voiceVolume is the volume Soloist is to have: the engine's, which the
// sleep timer brings down too.
func (a *App) voiceVolume() int {
	v := a.settings.Volume
	if a.settings.Muted {
		v = 0
	}
	if e := a.player.engine; e != nil && a.player.far == nil {
		v = e.Volume()
	}
	return int(math.Round(max(0, min(1, v)) * 100))
}

// startSoloist runs it, unless it runs.
func (a *App) startSoloist() {
	v := &a.voice
	if v.sp != nil || v.starting || v.standIn == nil && (!v.found || !a.settings.SoloistKey) {
		return
	}
	v.starting, v.err = true, ""
	v.cfg = a.soloistConfig()
	cfg, start, closing := v.cfg, v.standIn, v.closing
	// What it tells may come many times a second: one call at a time waits.
	notify := func() {
		if v.told.CompareAndSwap(false, true) {
			a.update(func() {
				v.told.Store(false)
				a.voiceTick()
			})
		}
	}
	go func() {
		if closing != nil {
			<-closing // two of them can't have its directory at once
		}
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		var sp *soloist.Player
		var err error
		if start != nil {
			sp, err = start(notify)
		} else {
			sp, err = soloist.Start(ctx, cfg, notify)
			if err != nil && !errors.Is(err, soloist.ErrExpired) && !errors.Is(err, soloist.ErrKey) {
				time.Sleep(300 * time.Millisecond)
				sp, err = soloist.Start(ctx, cfg, notify)
			}
		}
		a.update(func() {
			v.starting = false
			if err != nil {
				a.soloistGone(err)
				return
			}
			if !a.settings.SpotifyHere || !a.hasSpotify() {
				go sp.Close() // turned off meanwhile
				return
			}
			v.sp, v.in, v.outSince, v.vol, v.heardVol = sp, false, time.Time{}, cfg.Volume, cfg.Volume
			v.uri, v.playsAs, v.sounding = "", "", false
			a.voiceTick()
		})
	}()
}

// stopSoloist ends it.
func (a *App) stopSoloist() {
	v := &a.voice
	if v.stop != nil {
		v.stop.Stop()
	}
	if sp := v.sp; sp != nil {
		closed := make(chan struct{})
		v.closing = closed
		go func() {
			sp.Close()
			close(closed)
		}()
	}
	v.sp, v.sounding, v.loading, v.ended, v.hushed, v.uri, v.playsAs = nil, false, false, false, false, "", ""
	v.run, v.outSince = 0, time.Time{}
}

// forgetSoloist signs Soloist out, and forgets its key: what it keeps in
// its directory goes. The program stays.
func (a *App) forgetSoloist() {
	v := &a.voice
	sp := v.sp
	v.sp = nil
	a.stopSoloist()
	if a.settings.SoloistKey || a.settings.SoloistPaired || sp != nil {
		if sp != nil {
			sp.Close()
		}
		os.RemoveAll(a.soloistData())
	}
	a.settings.SoloistKey, a.settings.SoloistPaired = false, false
	v.err, v.keyEdit = "", ""
}

// soloistGone is told that Soloist did not start, or ended by itself.
func (a *App) soloistGone(err error) {
	v := &a.voice
	a.stopSoloist()
	v.failedAt = time.Now()
	switch {
	case errors.Is(err, soloist.ErrExpired):
		v.expired = true
		v.err = "Spotify lets each version of its player work for 90 days, and this one is past them. Download the new one."
	case errors.Is(err, soloist.ErrKey):
		a.soloistKeyBad()
	case err != nil:
		v.err = err.Error()
	}
}

func (a *App) soloistKeyBad() {
	a.settings.SoloistKey = false
	a.saveSettings()
	a.voice.err = "Spotify did not take the key. Copy it again, or make a new one: it takes Spotify Premium."
}

// voiceClock has Soloist follow the engine, whether or not the window
// draws.
func (a *App) voiceClock() {
	for range time.Tick(50 * time.Millisecond) {
		if voiceOn.Load() {
			mygo.RunOnMain(a.voiceTick)
		}
	}
}

// watchSoloist sees to Soloist itself: that it ended, and whether it is
// signed in to.
func (a *App) watchSoloist(now time.Time) {
	v := &a.voice
	if v.sp == nil {
		return
	}
	if gone, err := v.sp.Closed(); gone {
		if err == nil {
			err = errors.New("Spotify's player ended")
		}
		a.soloistGone(err)
		return
	}
	st := v.sp.State()
	switch {
	case st.LoggedIn:
		if !v.in {
			v.in = true
			v.sp.Plain()
		}
		v.outSince, v.err = time.Time{}, ""
		if !a.settings.SoloistPaired {
			a.settings.SoloistPaired = true
			a.saveSettings()
			if v.standIn == nil {
				a.toast("Spotify plays in Aurelia now")
			}
		}
	case st.KeyBad:
		a.stopSoloist()
		a.soloistKeyBad()
	case v.outSince.IsZero():
		v.outSince = now
	case now.Sub(v.outSince) > 8*time.Second && a.settings.SoloistPaired:
		// Signed out, as by another account choosing it.
		a.settings.SoloistPaired = false
		a.saveSettings()
	}
}

// voiceTick has Soloist play what the engine plays in silence.
func (a *App) voiceTick() {
	v, p := &a.voice, a.player
	if v.trace != nil {
		defer v.trace()
	}
	now := time.Now()
	a.watchSoloist(now)
	var st audio.State
	want := false
	if p.far == nil && p.engine != nil && p.track != nil && p.track.Elsewhere && !p.cold {
		st = p.engine.State()
		if st.TrackID != p.track.ID {
			return // it went on to another, or ended, which it is about to tell
		}
		want = !p.paused && !p.finished
	}
	if !want {
		a.voiceQuiet()
		v.waiting = time.Time{}
		a.restSoloist(now)
		return
	}
	v.idle = time.Time{}
	var s soloist.State
	if v.sp != nil {
		s = v.sp.State()
	}
	if !s.LoggedIn {
		a.voiceWait(st, now)
		return
	}
	v.waiting = time.Time{}
	if v.ended && v.run == st.Run {
		// Soloist was stopped at the end. The engine is there too, unless
		// the library has the song longer than it is.
		if st.Duration-st.Position > 500*time.Millisecond && !a.jamGuest() && s.Status != "playing" {
			a.voiceMoveEngine(st.Duration)
		}
		return
	}
	switch {
	case !v.sounding || v.run != st.Run:
		a.voiceFollow(st, &s, now)
	case v.loading:
		a.voiceLoading(st, &s, now)
	default:
		a.voiceKeep(st, &s, now)
	}
	a.voiceLevel(now)
}

// voiceLevel keeps Soloist's volume what Aurelia's is. Spotify sets it to
// one of its own as Soloist becomes where the account plays, which is all
// of it at first: that is undone at once.
func (a *App) voiceLevel(now time.Time) {
	v := &a.voice
	if v.sp == nil {
		return
	}
	vol := 0
	if !v.hushed {
		vol = a.voiceVolume()
	}
	s := v.sp.State()
	if vol != v.vol || s.Volume != vol && now.Sub(v.volAt) > 250*time.Millisecond || s.Volume > v.heardVol && s.Volume > vol {
		v.vol, v.volAt = vol, now
		v.sp.SetVolume(vol)
	}
	v.heardVol = s.Volume
}

// voiceQuiet pauses Soloist, when it plays for Aurelia.
func (a *App) voiceQuiet() {
	v := &a.voice
	if v.stop != nil {
		if v.stop.Stop() {
			v.ended = false // paused a moment before the end
		}
		v.stop = nil
	}
	if v.sounding && v.sp != nil && !v.ended {
		v.sp.Pause()
	}
	v.sounding, v.loading, v.strayed = false, false, time.Time{}
}

// restSoloist ends a Soloist that has had nothing to do for a while, or
// that plays by settings since changed: it starts again in a moment when a
// song needs it.
func (a *App) restSoloist(now time.Time) {
	v := &a.voice
	switch {
	case v.sp == nil:
		if p := a.player; !v.starting && (p.track == nil || !p.track.Elsewhere) && (p.next == nil || !p.next.Elsewhere) {
			voiceOn.Store(false)
		}
		return
	case !a.settings.SoloistPaired || a.player.far != nil:
		v.idle = time.Time{} // it waits to be chosen in Spotify's app, or plays by it
		return
	case v.idle.IsZero():
		v.idle = now
	}
	if now.Sub(v.idle) > voiceIdle || v.standIn == nil && v.cfg.Loudness != a.soloistConfig().Loudness {
		a.stopSoloist()
	}
}

// voiceWait has a song wait for Soloist to be there, signed in.
func (a *App) voiceWait(st audio.State, now time.Time) {
	v := &a.voice
	if v.waiting.IsZero() {
		v.waiting, v.from = now, st.Position
	}
	if v.sp == nil && !v.starting {
		if v.failedAt.After(v.waiting) || v.standIn == nil && !a.soloistReady() {
			err := errVoiceSetUp
			if v.err != "" {
				err = errors.New(v.err)
			}
			a.voiceFail(st, err)
			return
		}
		a.startSoloist()
	}
	if now.Sub(v.waiting) > voiceStart {
		a.voiceFail(st, errVoiceSetUp)
		return
	}
	a.voiceHold(st)
}

// voiceHold keeps the engine about where the song is to begin, while
// Soloist is not there yet: a guest's goes on with the host.
func (a *App) voiceHold(st audio.State) {
	if !a.jamGuest() && st.Position > a.voice.from+600*time.Millisecond {
		run := a.voice.run
		a.voiceMoveEngine(a.voice.from)
		if run != st.Run {
			a.voice.run = run // the song is not begun yet
		}
	}
}

// voiceMoveEngine moves the engine, which does not have Soloist move.
func (a *App) voiceMoveEngine(to time.Duration) {
	e := a.player.engine
	e.SeekTo(to)
	a.voice.run, a.voice.moved = e.State().Run, time.Now()
}

// voiceFail tells that the song does not play, as the engine does of its
// own.
func (a *App) voiceFail(st audio.State, err error) {
	v := &a.voice
	a.voiceQuiet()
	v.waiting, v.run, v.uri, v.hushed = time.Time{}, 0, "", false
	a.player.onEvent(audio.Event{Kind: audio.Failed, TrackID: st.TrackID, Err: err})
}

// voiceFollow has Soloist play the song the engine began, or play on, or
// move in it.
func (a *App) voiceFollow(st audio.State, s *soloist.State, now time.Time) {
	v := &a.voice
	uri := spotify.TrackURI(st.TrackID)
	if v.sounding && v.loading && v.uri == uri && (s.URI != v.playsAs || !s.Playing()) {
		// Moved before it began: it is moved there once it has.
		v.run, v.from = st.Run, st.Position
		return
	}
	ref := a.voiceRef(st, now)
	has := v.uri == uri && s.URI == v.playsAs && (s.Status == "playing" || s.Status == "paused")
	if off := s.Now(now) - ref; has && v.sounding && !v.ended && a.jamGuest() && s.Playing() && off < v.slack && off > -v.slack {
		v.run = st.Run // only the engine moved, to where Soloist is
		return
	}
	if v.stop != nil {
		v.stop.Stop()
		v.stop = nil
	}
	// An order to pause may be on its way still.
	resume := !s.Playing() || v.ended || !v.sounding
	moved := v.run != st.Run
	v.run, v.sounding, v.loading, v.ended, v.strayed = st.Run, true, true, false, time.Time{}
	v.from, v.began, v.asked, v.moves, v.refusals, v.seeks = st.Position, now, now, s.Moves, s.Refusals, 0
	if has {
		// Played on after a pause, it goes on from where it faded out, and
		// the engine comes to it.
		if off := s.Now(now) - ref; moved || a.jamGuest() && (off > jamGuestSlack || off < -jamGuestSlack) {
			// How long a move takes is known of those made while it plays.
			v.learn = !resume
			to := ref
			if v.learn {
				to += v.leadNow(a)
			}
			v.seek(s, to)
			v.seeks++
		}
		if resume {
			v.sp.Resume()
		}
		return
	}
	v.before = s.URI
	if v.before == uri {
		v.before = ""
	}
	v.uri, v.playsAs, v.slack = uri, uri, jamGuestSlack
	if st.Position > 1500*time.Millisecond && !v.hushed {
		v.hushed, v.vol = true, 0
		v.sp.SetVolume(0)
	}
	v.sp.Play(uri)
}

// seek moves Soloist, but not to the end of the song: Spotify would go on
// to another there.
func (v *voice) seek(s *soloist.State, to time.Duration) {
	if s.Duration > 0 {
		to = min(to, s.Duration-time.Second)
	}
	v.sp.Seek(to)
}

func (v *voice) leadNow(a *App) time.Duration {
	if a.jamGuest() {
		return v.lead
	}
	return 0
}

// voiceLoading sees whether Soloist plays the song yet, and where the
// engine is.
func (a *App) voiceLoading(st audio.State, s *soloist.State, now time.Time) {
	v := &a.voice
	if s.Playing() && s.URI != v.playsAs && s.URI != "" && s.URI != v.before && v.playsAs == v.uri {
		v.playsAs = s.URI // the same song, by another of its releases
	}
	// What it tells may still be from before it was told.
	fresh := s.Moves > v.moves || now.Sub(v.asked) > time.Second
	if s.URI != v.playsAs || !s.Playing() || !fresh {
		late := now.Sub(v.began)
		if late > voiceStart || s.Refusals > v.refusals && late > 2*time.Second {
			err := errVoiceLate
			if s.Refusals > v.refusals && s.Refused != "" {
				err = errors.New(errVoiceLate.Error() + ": " + s.Refused)
			}
			a.voiceFail(st, err)
			return
		}
		a.voiceHold(st)
		return
	}
	guest := a.jamGuest()
	ref := a.voiceRef(st, now)
	off := ref - s.Now(now) // how far behind it is
	near := off < 1500*time.Millisecond && off > -1500*time.Millisecond
	if guest {
		near = off < v.slack && off > -v.slack
	}
	if !near && v.seeks < 5 {
		// Begun at its start, it is moved at once; moved already, it is
		// given a moment to land.
		if v.seeks == 0 || now.Sub(v.asked) > 250*time.Millisecond {
			if guest && v.seeks > 0 && v.learn && off < 3*time.Second && off > -3*time.Second {
				v.lead = max(0, min(v.lead+off, 3*time.Second))
			}
			v.seek(s, ref+v.leadNow(a))
			v.learn = true
			v.seeks++
			v.asked, v.moves = now, s.Moves
		} else {
			a.voiceHold(st)
		}
		return
	}
	if guest && near && v.learn {
		v.lead = max(0, min(v.lead+off/2, 3*time.Second))
	}
	if guest && !near {
		// It does not land closer than this: moving it on and on would be
		// worse to hear.
		v.slack = max(400*time.Millisecond, 2*max(off, -off))
	}
	v.loading, v.hushed = false, false
	if !guest && (off > 30*time.Millisecond || off < -30*time.Millisecond) {
		a.voiceMoveEngine(s.Now(now))
	}
}

// voiceKeep keeps the two together while the song plays, and sees to its
// end, and to what the user does in Spotify's own app.
func (a *App) voiceKeep(st audio.State, s *soloist.State, now time.Time) {
	v := &a.voice
	length := s.Duration
	if length == 0 {
		length = st.Duration
	}
	at := s.Now(now)
	ours := s.URI == v.playsAs
	if !ours || !s.Playing() && s.Status != "buffering" || !s.Active {
		if v.strayed.IsZero() {
			v.strayed = now
		}
		if now.Sub(v.strayed) < 500*time.Millisecond {
			return
		}
		v.strayed, v.sounding = time.Time{}, false
		if st.Duration-st.Position < 5*time.Second || ours && length-at < 2*time.Second {
			// It is over there, a moment before it is here.
			v.ended = true
			if !ours {
				v.sp.Pause() // what Spotify plays of itself after it
			}
			return
		}
		// Paused in Spotify's app, or something else was chosen there:
		// Aurelia pauses too.
		v.uri = ""
		if a.jamGuest() {
			a.jamPauseHere()
		} else {
			a.player.toggle()
		}
		return
	}
	v.strayed = time.Time{}
	if !s.Playing() {
		return
	}
	// Spotify goes on to a song of its own choice at the end: Soloist is
	// stopped a moment before, to the moment.
	if left := length - at; left < 400*time.Millisecond {
		sp := v.sp
		v.ended = true
		v.stop = time.AfterFunc(left-voiceEnd, sp.Pause)
		return
	}
	if a.jamGuest() {
		off := a.voiceRef(st, now) - at
		if (off > v.slack || off < -v.slack) && now.Sub(v.asked) > 3*time.Second && length-at > 5*time.Second {
			v.loading, v.learn, v.began, v.asked, v.moves, v.refusals, v.seeks = true, true, now, now, s.Moves, s.Refusals, 1
			v.seek(s, at+off+v.lead)
		}
		return
	}
	// The engine's clock is the sound card's, which tells the time no
	// finer than what it holds. It need only be near, until the end: there
	// it waits for Soloist's, as the library may have a song shorter than
	// it is.
	off, much := st.Position-at, 250*time.Millisecond
	if left := length - at; left < 3*time.Second {
		off, much = left+100*time.Millisecond-(st.Duration-st.Position), 80*time.Millisecond
	}
	if (off > much || off < -much) && now.Sub(v.moved) > time.Second {
		a.voiceMoveEngine(st.Position - off)
	}
}

// voiceRef is where Soloist is to be in the song: where the engine is, but
// for a guest of a Jam where the host is.
func (a *App) voiceRef(st audio.State, now time.Time) time.Duration {
	if pos, ok := a.jamHostAt(); ok {
		return pos
	}
	return st.Position
}

// voiceAt is where in the song Soloist is, when it plays it and nobody's
// Jam is followed: the sound's own place, finer than the engine's.
func (a *App) voiceAt() (time.Duration, bool) {
	v, p := &a.voice, a.player
	if v.sp == nil || !v.sounding || v.loading || v.ended || p.track == nil || !p.track.Elsewhere || a.jamGuest() {
		return 0, false
	}
	s := v.sp.State()
	if s.URI != v.playsAs || !s.Playing() || p.engine == nil || p.engine.State().Run != v.run {
		return 0, false
	}
	return s.Now(time.Now()), true
}

// voiceBusy reports whether the song playing has waited for Soloist for
// longer than one takes to begin.
func (a *App) voiceBusy() bool {
	v, p := &a.voice, a.player
	if p.track == nil || !p.track.Elsewhere || p.cold || p.paused || p.finished || a.jamGuest() {
		return false
	}
	const soon = 1500 * time.Millisecond
	return v.loading && time.Since(v.began) > soon || !v.waiting.IsZero() && time.Since(v.waiting) > soon
}

// installSoloist takes Soloist in from Spotify's download.
func (a *App) installSoloist(from string) {
	v := &a.voice
	if v.installing {
		return
	}
	a.stopSoloist()
	v.installing, v.err = true, ""
	to, closing := a.soloistExe(), v.closing
	go func() {
		if closing != nil {
			<-closing // Windows replaces no program that runs
		}
		ver, err := soloist.Install(context.Background(), from, to)
		a.update(func() {
			v.installing = false
			if err != nil {
				v.err = "Could not use " + filepath.Base(from) + ": " + err.Error()
				return
			}
			v.found, v.expired, v.version = true, false, ver
			if a.settings.SoloistKey {
				a.startSoloist()
			}
		})
	}()
}

// getSoloist takes in the download of Soloist, when there is one where
// downloads go, else asks for its file.
func (a *App) getSoloist() {
	win := a.win
	go func() {
		if home, err := os.UserHomeDir(); err == nil {
			if f := soloist.FindDownload(filepath.Join(home, "Downloads")); f != "" {
				a.update(func() { a.installSoloist(f) })
				return
			}
		}
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:  win,
			Title:   "Choose the download of Soloist",
			Filters: []mygo.FileFilter{{Name: "Soloist", Extensions: []string{"gz", "zip", "tar", "exe", "*"}}},
		})
		if err == nil && len(paths) > 0 {
			a.update(func() { a.installSoloist(paths[0]) })
		}
	}()
}

// saveSoloistKey gives Soloist the key typed, and runs it, for the user
// to choose it in Spotify's app.
func (a *App) saveSoloistKey() {
	v := &a.voice
	key := v.keyEdit
	if v.installing || key == "" {
		return
	}
	a.stopSoloist()
	v.installing, v.err = true, ""
	exe, data, closing := a.soloistExe(), a.soloistData(), v.closing
	go func() {
		if closing != nil {
			<-closing
		}
		err := soloist.SaveKey(context.Background(), exe, data, key)
		a.update(func() {
			v.installing = false
			if err != nil {
				v.err = err.Error()
				return
			}
			v.keyEdit = ""
			a.settings.SoloistKey = true
			a.saveSettings()
			a.startSoloist()
		})
	}()
}
