// Package jamtest has a relay for tests of Jams.
package jamtest

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"
)

// Relay is a relay as relay/ is, in little: one room, which the host's
// connection opens, and guests' tunnels to it, whose bytes it passes on.
// Evil answers tunnels in the host's place.
type Relay struct {
	Key  string // "" for one open to all
	Evil func(conn net.Conn)

	mu        sync.Mutex
	asked     string
	room, pin string
	sess      *yamux.Session
}

// Asked is the address the host registered at, as the relay sees it.
func (f *Relay) Asked() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.asked
}

// SetEvil sets Evil while the relay runs.
func (f *Relay) SetEvil(fn func(conn net.Conn)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Evil = fn
}

func (f *Relay) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/v2/host":
		if f.Key != "" && r.Header.Get("Authorization") != "Bearer "+f.Key {
			http.Error(w, "the relay's key is wrong", http.StatusUnauthorized)
			return
		}
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		cfg := yamux.DefaultConfig()
		cfg.LogOutput = io.Discard
		sess, _ := yamux.Client(websocket.NetConn(context.Background(), ws, websocket.MessageBinary), cfg)
		f.mu.Lock()
		f.asked = r.URL.String()
		f.room, f.pin, f.sess = r.URL.Query().Get("room"), r.URL.Query().Get("pin"), sess
		f.mu.Unlock()
	case r.URL.Path == "/v2/lookup":
		f.mu.Lock()
		room, pin := f.room, f.pin
		f.mu.Unlock()
		io.WriteString(w, `{"room":"`+room+`","pin":"`+pin+`"}`)
	case strings.HasPrefix(r.URL.Path, "/v2/r/"):
		f.mu.Lock()
		sess, room, evil := f.sess, f.room, f.Evil
		f.mu.Unlock()
		if sess == nil || r.URL.Path != "/v2/r/"+room {
			http.Error(w, "no Jam is here", http.StatusNotFound)
			return
		}
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		conn := websocket.NetConn(context.Background(), ws, websocket.MessageBinary)
		defer conn.Close()
		if evil != nil {
			evil(conn)
			return
		}
		stream, err := sess.Open()
		if err != nil {
			return
		}
		defer stream.Close()
		go io.Copy(stream, conn)
		io.Copy(conn, stream)
	default:
		http.NotFound(w, r)
	}
}
