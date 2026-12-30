package audio

import (
	"errors"
	"fmt"
	"io"
	"math"
	"sync"
	"time"
	"unsafe"

	"aurelia/internal/oto"
)

// Track is something to play.
type Track struct {
	// ID names the track in State and in events.
	ID string
	// Open returns the track's file, as a Cache does.
	Open func() (*File, error)
	// Duration is the length the library gives, for files that do not
	// say theirs.
	Duration time.Duration
	// GainDB is added while the engine normalizes volume.
	GainDB float64
	// NoFade keeps the track from being faded into from the one before it:
	// for songs that follow each other on an album.
	NoFade bool
	// Groove is where the track is on a record of its album's, for vinyl
	// playback; nil plays it as a single of its own.
	Groove *Groove
	// Elsewhere marks a track another program plays, beside the engine:
	// the engine keeps its time, in silence, and opens no file. It is not
	// crossfaded, which the other program knows nothing of.
	Elsewhere bool
}

// EventKind says what happened.
type EventKind int

const (
	// TrackChanged: the track set with SetNext began, where the one
	// before it ended.
	TrackChanged EventKind = iota
	// Ended: the track ended and none followed.
	Ended
	// Failed: the track could not play.
	Failed
)

// Event is what the engine tells of on its own.
type Event struct {
	Kind    EventKind
	TrackID string
	Err     error
}

// State is what the engine is doing.
type State struct {
	TrackID   string
	Paused    bool
	Buffering bool // waiting for the download
	Position  time.Duration
	Duration  time.Duration
	// Loaded is the part of the track downloaded, from 0 to 1.
	Loaded float64
	// Run counts the times a track began or was moved in: it is another
	// after each, also when the same track plays again. Heard is set once
	// the device was given some of it.
	Run   uint64
	Heard bool
}

// ringFrames is the sound decoded ahead of the device, about a second
// and a half.
const ringFrames = 1 << 16

// sink is what the engine plays on: the sound card's player, or in tests a
// device that only collects what is played.
type sink interface {
	Play()
	Pause()
	IsPlaying() bool
	Seek(offset int64, whence int) (int64, error)
	SetVolume(volume float64)
	BufferedSize() int
	SetBufferSize(bytes int)
}

// Engine plays one track at a time and the next where it ends.
type Engine struct {
	rate    int
	octx    *oto.Context
	player  sink
	onEvent func(Event)
	events  chan Event

	mu     sync.Mutex
	cond   *sync.Cond
	closed bool

	// What the pump is asked, and what it holds.
	gen       uint64
	load      *loadReq
	seekTo    time.Duration
	seekSet   bool
	next      *Track
	nextTaken bool     // the pump opened next, or began it
	loading   *loadReq // what the pump is opening
	pumpFile  *File    // what the pump may be blocked reading
	nextFile  *File    // and the file of the track after
	normalize bool
	level     float64 // added to every track's gain while normalizing, in dB
	xfade     int     // frames of the crossfade, 0 for none

	ring   []float32
	rhead  int // in frames
	rlen   int
	segs   []*segment
	runs   uint64 // the segments made so far
	paused bool
	ended  bool
	volume float64
	// fx is what is done to the sound as the device takes it, so that a
	// change is heard at once and not after the sound decoded ahead.
	fx chain
}

type loadReq struct {
	track *Track
	at    time.Duration
}

// segment is a run of one track's frames in the ring.
type segment struct {
	id     string
	run    uint64
	track  *Track
	groove *Groove
	dur    time.Duration
	file   *File
	start  int64 // of its first frame in the track, in frames of the device
	played int64 // given to the device
	queued int   // in the ring
	final  bool  // the pump adds no more
	// into is the track faded into under the end of this one; mixed is
	// how much of its start, and zone how many of this one's last
	// frames, the crossfade has given the ring.
	into  *Track
	mixed int64
	zone  int
}

// source is a track the pump decodes.
type source struct {
	track *Track
	file  *File
	dec   decoder
	rs    *resampler
	gain  float32
	limit float32 // what the limiter turns the level down by now, 1 for nothing
	eof   bool
	seg   *segment
	need  int // room in the ring that one read of the decoder may take, in frames

	// total and read count the decoder's frames, at its own rate, to know
	// how much of the track is left.
	total, read int64
	// pend is sound decoded and not given to the ring yet: what a crossfade
	// took from the start of the track is not, and what it did not take is.
	pend []float32
	// consumed is how much of the start of the track a crossfade played
	// under the end of the track before, in frames of the device.
	consumed int64
	// done tells that the decoder gave its last frame.
	done bool
	// broken tells that the file failed on the way, which has been told:
	// nothing more is read of it but after a seek.
	broken bool
	// zoneLen and zonePos are the length of the crossfade this track ends
	// with and how far it is, in frames of the device; 0 before it begins.
	zoneLen, zonePos int
}

// step decodes one run of sound, with the track's gain, at the rate of the
// device, onto out. It reports the end of the track.
func (s *source) step(in, out []float32) ([]float32, bool, error) {
	if s.done {
		return out, true, nil
	}
	n, err := s.dec.Read(in)
	if err == io.EOF && s.file != nil {
		// A file whose download was cut ends there for the decoder: that
		// is not the end of the song, unless what is missing is silence
		// to the ear.
		short := s.total <= 0 || s.total-s.read > int64(s.dec.SampleRate())/2
		if cut := s.file.failure(); cut != nil && short {
			err = cut
		}
	}
	if n > 0 {
		s.read += int64(n)
		buf := in[:2*n]
		s.amplify(buf)
		if s.rs != nil {
			out = s.rs.process(buf, out)
		} else {
			out = append(out, buf...)
		}
	}
	switch {
	case err == nil:
		return out, false, nil
	case err == io.EOF:
		s.done = true
		if s.rs != nil {
			out = s.rs.flush(out)
		}
		return out, true, nil
	}
	return out, false, err
}

// leftOut is how many frames of the device the track has still to give,
// by the length its file says; -1 when that is not known.
func (s *source) leftOut(rate int) int {
	if s.total <= 0 || s.dec == nil {
		return -1
	}
	return int(float64(max(s.total-s.read, 0)) * float64(rate) / float64(s.dec.SampleRate()))
}

func (s *source) close() {
	if s != nil && s.file != nil {
		s.file.Close()
	}
}

// Device is an output that sound can be played on.
type Device = oto.Device

// Devices lists the outputs of the computer, the system's default marked.
func Devices() ([]Device, error) { return oto.Devices() }

// NewEngine opens the sound card at rate Hz, the output named deviceID or
// the system's default for "". onEvent is called on a goroutine of the
// engine's, one event at a time.
func NewEngine(rate int, deviceID string, onEvent func(Event)) (*Engine, error) {
	e := newEngine(rate, onEvent)
	octx, ready, err := oto.NewContext(&oto.NewContextOptions{
		SampleRate:      rate,
		ChannelCount:    2,
		Format:          oto.FormatFloat32LE,
		ApplicationName: "Aurelia",
		DeviceID:        deviceID,
	})
	if err != nil {
		return nil, fmt.Errorf("audio: opening the sound card: %w", err)
	}
	select {
	case <-ready:
	case <-time.After(10 * time.Second):
		return nil, errors.New("audio: the sound card did not start")
	}
	if err := octx.Err(); err != nil {
		return nil, fmt.Errorf("audio: opening the sound card: %w", err)
	}
	e.octx = octx
	player := octx.NewPlayer(deviceReader{e})
	// A short buffer on the device's side: the ring is the real one, and
	// what the device holds is what a track change and the position lag
	// by.
	player.SetBufferSize(int(int64(rate)*int64(deviceLag)/int64(time.Second)) * 8)
	e.player = player
	e.start()
	return e, nil
}

// newEngine makes an engine that has no sound card yet.
func newEngine(rate int, onEvent func(Event)) *Engine {
	e := &Engine{rate: rate, onEvent: onEvent, events: make(chan Event, 16), volume: 1, paused: false}
	e.cond = sync.NewCond(&e.mu)
	e.fx.set(Effects{}, float64(rate))
	e.ring = make([]float32, 2*ringFrames)
	return e
}

// start sets the engine going, once its player is there.
func (e *Engine) start() {
	go e.pump()
	go func() {
		for ev := range e.events {
			if ev.Kind == Ended {
				// The device rests until the next track.
				e.mu.Lock()
				idle := len(e.segs) == 0
				e.mu.Unlock()
				if idle {
					e.player.Pause()
				}
			}
			if e.onEvent != nil {
				e.onEvent(ev)
			}
		}
	}()
}

// deviceLag is how much sound the device's own buffer holds: what is
// played is heard that much later, which the position allows for.
const deviceLag = time.Second / 8

// Lag returns how long a track played from a place takes to be heard
// there: what its position starts behind by.
func (e *Engine) Lag() time.Duration { return deviceLag }

// Rate returns the rate of the device.
func (e *Engine) Rate() int { return e.rate }

// SetDevice moves the sound to the output named, "" being the system's
// default. A song playing goes on there, after a moment of silence.
func (e *Engine) SetDevice(deviceID string) error {
	if e.octx == nil {
		return errors.New("audio: no sound card")
	}
	return e.octx.SetDevice(deviceID)
}

// CheckDevice opens the sound card again if the system's sound server went
// away, as when it is restarted, and reports whether it did; the error is
// why the default plays in place of the device chosen. It may take a
// second.
func (e *Engine) CheckDevice() (reopened bool, err error) {
	if e.octx == nil {
		return false, nil
	}
	return e.octx.Check()
}

func (e *Engine) emit(ev Event) {
	select {
	case e.events <- ev:
	default: // nobody listens fast enough: the state still tells
	}
}

// Play plays track from at, in place of what plays.
func (e *Engine) Play(track *Track, at time.Duration) {
	e.mu.Lock()
	e.gen++
	e.load = &loadReq{track: track, at: at}
	e.seekSet = false
	e.next, e.nextTaken = nil, false
	e.ended = false
	e.rhead, e.rlen = 0, 0
	// The segment stands for the track until its sound comes, so that
	// the state names it at once.
	e.runs++
	e.segs = []*segment{{id: track.ID, run: e.runs, track: track, groove: track.Groove, dur: track.Duration, start: e.frames(at)}}
	if v := e.fx.vin; v != nil {
		v.cue() // the needle is lifted, to drop where the track begins
	}
	e.interrupt()
	paused := e.paused
	e.cond.Broadcast()
	e.mu.Unlock()
	e.player.Seek(0, io.SeekStart) // drops what the device has not played
	if !paused {
		e.player.Play()
	}
}

// SetNext names the track to play where the current one ends, without a
// gap; nil for none.
func (e *Engine) SetNext(track *Track) {
	e.mu.Lock()
	if e.next != track {
		// A next track already decoding into the ring stays: it is too
		// late to change what the device is about to play.
		e.next, e.nextTaken = track, false
		e.cond.Broadcast()
	}
	e.mu.Unlock()
}

// SeekTo moves within the track playing.
func (e *Engine) SeekTo(to time.Duration) {
	e.mu.Lock()
	if len(e.segs) == 0 {
		e.mu.Unlock()
		return
	}
	head := e.segs[0]
	if to < 0 {
		to = 0
	}
	if head.dur > 0 && to > head.dur {
		to = head.dur
	}
	var next *Track
	if len(e.segs) > 1 {
		if next = e.next; next == nil {
			next = e.segs[1].track
		}
	}
	e.gen++
	e.ended = false
	e.rhead, e.rlen = 0, 0
	e.runs++
	e.segs = []*segment{{id: head.id, run: e.runs, track: head.track, groove: head.groove, dur: head.dur, file: head.file, start: e.frames(to)}}
	if v := e.fx.vin; v != nil {
		v.seek()
	}
	switch {
	case e.load != nil:
		// The track has not begun: it begins there.
		e.load.at = to
	case next != nil:
		// The pump is in the track after it already: it opens this one
		// again, and that one after it.
		e.load = &loadReq{track: head.track, at: to}
		e.next = next
	case e.loading != nil:
		// The pump is opening it, which this interrupts: open it anew.
		e.load = &loadReq{track: e.loading.track, at: to}
	default:
		e.seekTo, e.seekSet = to, true
	}
	// The track after this one may be in the ring already: it is asked
	// for again.
	e.nextTaken = false
	e.interrupt()
	e.cond.Broadcast()
	e.mu.Unlock()
	e.player.Seek(0, io.SeekStart)
}

// interrupt makes the reads the pump waits in fail, for a new request to
// be served at once. The caller holds mu.
func (e *Engine) interrupt() {
	if e.pumpFile != nil {
		e.pumpFile.Abort()
	}
	if e.nextFile != nil {
		e.nextFile.Abort()
	}
}

// Pause stops the sound where it is.
func (e *Engine) Pause() {
	e.mu.Lock()
	e.paused = true
	e.mu.Unlock()
	e.player.Pause()
}

// Resume goes on after Pause.
func (e *Engine) Resume() {
	e.mu.Lock()
	e.paused = false
	idle := len(e.segs) == 0
	e.mu.Unlock()
	if !idle {
		e.player.Play()
	}
}

// Stop ends the track playing.
func (e *Engine) Stop() {
	e.mu.Lock()
	e.gen++
	e.load = &loadReq{}
	e.seekSet = false
	e.next, e.nextTaken = nil, false
	e.ended = false
	e.rhead, e.rlen = 0, 0
	e.segs = nil
	if v := e.fx.vin; v != nil {
		v.stop()
	}
	e.interrupt()
	e.cond.Broadcast()
	e.mu.Unlock()
	e.player.Pause()
	e.player.Seek(0, io.SeekStart)
}

// SetVolume sets the volume from 0 to 1, as a slider's position: the
// level follows its cube, as loudness is heard.
func (e *Engine) SetVolume(v float64) {
	v = math.Max(0, math.Min(1, v))
	e.mu.Lock()
	e.volume = v
	e.mu.Unlock()
	e.player.SetVolume(v * v * v)
}

// Volume is the volume set last.
func (e *Engine) Volume() float64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.volume
}

// SetEffects sets the equalizer, the mono and the balance: heard at once.
func (e *Engine) SetEffects(fx Effects) {
	if fx.Spatial {
		WarmSpatial(e.rate) // the fit, while the sound plays on
	}
	if fx.Vinyl {
		WarmVinyl(e.rate)
	}
	e.mu.Lock()
	e.fx.set(fx, float64(e.rate))
	e.mu.Unlock()
}

// SetCrossfade sets how long the end of a track and the start of the next
// are heard together, 0 for none: from the track decoded next.
func (e *Engine) SetCrossfade(d time.Duration) {
	e.mu.Lock()
	e.xfade = int(d.Seconds() * float64(e.rate))
	e.mu.Unlock()
}

// SetNormalize turns on the gain of tracks, from the track decoded next;
// level is added to the gain of each, in dB, for every song to play
// louder or quieter than the server's measure makes them.
func (e *Engine) SetNormalize(on bool, level float64) {
	e.mu.Lock()
	e.normalize, e.level = on, level
	e.mu.Unlock()
}

// limiterCeiling is the level the limiter keeps a track under when its
// gain would take it over full scale, and limiterRelease how much of the
// way back to no limiting each frame after goes: about a fifth of a
// second at 44.1 kHz.
const (
	limiterCeiling = 0.97
	limiterRelease = 1.0 / 8000
)

// amplify applies a track's gain to frames of two samples. A gain over
// 1 can take peaks over full scale: those are turned down as they come
// and let back up slowly, which the ear takes better than clipping.
func (s *source) amplify(buf []float32) {
	if s.gain == 1 {
		return
	}
	if s.gain < 1 {
		for i, v := range buf {
			buf[i] = v * s.gain
		}
		return
	}
	limit := s.limit
	for i := 0; i+1 < len(buf); i += 2 {
		l, r := buf[i]*s.gain, buf[i+1]*s.gain
		peak := max(abs32(l), abs32(r))
		if want := limiterCeiling / peak; peak*limit > limiterCeiling {
			limit = want
		} else {
			limit += (1 - limit) * limiterRelease
		}
		buf[i], buf[i+1] = l*limit, r*limit
	}
	s.limit = limit
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// State returns what plays and where.
func (e *Engine) State() State {
	e.mu.Lock()
	defer e.mu.Unlock()
	st := State{Paused: e.paused}
	if len(e.segs) == 0 {
		return st
	}
	head := e.segs[0]
	st.TrackID, st.Duration = head.id, head.dur
	st.Run, st.Heard = head.run, head.played > 0
	if head.track.Elsewhere {
		st.Loaded = 1
	}
	pos := head.start + head.played
	if head.played > 0 {
		// What the device holds is not heard yet.
		pos -= int64(e.player.BufferedSize() / 8)
		pos = max(pos, head.start)
	}
	st.Position = time.Duration(float64(pos) / float64(e.rate) * float64(time.Second))
	if st.Duration > 0 && st.Position > st.Duration {
		st.Position = st.Duration
	}
	st.Buffering = !e.paused && head.queued == 0 && !head.final
	if head.file != nil {
		have, size, done := head.file.Progress()
		switch {
		case done:
			st.Loaded = 1
		case size > 0:
			st.Loaded = float64(have) / float64(size)
		}
	}
	return st
}

// Heard returns how much of track, the one set with SetNext, has been
// heard as the crossfade brings it in under the end of the track playing:
// 0 before the crossfade begins. Played from there, the track goes on
// without its opening heard twice.
func (e *Engine) Heard(track *Track) time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	if track == nil || len(e.segs) == 0 {
		return 0
	}
	head := e.segs[0]
	if head.into != track {
		return 0
	}
	// The crossfade's frames are the last of the segment: those still in
	// the ring, or held by the device, are not heard yet.
	unheard := int64(head.queued) + int64(e.player.BufferedSize()/8)
	heard := min(head.mixed, int64(head.zone)-unheard)
	if heard <= 0 {
		return 0
	}
	return time.Duration(float64(heard) / float64(e.rate) * float64(time.Second))
}

// Close stops the engine.
func (e *Engine) Close() {
	e.mu.Lock()
	e.closed = true
	e.gen++
	e.interrupt()
	e.cond.Broadcast()
	e.mu.Unlock()
	e.player.Pause()
}

func (e *Engine) frames(d time.Duration) int64 {
	return int64(d.Seconds() * float64(e.rate))
}

// deviceReader is the engine as the device reads it.
type deviceReader struct{ e *Engine }

func (r deviceReader) Read(p []byte) (int, error) { return r.e.read(p) }

// Seek is the device's way of dropping its buffer, which Player.Seek
// needs of its source.
func (r deviceReader) Seek(offset int64, whence int) (int64, error) { return 0, nil }

// read gives the device its samples. It never waits: the ring is filled
// by the pump, and silence stands in for what is not there yet. Playing as
// from a record, the stylus is told where each frame is in its groove, and
// plays the stretches of groove without music between: the lead-in where
// the needle drops, the run-out where a side ends.
func (e *Engine) read(p []byte) (int, error) {
	frames := len(p) / 8
	if frames == 0 {
		return 0, nil
	}
	out := unsafe.Slice((*float32)(unsafe.Pointer(&p[0])), 2*frames)
	n := 0
	e.mu.Lock()
	v := e.fx.vin
	for n < frames {
		if v != nil && v.holding() {
			n += v.hold(out[2*n : 2*frames])
			continue
		}
		if len(e.segs) == 0 {
			break
		}
		seg := e.segs[0]
		if seg.queued == 0 {
			if !seg.final {
				break // the pump is behind
			}
			if len(e.segs) == 1 {
				if e.ended {
					if v != nil && v.leave(seg, nil) {
						continue // the run-out first
					}
					e.segs = nil
					e.emit(Event{Kind: Ended, TrackID: seg.id})
				}
				break
			}
			if v != nil && v.leave(seg, e.segs[1]) {
				continue // the side ends, or the record changes
			}
			e.segs = e.segs[1:]
			e.emit(Event{Kind: TrackChanged, TrackID: e.segs[0].id})
			continue
		}
		if v != nil && v.enter(seg) {
			continue // the needle drops first
		}
		k := min(frames-n, seg.queued, ringFrames-e.rhead)
		copy(out[2*n:2*(n+k)], e.ring[2*e.rhead:2*(e.rhead+k)])
		if v != nil {
			v.play(out[2*n:2*(n+k)], seg, seg.start+seg.played)
		}
		e.rhead = (e.rhead + k) % ringFrames
		e.rlen -= k
		seg.queued -= k
		seg.played += int64(k)
		n += k
	}
	e.fx.process(out[:2*n])
	e.cond.Broadcast()
	e.mu.Unlock()
	clear(out[2*n:])
	return len(p), nil
}

// pump decodes into the ring, on its own goroutine, which alone waits
// for downloads.
func (e *Engine) pump() {
	var cur, nxt *source
	in := make([]float32, 2*4096)
	var out []float32
	for {
		e.mu.Lock()
		var (
			load     *loadReq
			seek     bool
			seekTo   time.Duration
			openNext *Track
			decode   bool
		)
		for {
			if e.closed {
				e.mu.Unlock()
				cur.close()
				nxt.close()
				return
			}
			if e.load != nil {
				load, e.load = e.load, nil
				e.loading = load
				break
			}
			if e.seekSet {
				seek, seekTo, e.seekSet = true, e.seekTo, false
				break
			}
			if nxt != nil && e.next != nxt.track {
				// The track that was to follow no longer does.
				nxt.close()
				nxt, e.nextFile = nil, nil
				continue
			}
			playing := cur != nil && cur.seg != nil && len(e.segs) > 0
			if playing && e.next != nil && !e.nextTaken && nxt == nil {
				openNext, e.nextTaken = e.next, true
				break
			}
			if playing && cur.eof && nxt != nil {
				// The next track begins where this one ended.
				cur.close()
				cur, nxt = nxt, nil
				e.next, e.nextFile = nil, nil
				e.runs++
				cur.seg = &segment{id: cur.track.ID, run: e.runs, track: cur.track, groove: cur.track.Groove, dur: cur.track.Duration, file: cur.file, start: cur.consumed}
				e.segs = append(e.segs, cur.seg)
				e.pumpFile = cur.file
				continue
			}
			if playing && cur.eof && e.next == nil && !e.ended {
				e.ended = true // Read tells once the ring is empty
			}
			if playing && !cur.eof && !cur.broken && ringFrames-e.rlen >= cur.need {
				decode = true
				break
			}
			e.cond.Wait()
		}
		gen := e.gen
		normalize := e.normalize
		level := e.level
		xf := e.xfade
		e.mu.Unlock()

		switch {
		case load != nil:
			cur.close()
			nxt.close()
			cur, nxt = nil, nil
			var src *source
			var err error
			if load.track != nil {
				if src, err = e.open(load.track, gen, normalize, level); err == nil && load.at > 0 {
					if err = e.seekSource(src, load.at); err != nil {
						src.close()
						src = nil
					}
				}
			}
			e.mu.Lock()
			e.loading = nil
			if src != nil && e.gen == gen && len(e.segs) > 0 {
				src.seg = e.segs[0]
				src.seg.file = src.file
				if n := src.dec.Len(); n > 0 && src.seg.dur == 0 {
					src.seg.dur = time.Duration(float64(n) / float64(src.dec.SampleRate()) * float64(time.Second))
				}
			}
			e.mu.Unlock()
			cur = src
			if err != nil {
				e.fail(load.track.ID, gen, err)
			}

		case seek:
			nxt.close()
			nxt = nil
			if cur == nil {
				continue
			}
			if cur.file != nil {
				cur.file.Resume()
			}
			if err := e.seekSource(cur, seekTo); err != nil {
				e.fail(cur.track.ID, gen, err)
				continue
			}
			cur.eof = false
			e.mu.Lock()
			e.nextFile = nil
			if e.gen == gen && len(e.segs) > 0 {
				cur.seg = e.segs[0]
			}
			e.mu.Unlock()

		case openNext != nil:
			src, err := e.openNext(openNext, gen, normalize, level)
			e.mu.Lock()
			switch {
			case err != nil:
				// It fails again, and tells, when its turn to play
				// comes: this track simply ends.
				if e.next == openNext && !errors.Is(err, ErrAborted) {
					e.next = nil
				}
			case e.gen == gen && e.next == openNext:
				nxt, src = src, nil
			}
			e.mu.Unlock()
			src.close()

		case decode:
			out = out[:0]
			var eof bool
			if len(cur.pend) > 0 {
				// What a crossfade left of this track's start goes first, in
				// the pieces the ring has room for: more would be lost.
				n := min(len(cur.pend)/2, cur.need)
				out = append(out, cur.pend[:2*n]...)
				cur.pend = cur.pend[:copy(cur.pend, cur.pend[2*n:])]
				eof = len(cur.pend) == 0 && cur.done
			} else {
				var err error
				out, eof, err = cur.step(in, out)
				if err != nil {
					if errors.Is(err, ErrAborted) {
						continue // a new request waits
					}
					cur.broken = true
					e.fail(cur.track.ID, gen, err)
					continue
				}
				if xf > 0 {
					out = e.fadeInto(cur, nxt, in, out, xf)
				}
			}
			e.mu.Lock()
			if e.gen == gen && cur.seg != nil {
				e.push(out, cur.seg)
				if nxt != nil && cur.zonePos > 0 {
					cur.seg.into, cur.seg.mixed, cur.seg.zone = nxt.track, nxt.consumed, cur.zonePos
				}
				if eof {
					cur.eof = true
					cur.seg.final = true
				}
			}
			e.mu.Unlock()
		}
	}
}

// fadeInto mixes the start of the track that follows into the end of cur,
// as the last frames of cur are given to the ring: cur goes down and the
// next comes up, with the same power in all. It begins when what is left of
// cur is no more than xf frames, and not at all when cur's length is not
// known, there is no next track, or the next is not to be faded into.
func (e *Engine) fadeInto(cur, nxt *source, in, out []float32, xf int) []float32 {
	frames := len(out) / 2
	if cur.zoneLen == 0 {
		left := cur.leftOut(e.rate)
		if left < 0 || nxt == nil || nxt.track.NoFade || nxt.track.Elsewhere || cur.track.Elsewhere || left+frames > xf {
			return out
		}
		cur.zoneLen = max(left+frames, 1)
	}
	if frames == 0 {
		return out
	}
	var mine []float32
	if nxt != nil {
		for len(nxt.pend) < 2*frames && !nxt.done {
			var err error
			if nxt.pend, _, err = nxt.step(in, nxt.pend); err != nil {
				break // it fails again, and tells, when its turn comes
			}
		}
		mine = nxt.pend
	}
	used := 0
	for i := 0; i < frames; i++ {
		t := math.Min(float64(cur.zonePos+i)/float64(cur.zoneLen), 1)
		down, up := float32(math.Cos(t*math.Pi/2)), float32(math.Sin(t*math.Pi/2))
		l, r := out[2*i]*down, out[2*i+1]*down
		if 2*i+1 < len(mine) {
			l, r = l+mine[2*i]*up, r+mine[2*i+1]*up
			used = i + 1
		}
		out[2*i], out[2*i+1] = clamp1(l), clamp1(r)
	}
	if nxt != nil {
		nxt.pend = nxt.pend[:copy(nxt.pend, nxt.pend[2*used:])]
		nxt.consumed += int64(used)
	}
	cur.zonePos += frames
	return out
}

func clamp1(v float32) float32 {
	return max(-1, min(1, v))
}

// push appends frames of seg to the ring, which has room for them.
func (e *Engine) push(samples []float32, seg *segment) {
	frames := len(samples) / 2
	for done := 0; done < frames; {
		tail := (e.rhead + e.rlen) % ringFrames
		k := min(frames-done, ringFrames-tail, ringFrames-e.rlen)
		if k <= 0 {
			break
		}
		copy(e.ring[2*tail:2*(tail+k)], samples[2*done:2*(done+k)])
		e.rlen += k
		done += k
		seg.queued += k
	}
}

// open opens a track for the pump, which registers its file so that a new
// request can interrupt its reads.
func (e *Engine) open(t *Track, gen uint64, normalize bool, level float64) (*source, error) {
	if t.Elsewhere {
		e.mu.Lock()
		e.pumpFile = nil
		e.mu.Unlock()
		return e.newSource(t, nil, false, 0)
	}
	f, err := t.Open()
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	if e.gen != gen {
		e.mu.Unlock()
		f.Close()
		return nil, ErrAborted
	}
	e.pumpFile = f
	e.mu.Unlock()
	return e.newSource(t, f, normalize, level)
}

// openNext opens the track to play after the current one.
func (e *Engine) openNext(t *Track, gen uint64, normalize bool, level float64) (*source, error) {
	if t.Elsewhere {
		return e.newSource(t, nil, false, 0)
	}
	f, err := t.Open()
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	if e.gen != gen {
		e.mu.Unlock()
		f.Close()
		return nil, ErrAborted
	}
	e.nextFile = f
	e.mu.Unlock()
	return e.newSource(t, f, normalize, level)
}

func (e *Engine) newSource(t *Track, f *File, normalize bool, level float64) (*source, error) {
	var dec decoder
	var err error
	if t.Elsewhere {
		if dec, err = newQuiet(e.rate, t.Duration); err != nil {
			return nil, err
		}
	} else if dec, err = openDecoder(f, t.Duration.Seconds()); err != nil {
		f.Close()
		return nil, err
	}
	src := &source{track: t, file: f, dec: dec, gain: 1, limit: 1, total: dec.Len()}
	src.rs = newResampler(dec.SampleRate(), e.rate)
	// One read of the decoder is 4096 frames at its rate, and the
	// resampler's tail at the end of the track.
	src.need = int(4096*float64(e.rate)/float64(dec.SampleRate())) + 256
	if src.need > ringFrames {
		f.Close()
		return nil, fmt.Errorf("audio: a sample rate of %d Hz is too low to play", dec.SampleRate())
	}
	// A track the server has not measured plays as it is: there is no
	// telling how loud it is.
	if normalize && t.GainDB != 0 {
		src.gain = float32(math.Pow(10, (t.GainDB+level)/20))
	}
	return src, nil
}

func (e *Engine) seekSource(src *source, to time.Duration) error {
	if err := src.dec.SeekFrame(int64(to.Seconds() * float64(src.dec.SampleRate()))); err != nil {
		return err
	}
	if src.rs != nil {
		src.rs.reset()
	}
	// Where the track is now, and no crossfade begun.
	src.read = int64(to.Seconds() * float64(src.dec.SampleRate()))
	src.zoneLen, src.zonePos, src.pend, src.done = 0, 0, src.pend[:0], false
	src.broken = false
	return nil
}

// fail tells that a track could not play, unless a newer request made it
// moot.
func (e *Engine) fail(id string, gen uint64, err error) {
	if errors.Is(err, ErrAborted) {
		return
	}
	e.mu.Lock()
	current := e.gen == gen
	e.mu.Unlock()
	if current {
		e.emit(Event{Kind: Failed, TrackID: id, Err: err})
	}
}
