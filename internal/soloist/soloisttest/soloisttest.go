// Package soloisttest is a stand-in for Spotify Soloist, for tests: it
// takes the orders of its WebSocket API and tells what Soloist would, but
// plays nothing.
package soloisttest

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// Server is the stand-in. Its fields are set before it is connected to.
type Server struct {
	// Delay is how long a song takes to begin, or a seek to land.
	Delay time.Duration
	// Length is how long its songs are.
	Length time.Duration
	// Refuse has it answer the order to play these with an error.
	Refuse map[string]bool

	mu       sync.Mutex
	loggedIn bool
	status   string
	uri      string
	pos      time.Duration
	at       time.Time
	volume   int
	heard    []string // the orders taken
	loud     []string // the songs that played with the volume up
	conns    map[*websocket.Conn]context.Context
	gen      int
	http     *httptest.Server
}

// New is a stand-in that is signed in to, and listens.
func New() *Server {
	s := &Server{Delay: 30 * time.Millisecond, Length: 3 * time.Minute, loggedIn: true, status: "idle"}
	s.http = httptest.NewServer(s)
	return s
}

// Addr is where it listens.
func (s *Server) Addr() string { return s.http.Listener.Addr().String() }

// Close ends it.
func (s *Server) Close() {
	s.mu.Lock()
	for c := range s.conns {
		c.CloseNow()
	}
	s.mu.Unlock()
	s.http.Close()
}

// Heard returns the orders it took so far, and forgets them.
func (s *Server) Heard() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.heard
	s.heard = nil
	return h
}

// Doing returns what it does.
func (s *Server) Doing() (uri, status string, pos time.Duration, volume int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.uri, s.status, s.now(), s.volume
}

// Press does what the user does in Spotify's own app: an order Aurelia
// did not send.
func (s *Server) Press(command string) { s.take(order{Command: command}, nil) }

// PressVolume sets the volume from Spotify's own app.
func (s *Server) PressVolume(v int) { s.take(order{Command: "set_volume", Volume: v}, nil) }

// LogIn signs it in, as choosing it in Spotify's app does, or out.
func (s *Server) LogIn(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loggedIn = on
	s.tell(s.auth())
}

type order struct {
	Command  string `json:"command"`
	URI      string `json:"uri"`
	Position int64  `json:"position_ms"`
	Volume   int    `json:"volume"`
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	ctx := r.Context()
	s.mu.Lock()
	if s.conns == nil {
		s.conns = map[*websocket.Conn]context.Context{}
	}
	s.conns[c] = ctx
	send(ctx, c, s.auth())
	if s.loggedIn {
		send(ctx, c, s.state())
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.conns, c)
		s.mu.Unlock()
	}()
	for {
		_, b, err := c.Read(ctx)
		if err != nil {
			return
		}
		var o order
		if json.Unmarshal(b, &o) == nil {
			s.take(o, func(v any) { send(ctx, c, v) })
		}
	}
}

func send(ctx context.Context, c *websocket.Conn, v any) {
	b, _ := json.Marshal(v)
	c.Write(ctx, websocket.MessageText, b)
}

func (s *Server) tell(v any) {
	for c, ctx := range s.conns {
		send(ctx, c, v)
	}
}

func (s *Server) auth() any {
	return map[string]any{"type": "auth_state", "logged_in": s.loggedIn, "is_active": s.loggedIn, "device_name": "stand-in"}
}

func (s *Server) now() time.Duration {
	if s.status != "playing" {
		return s.pos
	}
	return min(s.pos+time.Since(s.at), s.Length)
}

func (s *Server) position() map[string]any {
	speed := 0.0
	if s.status == "playing" {
		speed = 1
	}
	return map[string]any{"position_ms": s.now().Milliseconds(), "timestamp_ms": time.Now().UnixMilli(), "speed": speed}
}

func (s *Server) state() any {
	return map[string]any{
		"type": "playback_state", "status": s.status, "volume": s.volume, "is_active": true, "position": s.position(),
		"item": map[string]any{"uri": s.uri, "decorations": map[string]any{"playback": map[string]any{"duration_ms": s.Length.Milliseconds()}}},
	}
}

// begin plays from a place once the delay is over.
func (s *Server) begin(uri string, pos time.Duration) {
	s.gen++
	gen := s.gen
	s.pos, s.at = s.now(), time.Now()
	if uri != s.uri {
		s.pos = pos
	}
	s.uri, s.status = uri, "buffering"
	s.tell(s.state())
	time.AfterFunc(s.Delay, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.gen != gen {
			return
		}
		s.status, s.pos, s.at = "playing", pos, time.Now()
		if s.volume > 0 {
			s.loud = append(s.loud, uri+"@"+pos.Round(time.Second).String())
		}
		s.tell(s.state())
		s.end(gen)
	})
}

// end goes on to a song of Spotify's own choice where the one playing
// ends, as autoplay does.
func (s *Server) end(gen int) {
	time.AfterFunc(s.Length-s.now(), func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.gen == gen && s.status == "playing" {
			s.begin("spotify:track:autoplay", 0)
		}
	})
}

// Loud returns the songs that began with the volume up, and where.
func (s *Server) Loud() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loud
}

func (s *Server) take(o order, reply func(any)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	what := o.Command
	switch what {
	case "play":
		if o.URI != "" {
			what += " " + o.URI
		}
	case "seek":
		what += " " + strconv.FormatInt(o.Position, 10)
	case "set_volume":
		what += " " + strconv.Itoa(o.Volume)
	}
	if reply == nil {
		reply = func(any) {}
	} else {
		s.heard = append(s.heard, what)
	}
	if !s.loggedIn {
		reply(map[string]any{"type": "error", "message": "command requires authentication"})
		return
	}
	reply(map[string]any{"type": "command_result", "command": o.Command})
	switch o.Command {
	case "play":
		switch {
		case s.Refuse[o.URI]:
			reply(map[string]any{"type": "error", "message": "cannot play this"})
		case o.URI != "":
			s.uri = ""
			s.begin(o.URI, 0)
		case s.status != "playing" && s.uri != "":
			s.status, s.at = "playing", time.Now()
			s.gen++
			s.tell(s.state())
			s.end(s.gen)
		}
	case "pause":
		if s.status == "playing" || s.status == "buffering" {
			s.pos, s.status = s.now(), "paused"
			s.gen++
			s.tell(map[string]any{"type": "playback_changed", "status": "paused"})
			s.tell(map[string]any{"type": "position_sync", "position": s.position()})
		}
	case "seek":
		to := time.Duration(o.Position) * time.Millisecond
		if s.status == "paused" {
			s.pos = to
			s.tell(map[string]any{"type": "position_sync", "position": s.position()})
			return
		}
		s.begin(s.uri, to)
	case "set_volume":
		s.volume = o.Volume
		s.tell(map[string]any{"type": "volume_changed", "volume": s.volume})
	}
}

// Main is Soloist's program, for a test's own program to stand in for it:
// it takes the arguments Aurelia gives, and returns the exit code. The key
// "expired" makes it a build too old, and "wrong" is not taken.
func Main(args []string) int {
	flag := func(name string) string {
		for i, a := range args {
			if a == name && i+1 < len(args) {
				return args[i+1]
			}
		}
		return ""
	}
	data := flag("--data-dir")
	if len(args) > 0 && args[0] == "--version" {
		fmt.Println("soloist 9.8.7 build 1 (stand-in)")
		return 0
	}
	if len(args) > 0 && args[0] == "setup-api-key" {
		key, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if os.WriteFile(filepath.Join(data, "key"), []byte(strings.TrimSpace(key)), 0o600) != nil {
			return 1
		}
		return 0
	}
	key, err := os.ReadFile(filepath.Join(data, "key"))
	if err != nil || flag("--device-name") == "" {
		fmt.Println("Error: no API key")
		return 1
	}
	if string(key) == "expired" {
		return 10
	}
	fmt.Println("client expires in 42 days")
	l, err := net.Listen("tcp", flag("--ws"))
	if err != nil {
		return 1
	}
	s := &Server{Delay: 30 * time.Millisecond, Length: 3 * time.Minute, status: "idle", loggedIn: string(key) != "wrong"}
	s.volume, _ = strconv.Atoi(flag("--initial-volume"))
	go http.Serve(l, s)
	host, port, _ := net.SplitHostPort(l.Addr().String())
	for f, v := range map[string]string{"soloist.pid": strconv.Itoa(os.Getpid()), "ws.addr": host, "ws.port": port} {
		os.WriteFile(filepath.Join(data, f), []byte(v), 0o600)
	}
	if string(key) == "wrong" {
		fmt.Println("login failed: make sure the API key is valid")
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	<-stop
	for _, f := range []string{"soloist.pid", "ws.addr", "ws.port"} {
		os.Remove(filepath.Join(data, f))
	}
	return 0
}
