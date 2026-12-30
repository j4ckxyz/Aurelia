package jam

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"aurelia/internal/jam/jamtest"
)

// A host reached through a relay: a guest joins it there, with its code,
// and plays its songs through it; the relay's own address vouches for
// nobody, as a relay on the tailnet would for whoever came through it.
func TestRelayJoin(t *testing.T) {
	relay := &jamtest.Relay{Key: "the-relay-key-here"}
	rs := httptest.NewServer(relay)
	defer rs.Close()
	var asked sync.Mutex
	var requests []Request
	h := newHost(t, func(h *Host) {
		h.Identify = func(_ context.Context, remote string) *Peer {
			if remote == "relay" {
				return nil
			}
			return &Peer{User: "Ada", Device: "Studio", Mine: true}
		}
		h.OnRequest = func(r Request) {
			asked.Lock()
			requests = append(requests, r)
			asked.Unlock()
			h.Deny(r.ID)
		}
		h.Media = func(ctx context.Context, key string) (io.ReadCloser, int64, error) {
			return io.NopCloser(strings.NewReader("the song " + key)), -1, nil
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	addrs := make(chan string, 4)
	go h.ServeRelay(ctx, rs.URL+"/", "wrong-key-wrong-key", func(addr string, err error) {
		if addr != "" {
			t.Error("a wrong key is let in")
		}
		var re *RelayError
		if err != nil && (!asErr(err, &re) || re.Status != http.StatusUnauthorized) {
			t.Errorf("the refusal: %v", err)
		}
		addrs <- ""
	})
	if <-addrs != "" {
		t.Fatal("a wrong key")
	}
	cancel()
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	go h.ServeRelay(ctx, rs.URL, relay.Key, func(addr string, err error) { addrs <- addr })
	via := <-addrs
	if !strings.HasPrefix(via, rs.URL+"/v2/r/") || !IsRelayAddr(via) || !strings.Contains(via, "#") {
		t.Fatalf("the Jam is at %q", via)
	}
	// The invite has the secret, which the relay is never told.
	secret := relaySecret(via)
	if len(secret) != 32 || strings.Contains(relay.Asked(), secret) {
		t.Fatalf("the secret %q; the relay was asked %s", secret, relay.Asked())
	}
	// Without it the host is asked, whatever else is known: though the
	// relay's address is one Identify knows, and with the code, which the
	// relay has too.
	found, err := LookupRelay(context.Background(), rs.URL, "k7q x4r")
	if err != nil || found != strings.TrimSuffix(via, "."+secret) {
		t.Fatalf("looked up: %q %v", found, err)
	}
	for i, hello := range []Hello{{Name: "Bo"}, {Name: "Bo", Code: h.Code()}, {Name: "Bo", Code: h.Code(), Secret: strings.Repeat("0", 32)}} {
		if _, err := Join(context.Background(), found, hello, Handlers{}); err == nil {
			t.Fatalf("in through the relay without the secret: %+v", hello)
		}
		asked.Lock()
		if len(requests) != i+1 || requests[i].Peer != nil {
			t.Errorf("asked: %+v", requests)
		}
		asked.Unlock()
	}
	// With it.
	g, err := Join(context.Background(), via, Hello{Name: "Bo", Code: h.Code()}, Handlers{})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Leave()
	waitFor(t, "Bo in", func() bool { return len(h.Members()) == 1 })
	resp, err := client.Get(g.MediaURL("srvA/s1"))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "the song srvA/s1" {
		t.Errorf("the song through the relay: %q", b)
	}
	// An address without the fingerprint has it from the relay, and the
	// host, who is asked, says no.
	bare, _, _ := strings.Cut(via, "#")
	var denied *ErrDenied
	if _, err := Join(context.Background(), bare, Hello{Name: "Cy", Code: h.Code()}, Handlers{}); !errors.As(err, &denied) {
		t.Fatalf("without the fingerprint: %v", err)
	}
	// With another's fingerprint, the host is not who answers: nothing is
	// said to it, not even the code.
	other := bare + "#" + strings.Repeat("A", 43)
	if _, err := Join(context.Background(), other, Hello{Name: "Di", Code: h.Code()}, Handlers{}); err == nil || !strings.Contains(err.Error(), ErrNotHost.Error()) {
		t.Errorf("another's fingerprint: %v", err)
	}
	// A relay that answers as the host, which it is not.
	relay.SetEvil(func(conn net.Conn) {
		cert, _ := newCert()
		tc := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{*cert}})
		tc.Handshake()
		tc.Close()
	})
	if _, err := Join(context.Background(), via, Hello{Name: "Ed", Code: h.Code()}, Handlers{}); err == nil || !strings.Contains(err.Error(), ErrNotHost.Error()) {
		t.Errorf("a relay as the host: %v", err)
	}
}

func asErr(err error, target **RelayError) bool {
	re, ok := err.(*RelayError)
	if ok {
		*target = re
	}
	return ok
}

// An invite names the relay too; what was typed, pasted or followed is
// read back.
func TestParseTarget(t *testing.T) {
	via := "https://relay.example.com/v2/r/0123456789abcdef0123456789abcdef#" + strings.Repeat("A", 43)
	inv := InviteVia("192.168.1.20:47475", "K7QX4R", via)
	secret := via + "." + strings.Repeat("0", 32)
	cases := []struct {
		in   string
		want Target
		ok   bool
	}{
		{inv, Target{Addr: "192.168.1.20:47475", Via: via, Code: "K7QX4R"}, true},
		{InviteVia("192.168.1.20:47475", "K7QX4R", secret), Target{Addr: "192.168.1.20:47475", Via: secret, Code: "K7QX4R"}, true},
		{InviteVia("192.168.1.20:47475", "K7QX4R", via+".short"), Target{Addr: "192.168.1.20:47475", Code: "K7QX4R"}, true},
		{Invite("192.168.1.20:47475", "K7QX4R"), Target{Addr: "192.168.1.20:47475", Code: "K7QX4R"}, true},
		{via + " k7q x4r", Target{Via: via, Code: "K7QX4R"}, true},
		{"K7Q X4R", Target{Code: "K7QX4R"}, true},
		{inv[:strings.Index(inv, "?via=")] + "?via=javascript%3Aalert", Target{Addr: "192.168.1.20:47475", Code: "K7QX4R"}, true},
		{inv[:strings.Index(inv, "?via=")] + "?via=" + url.QueryEscape("https://relay.example.com/v2/r/0123#x"), Target{Addr: "192.168.1.20:47475", Code: "K7QX4R"}, true},
		{"https://example.com/not-a-jam K7QX4R", Target{}, false},
	}
	for _, c := range cases {
		got, ok := ParseTarget(c.in)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("%q: %+v %v; want %+v %v", c.in, got, ok, c.want, c.ok)
		}
	}
}
