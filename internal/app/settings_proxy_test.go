package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"aurelia/internal/network"
	"aurelia/internal/network/networktest"
)

// A server whose name this network does not resolve is signed in to
// through a proxy, HTTP or SOCKS5, from the sign-in page.
func TestSignInThroughAProxy(t *testing.T) {
	server := networktest.Jellyfin(t)
	target := strings.TrimPrefix(server.URL, "http://")
	httpAddr, httpAsked := networktest.HTTPProxy(t, target)
	socksAddr, socksAsked := networktest.SOCKSProxy(t, target)

	a := testApp(t)
	t.Cleanup(func() { network.SetProxy("") })
	a.signOut()
	a.drain()
	tt := ui.NewTester(a.view, 1240, 900)
	wantTexts(t, tt, "Sign in to your Jellyfin server", "Connect through a proxy")

	// Without a proxy, the server is not found, and the page says what
	// may help.
	f := &a.login
	f.server, f.user, f.password = "http://"+networktest.Blocked, "ada", "secret"
	a.signIn()
	wait(t, a, "the sign-in to fail", func() bool { return !f.busy })
	tt.Frame()
	if a.signedIn() || !strings.Contains(f.err, "proxy may reach it") || !f.proxyShown {
		t.Fatalf("without a proxy: signed in %v, %q", a.signedIn(), f.err)
	}
	wantTexts(t, tt, "Proxy")
	// A proxy's address that is none is told.
	f.proxy = "socks4://nope:1"
	a.signIn()
	if f.busy || !strings.Contains(f.err, "SOCKS4") {
		t.Errorf("a proxy that is none: busy %v, %q", f.busy, f.err)
	}
	// A proxy that is not there.
	f.proxy = "http://127.0.0.1:9"
	a.signIn()
	wait(t, a, "the sign-in to fail", func() bool { return !f.busy })
	if a.signedIn() || !strings.Contains(f.err, "The proxy's address, 127.0.0.1:9, refused the connection") {
		t.Errorf("a proxy that is not there: %q", f.err)
	}

	// Through the HTTP proxy.
	f.proxy = httpAddr
	tt.Frame()
	// The server's address is http://: the page says what the proxy sees.
	if !tt.HasText(proxyRisk(f.server)) {
		t.Errorf("no warning for a server without https; texts %q", tt.Texts())
	}
	a.signIn()
	wait(t, a, "the sign-in through the HTTP proxy", func() bool { return !f.busy })
	if !a.signedIn() || a.primary().UserName != "ada" || a.settings.Proxy != httpAddr {
		t.Fatalf("through the HTTP proxy: signed in %v, %q; the proxy kept is %q", a.signedIn(), f.err, a.settings.Proxy)
	}
	if asked := httpAsked(); len(asked) < 2 || !strings.Contains(asked[0], networktest.Blocked) {
		t.Errorf("the HTTP proxy was asked %q", asked)
	}
	// The next run uses it too.
	if got := loadSettings(a.dirs).Proxy; got != httpAddr {
		t.Errorf("the settings on disk keep the proxy %q", got)
	}

	// Through the SOCKS5 proxy, from Settings: the proxy is given the
	// server's name, which it resolves, not this network.
	cn := &a.connection
	cn.proxy = "socks5://" + socksAddr
	a.applyProxy()
	wait(t, a, "the test of the connection", func() bool { return !cn.testing })
	if !cn.reached || !strings.Contains(cn.status, "Reached Home through the proxy") {
		t.Errorf("through the SOCKS5 proxy: %q %q", cn.status, cn.err)
	}
	if asked := socksAsked(); len(asked) == 0 || asked[0] != networktest.Blocked {
		t.Errorf("the SOCKS5 proxy was asked for %q", asked)
	}
	a.router.Push("/settings")
	tt.SetSize(1240, 2400)
	tt.Frame()
	wantTexts(t, tt, "Connection", "Proxy", cn.status)

	// No proxy again: the server is out of reach, and Settings say so.
	cn.proxy = ""
	a.applyProxy()
	wait(t, a, "the test of the connection", func() bool { return !cn.testing })
	if cn.reached || !strings.Contains(cn.status, "does not know the name "+networktest.Blocked) || a.settings.Proxy != "" {
		t.Errorf("without the proxy: %q", cn.status)
	}
}

func TestProxyRisk(t *testing.T) {
	if proxyRisk("http://music.example") == "" || proxyRisk("https://music.example") != "" || proxyRisk("music.example") != "" {
		t.Error("the risk of a proxy is told for the wrong addresses")
	}
}
