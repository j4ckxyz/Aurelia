// Package soloist runs Spotify Soloist and tells it what to play.
//
// Soloist is Spotify's own player without a window, made for other
// programs to control: a device of Spotify Connect that takes orders on a
// WebSocket of this computer. It plays the songs itself, to the system's
// sound output. Each user downloads it from Spotify, whose terms do not
// let others hand it out, and has a key for it of their own, which takes
// Spotify Premium.
//
// https://developer.spotify.com/documentation/soloist
package soloist

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// Where the user gets what it takes, on Spotify's site.
const (
	DownloadPage = "https://developer.spotify.com/documentation/soloist/reference/downloads-and-updates"
	KeyPage      = "https://developer.spotify.com/dashboard/soloist"
)

var (
	// ErrExpired is of a build of Soloist too old to start: each works for
	// 90 days.
	ErrExpired = errors.New("this version of Soloist is too old: download the new one from Spotify")
	// ErrKey is of a key Spotify does not take.
	ErrKey = errors.New("Spotify did not take the key for Soloist")
)

// Config is how Soloist is started.
type Config struct {
	Exe string
	// Data is a directory of its own, for its key and the account it is
	// signed in to, and Cache one for the songs, of CacheMB at most.
	Data, Cache string
	CacheMB     int
	// Name is the device's in Spotify's apps.
	Name string
	// Volume is what it starts at, from 0 to 100.
	Volume int
	// Loudness is how loud it brings songs to: "off", "quiet", "normal"
	// or "loud".
	Loudness string
}

func (c Config) args() []string {
	return []string{
		"--device-name", c.Name, "--integrator-name", "aurelia",
		"--ws", "127.0.0.1:0",
		"--data-dir", c.Data, "--cache-dir", c.Cache, "--cache-size", strconv.Itoa(max(100, c.CacheMB)),
		"--initial-volume", strconv.Itoa(max(0, min(100, c.Volume))),
		"--volume-normalization", c.Loudness,
	}
}

// State is what Soloist said last.
type State struct {
	// LoggedIn tells that it is signed in to an account, which choosing it
	// once in Spotify's app does, and Active that it is where the account
	// plays now.
	LoggedIn, Active bool
	// Status is "idle", "playing", "paused" or "buffering", and URI what
	// it plays, Duration long, 0 when it has not said.
	Status   string
	URI      string
	Duration time.Duration
	// Position is where it was at At, and Speed how fast it goes on from
	// there: 0 for not at all.
	Position time.Duration
	At       time.Time
	Speed    float64
	// Moves counts the times it told where it is.
	Moves  int
	Volume int
	// Refused is the error it answered an order with last, the Refusals'th.
	Refused  string
	Refusals int
	// KeyBad tells that Spotify did not take the key.
	KeyBad bool
}

// Playing reports whether sound comes.
func (s *State) Playing() bool { return s.Status == "playing" && s.Speed > 0 }

// Now is where in the song it is by now.
func (s *State) Now(now time.Time) time.Duration {
	at := s.Position
	if s.Speed > 0 {
		at += time.Duration(float64(now.Sub(s.At)) * s.Speed)
	}
	if s.Duration > 0 {
		at = min(at, s.Duration)
	}
	return max(at, 0)
}

// Player is a Soloist that runs.
type Player struct {
	cmd    *exec.Cmd // nil when only dialed
	conn   *websocket.Conn
	cancel context.CancelFunc
	orders chan order
	done   chan struct{}
	notify func()

	mu   sync.Mutex
	st   State
	err  error
	days int
	last []string // the last lines it wrote
}

type order struct {
	Type     string `json:"type"`
	Command  string `json:"command"`
	URI      string `json:"uri,omitempty"`
	Position *int64 `json:"position_ms,omitempty"`
	Volume   *int   `json:"volume,omitempty"`
	Enabled  *bool  `json:"enabled,omitempty"`
}

// Start runs Soloist and connects to it. notify is told, on a goroutine
// of its own, that its state changed, or that it ended.
func Start(ctx context.Context, c Config, notify func()) (*Player, error) {
	for _, d := range []string{c.Data, c.Cache} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	os.Chmod(c.Data, 0o700) // the key and the sign-in are in it
	endStale(ctx, c.Data)

	cmd := exec.Command(c.Exe, c.args()...)
	cmd.Dir = c.Data
	hide(cmd)
	out, in := io.Pipe()
	cmd.Stdout, cmd.Stderr = in, in
	// It starts a program of its own that tells Spotify of crashes, which
	// may hold on to what it writes to a little longer.
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("Soloist did not start: %w", err)
	}
	p := &Player{cmd: cmd, notify: notify, orders: make(chan order, 64), done: make(chan struct{}), days: -1}
	exited, read := make(chan struct{}), make(chan struct{})
	go func() {
		p.read(out)
		close(read)
	}()
	go func() {
		werr := cmd.Wait()
		in.Close()
		<-read
		p.mu.Lock()
		if p.err == nil {
			p.err = p.ended(werr)
		}
		p.mu.Unlock()
		close(exited)
	}()

	addr, err := endpoint(ctx, c.Data, exited)
	if err == nil {
		err = p.dial(ctx, addr)
	}
	if err != nil {
		stop(cmd, exited)
		<-exited
		if ctx.Err() == nil {
			p.mu.Lock()
			err = p.err
			p.mu.Unlock()
		}
		return nil, err
	}
	go func() {
		// The process and the connection end together.
		select {
		case <-exited:
			p.cancel()
		case <-p.done:
			stop(cmd, exited)
			<-exited
		}
	}()
	return p, nil
}

// Dial connects to a Soloist that runs already.
func Dial(ctx context.Context, addr string, notify func()) (*Player, error) {
	p := &Player{notify: notify, orders: make(chan order, 64), done: make(chan struct{}), days: -1}
	if err := p.dial(ctx, addr); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *Player) dial(ctx context.Context, addr string) error {
	conn, _, err := websocket.Dial(ctx, "ws://"+addr, nil)
	if err != nil {
		return err
	}
	conn.SetReadLimit(4 << 20)
	p.conn = conn
	run, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	go p.write(run)
	go func() {
		p.listen(run)
		cancel()
		conn.CloseNow()
		close(p.done)
		p.notify()
	}()
	return nil
}

// endpoint waits for Soloist to say where it listens.
func endpoint(ctx context.Context, data string, exited <-chan struct{}) (string, error) {
	for {
		if addr := listening(data); addr != "" {
			return addr, nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-exited:
			return "", errors.New("Soloist ended as it started")
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// listening reads where the Soloist of a data directory listens, "" for
// nowhere.
func listening(data string) string {
	host, err1 := os.ReadFile(filepath.Join(data, "ws.addr"))
	port, err2 := os.ReadFile(filepath.Join(data, "ws.port"))
	n, err3 := strconv.Atoi(strings.TrimSpace(string(port)))
	ip := net.ParseIP(strings.TrimSpace(string(host)))
	if err1 != nil || err2 != nil || err3 != nil || n <= 0 || n > 65535 || ip == nil || !ip.IsLoopback() {
		return ""
	}
	return net.JoinHostPort(ip.String(), strconv.Itoa(n))
}

// endStale ends a Soloist that outlived the Aurelia that started it, and
// holds the data directory: one that answers where the directory says.
func endStale(ctx context.Context, data string) {
	addr := listening(data)
	if addr != "" {
		if c, err := net.DialTimeout("tcp", addr, 500*time.Millisecond); err == nil {
			c.Close()
			b, _ := os.ReadFile(filepath.Join(data, "soloist.pid"))
			if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && pid > 1 {
				if pr, err := os.FindProcess(pid); err == nil {
					pr.Kill()
					for i := 0; i < 50 && ctx.Err() == nil; i++ {
						c, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
						if err != nil {
							break
						}
						c.Close()
						time.Sleep(20 * time.Millisecond)
					}
				}
			}
		}
	}
	for _, f := range []string{"ws.addr", "ws.port", "soloist.pid"} {
		os.Remove(filepath.Join(data, f))
	}
}

var expires = regexp.MustCompile(`client expires in (\d+) days?`)

// read follows what Soloist writes of itself.
func (p *Player) read(r io.Reader) {
	in := bufio.NewScanner(r)
	in.Buffer(nil, 1<<20)
	for in.Scan() {
		line := in.Text()
		p.mu.Lock()
		if m := expires.FindStringSubmatch(line); m != nil {
			p.days, _ = strconv.Atoi(m[1])
		}
		bad := strings.Contains(line, "make sure the API key is valid")
		if bad {
			p.st.KeyBad = true
		}
		p.last = append(p.last, line)
		if len(p.last) > 5 {
			p.last = p.last[1:]
		}
		p.mu.Unlock()
		if bad {
			p.notify()
		}
	}
	io.Copy(io.Discard, r) // a line too long: Soloist must not wait to write
}

// ended is why Soloist ended.
func (p *Player) ended(err error) error {
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit) && exit.ExitCode() == 10:
		return ErrExpired
	case p.st.KeyBad:
		return ErrKey
	case len(p.last) > 0 && err != nil:
		return fmt.Errorf("Soloist ended: %s", p.last[len(p.last)-1])
	case err != nil:
		return fmt.Errorf("Soloist ended: %w", err)
	}
	return errors.New("Soloist ended")
}

// stop asks Soloist to end, and ends it when it does not.
func stop(cmd *exec.Cmd, exited <-chan struct{}) {
	interrupt(cmd.Process)
	select {
	case <-exited:
	case <-time.After(2 * time.Second):
		cmd.Process.Kill()
	}
}

// Close ends it, and waits for its end.
func (p *Player) Close() {
	p.cancel()
	<-p.done
	if p.cmd != nil {
		for i := 0; i < 150; i++ {
			p.mu.Lock()
			ended := p.err != nil
			p.mu.Unlock()
			if ended {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
}

// Closed reports whether it ended, and why.
func (p *Player) Closed() (bool, error) {
	select {
	case <-p.done:
		p.mu.Lock()
		defer p.mu.Unlock()
		return true, p.err
	default:
		return false, nil
	}
}

// Days is how many days this build of Soloist still works for, -1 when it
// has not said.
func (p *Player) Days() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.days
}

// State returns what it does.
func (p *Player) State() State {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.st
}

func (p *Player) send(o order) {
	o.Type = "command"
	select {
	case p.orders <- o:
	case <-p.done:
	default: // it takes no orders any more: its state tells
	}
}

// Play plays a song from its start, and Resume plays on.
func (p *Player) Play(uri string) { p.send(order{Command: "play", URI: uri}) }
func (p *Player) Resume()         { p.send(order{Command: "play"}) }
func (p *Player) Pause()          { p.send(order{Command: "pause"}) }

// Seek moves within the song.
func (p *Player) Seek(to time.Duration) {
	ms := max(0, to.Milliseconds())
	p.send(order{Command: "seek", Position: &ms})
}

// SetVolume sets the volume, from 0 to 100.
func (p *Player) SetVolume(v int) {
	v = max(0, min(100, v))
	p.send(order{Command: "set_volume", Volume: &v})
}

// Plain turns off shuffling and repeating, which are Aurelia's to do.
func (p *Player) Plain() {
	off := false
	for _, c := range []string{"set_shuffle", "set_repeat_track", "set_repeat_context"} {
		p.send(order{Command: c, Enabled: &off})
	}
}

func (p *Player) write(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case o := <-p.orders:
			b, err := json.Marshal(o)
			if err != nil {
				continue
			}
			wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err = p.conn.Write(wctx, websocket.MessageText, b)
			cancel()
			if err != nil {
				p.cancel()
				return
			}
		}
	}
}

// event is any of what Soloist tells.
type event struct {
	Type       string    `json:"type"`
	LoggedIn   bool      `json:"logged_in"`
	Active     *bool     `json:"is_active"`
	Status     string    `json:"status"`
	Item       *entity   `json:"item"`
	Position   *position `json:"position"`
	Volume     *int      `json:"volume"`
	Message    string    `json:"message"`
	DeviceName string    `json:"device_name"`
}

type entity struct {
	URI         string `json:"uri"`
	Decorations struct {
		Playback struct {
			Duration float64 `json:"duration_ms"`
		} `json:"playback"`
	} `json:"decorations"`
}

type position struct {
	Position float64 `json:"position_ms"`
	At       float64 `json:"timestamp_ms"`
	Speed    float64 `json:"speed"`
}

func (p *Player) listen(ctx context.Context) {
	for {
		_, b, err := p.conn.Read(ctx)
		if err != nil {
			return
		}
		var ev event
		if json.Unmarshal(b, &ev) != nil {
			continue
		}
		p.mu.Lock()
		p.st.take(&ev)
		p.mu.Unlock()
		p.notify()
	}
}

// take notes an event.
func (s *State) take(ev *event) {
	if ev.Active != nil {
		s.Active = *ev.Active
	}
	switch ev.Type {
	case "auth_state":
		s.LoggedIn = ev.LoggedIn
		if !ev.LoggedIn {
			s.Status, s.URI, s.Speed = "", "", 0
		} else {
			s.KeyBad = false
		}
	case "error":
		s.Refused = ev.Message
		s.Refusals++
		return
	case "playback_state", "playback_changed", "track_changed", "position_sync", "volume_changed":
	default:
		return // its other events are of its queue and options
	}
	if ev.Status != "" {
		s.Status = ev.Status
	}
	if ev.Item != nil {
		s.URI = ev.Item.URI
		s.Duration = time.Duration(ev.Item.Decorations.Playback.Duration * float64(time.Millisecond))
	}
	if ev.Volume != nil {
		s.Volume = *ev.Volume
	}
	if q := ev.Position; q != nil {
		s.Position = time.Duration(q.Position * float64(time.Millisecond))
		s.At = time.UnixMilli(int64(q.At))
		s.Speed = q.Speed
		s.Moves++
	}
}
