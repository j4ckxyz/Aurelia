// Package networktest has servers and proxies for tests of the network.
package networktest

import (
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// Blocked is a server's name that this network does not resolve, as on a
// network that blocks it.
const Blocked = "music.blocked.test"

// Jellyfin answers what signing in asks.
func Jellyfin(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/System/Info/Public":
			json.NewEncoder(w).Encode(map[string]string{"ServerName": "Home", "Id": "srv", "Version": "10.11"})
		case "/Users/AuthenticateByName":
			var in struct{ Username, Pw string }
			json.NewDecoder(r.Body).Decode(&in)
			if in.Pw != "secret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"AccessToken": "token", "ServerId": "srv", "User": map[string]string{"Name": in.Username, "Id": "u"}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// Proxy is a proxy that knows where the blocked server is, and notes
// what it is asked; secure, it is spoken to over TLS.
func Proxy(t *testing.T, target string, secure bool) (address string, asked func() []string) {
	t.Helper()
	var mu sync.Mutex
	var log []string
	direct := &http.Transport{Proxy: nil}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		log = append(log, r.Method+" "+r.RequestURI)
		if auth := r.Header.Get("Proxy-Authorization"); auth != "" {
			LastProxyAuth = auth
		}
		mu.Unlock()
		if r.Method == http.MethodConnect {
			// A tunnel: the proxy passes bytes it cannot read.
			up, err := net.Dial("tcp", target)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				up.Close()
				return
			}
			conn.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n"))
			go func() { io.Copy(up, conn); up.Close() }()
			go func() { io.Copy(conn, up); conn.Close() }()
			return
		}
		if r.URL.Hostname() != Blocked {
			http.Error(w, "unknown host", http.StatusBadGateway)
			return
		}
		out := r.Clone(r.Context())
		out.RequestURI = ""
		out.URL.Host = target
		resp, err := direct.RoundTrip(out)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		w.WriteHeader(resp.StatusCode)
		io.Copy(w, resp.Body)
	}))
	if secure {
		srv.StartTLS() // with a certificate nobody vouches for
		LastProxyCert = srv.Certificate()
	} else {
		srv.Start()
	}
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(strings.TrimPrefix(srv.URL, "https://"), "http://"), func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), log...)
	}
}

// What the last proxy of a test was sent to sign in with, and the
// certificate of the last one that spoke TLS.
var (
	LastProxyAuth string
	LastProxyCert *x509.Certificate
)

// HTTPProxy is a proxy spoken to in the clear.
func HTTPProxy(t *testing.T, target string) (address string, asked func() []string) {
	return Proxy(t, target, false)
}

// SOCKSProxy is a SOCKS5 proxy that knows where the blocked server is,
// and notes the names it is asked for.
func SOCKSProxy(t *testing.T, target string) (address string, asked func() []string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	var mu sync.Mutex
	var names []string
	serve := func(conn net.Conn) {
		defer conn.Close()
		buf := make([]byte, 262)
		// The greeting: version, and the ways to sign in it offers.
		if _, err := io.ReadFull(conn, buf[:2]); err != nil || buf[0] != 5 {
			return
		}
		io.ReadFull(conn, buf[:buf[1]])
		conn.Write([]byte{5, 0}) // no sign-in
		// The request: connect to a name.
		if _, err := io.ReadFull(conn, buf[:4]); err != nil || buf[1] != 1 {
			return
		}
		if buf[3] != 3 { // not a name: the client resolved it itself
			conn.Write([]byte{5, 8, 0, 1, 0, 0, 0, 0, 0, 0})
			return
		}
		io.ReadFull(conn, buf[:1])
		n := int(buf[0])
		io.ReadFull(conn, buf[:n+2])
		name, port := string(buf[:n]), binary.BigEndian.Uint16(buf[n:])
		mu.Lock()
		names = append(names, name)
		mu.Unlock()
		_ = port
		if name != Blocked {
			conn.Write([]byte{5, 4, 0, 1, 0, 0, 0, 0, 0, 0})
			return
		}
		up, err := net.Dial("tcp", target)
		if err != nil {
			conn.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
			return
		}
		defer up.Close()
		conn.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
		go io.Copy(up, conn)
		io.Copy(conn, up)
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serve(conn)
		}
	}()
	return ln.Addr().String(), func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), names...)
	}
}
