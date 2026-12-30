package network

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"aurelia/internal/jellyfin"
	"aurelia/internal/network/networktest"
)

func TestParseProxy(t *testing.T) {
	for in, want := range map[string]string{
		"":                                 "",
		"  ":                               "",
		"socks5://10.0.0.5:1080":           "socks5://10.0.0.5:1080",
		"SOCKS5://Proxy.Example:1080/":     "socks5://Proxy.Example:1080",
		"socks5h://proxy.example:1080":     "socks5h://proxy.example:1080",
		"proxy.example:8080":               "http://proxy.example:8080",
		"http://user:secret@proxy.ex:3128": "http://user:secret@proxy.ex:3128",
		"https://proxy.example:443/path?x": "https://proxy.example:443",
	} {
		u, _, err := ParseProxy(in)
		got := ""
		if u != nil {
			got = u.String()
		}
		if err != nil || got != want {
			t.Errorf("parseProxy(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"socks4://host:1080", "ftp://host:21", "http://host", "host", "http://:8080", "socks5://"} {
		if u, _, err := ParseProxy(bad); err == nil {
			t.Errorf("parseProxy(%q) = %v, and no error", bad, u)
		}
	}
	for host, want := range map[string]bool{"localhost": true, "127.0.0.1": true, "192.168.1.20": true, "10.1.2.3": true, "::1": true,
		"music.example.com": false, "8.8.8.8": false, "jellyfin.local": false,
		// A tailnet's, which only Tailscale reaches: never through a proxy.
		"100.101.102.103": true, "fd7a:115c:a1e0::ca01:f51e": true, "studio.tail1234.ts.net": true, "studio.tail1234.ts.net.": true,
		"100.128.0.1": false, "ts.net.example.com": false} {
		if got := local(host); got != want {
			t.Errorf("local(%q) = %v", host, got)
		}
	}
}

// A proxy at https:// that vouches for itself is taken by its
// fingerprint, as aurelia-proxy gives it, and by nothing else; servers
// are checked as ever.
func TestPinnedProxy(t *testing.T) {
	server := networktest.Jellyfin(t)
	addr, asked := networktest.Proxy(t, strings.TrimPrefix(server.URL, "http://"), true)
	sum := sha256.Sum256(networktest.LastProxyCert.RawSubjectPublicKeyInfo)
	pin := base64.RawURLEncoding.EncodeToString(sum[:])
	t.Cleanup(func() { SetProxy("") })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	login := func() error {
		_, err := jellyfin.Login(ctx, "http://"+networktest.Blocked, "ada", "secret", "dev", "test")
		return err
	}

	// Without the fingerprint, the certificate is nobody's.
	if err := SetProxy("https://aurelia:hunter2@" + addr); err != nil {
		t.Fatal(err)
	}
	if err := login(); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Errorf("a proxy that vouches for itself, without its fingerprint: %v", err)
	}
	// With another's fingerprint, it is not the proxy meant.
	other := sha256.Sum256([]byte("another key"))
	if err := SetProxy("https://aurelia:hunter2@" + addr + "#pin-sha256=" + base64.RawURLEncoding.EncodeToString(other[:])); err != nil {
		t.Fatal(err)
	}
	if err := login(); err == nil || !strings.Contains(err.Error(), "someone may be in between") {
		t.Errorf("a proxy with another certificate than the one named: %v", err)
	}
	if n := len(asked()); n != 0 {
		t.Errorf("the proxy was asked %d things before it was trusted", n)
	}
	// With its own, it carries the sign-in, and is given the password of
	// its address.
	if err := SetProxy("https://aurelia:hunter2@" + addr + "#pin-sha256=" + pin); err != nil {
		t.Fatal(err)
	}
	if err := login(); err != nil {
		t.Fatalf("through the proxy taken by its fingerprint: %v", err)
	}
	if want := "Basic " + base64.StdEncoding.EncodeToString([]byte("aurelia:hunter2")); networktest.LastProxyAuth != want {
		t.Errorf("the proxy was signed in to with %q", networktest.LastProxyAuth)
	}
	// A server reached without the proxy, as one on this computer, is
	// still checked: the fingerprint is the proxy's alone.
	local := httptest.NewTLSServer(http.NotFoundHandler())
	defer local.Close()
	if _, err := jellyfin.Probe(ctx, local.URL); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Errorf("a server with a certificate nobody vouches for, beside a pinned proxy: %v", err)
	}
	// Fingerprints that are none.
	for _, bad := range []string{"https://h:1#pin-sha256=short", "http://h:1#pin-sha256=" + pin, "socks5://h:1#pin-sha256=" + pin} {
		if err := SetProxy(bad); err == nil {
			t.Errorf("%s was taken", bad)
		}
	}
}

// For a server with https, a proxy is asked for a tunnel to the server
// and nothing else: it sees neither the addresses asked for nor what is
// sent, the password included.
func TestAProxyCannotReadHTTPS(t *testing.T) {
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{"ServerName": "Home", "Id": "srv"})
	}))
	defer secure.Close()
	addr, asked := networktest.HTTPProxy(t, strings.TrimPrefix(secure.URL, "https://"))
	t.Cleanup(func() { SetProxy("") })
	if err := SetProxy(addr); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// The test's server has a certificate nobody vouches for: the
	// connection is refused by Aurelia, past the proxy, which is the
	// point: the proxy cannot stand in for the server.
	_, err := jellyfin.Login(ctx, "https://"+networktest.Blocked, "ada", "secret", "dev", "test")
	if err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Errorf("a server with a certificate nobody vouches for: %v", err)
	}
	got := asked()
	if len(got) == 0 {
		t.Fatal("the proxy was not asked")
	}
	for _, line := range got {
		if line != "CONNECT "+networktest.Blocked+":443" {
			t.Errorf("the proxy saw %q", line)
		}
	}
}

// Every request says it is Aurelia's: under the name of Go's library, a
// server behind Cloudflare turns away what comes from a proxy's address.
func TestRequestsSayWhoAsks(t *testing.T) {
	var got atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.Store(r.UserAgent())
	}))
	defer srv.Close()
	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if ua, _ := got.Load().(string); ua != "Aurelia/"+jellyfin.Version {
		t.Errorf("the request came as %q", ua)
	}
	// One that names itself keeps its name.
	req, _ := http.NewRequest("GET", srv.URL, nil)
	req.Header.Set("User-Agent", "other")
	if resp, err = http.DefaultClient.Do(req); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if ua, _ := got.Load().(string); ua != "other" {
		t.Errorf("a request with a name of its own came as %q", ua)
	}
}
