package spotify

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// RedirectAddr is where the browser comes back to after the user agrees,
// on this computer. Spotify takes http only for a loopback address given
// as a number, and the app's settings must name it exactly:
// RedirectURI.
var RedirectAddr = "127.0.0.1:43117"

// RedirectURI is the address to add to the app in Spotify's dashboard.
func RedirectURI() string { return "http://" + RedirectAddr + "/callback" }

// Scopes are what Aurelia asks to do: read and change the library and the
// playlists, read what was played, and control the player.
var Scopes = []string{
	"user-read-private",
	"user-library-read", "user-library-modify",
	"user-follow-read", "user-follow-modify",
	"playlist-read-private", "playlist-read-collaborative",
	"playlist-modify-private", "playlist-modify-public",
	"user-read-recently-played", "user-top-read",
	"user-read-playback-state", "user-modify-playback-state", "user-read-currently-playing",
}

// ErrDenied is returned when the user did not agree on Spotify's page.
var ErrDenied = errors.New("spotify: the sign-in was not allowed")

// ErrPortBusy is returned when another program holds the address the
// browser comes back to.
var ErrPortBusy = errors.New("spotify: the address for the sign-in is in use")

// ValidClientID reports whether s looks like a client ID: 32 characters
// of hexadecimal.
func ValidClientID(s string) bool {
	if len(s) != 32 {
		return false
	}
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F') {
			return false
		}
	}
	return true
}

// Authorize signs a user in with the app of clientID, by the
// authorization code flow with PKCE, which needs no secret: open is given
// Spotify's page to show in the browser, and the browser comes back to
// this computer with a code, which is exchanged for tokens.
func Authorize(ctx context.Context, clientID string, open func(url string)) (*Session, error) {
	clientID = strings.TrimSpace(clientID)
	accounts := AccountsBase
	ln, err := net.Listen("tcp", RedirectAddr)
	if err != nil {
		return nil, fmt.Errorf("%w (%s)", ErrPortBusy, RedirectAddr)
	}
	redirect := "http://" + ln.Addr().String() + "/callback"
	verifier, state := random(48), random(16)
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"client_id":             {clientID},
		"response_type":         {"code"},
		"redirect_uri":          {redirect},
		"code_challenge_method": {"S256"},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"state":                 {state},
		"scope":                 {strings.Join(Scopes, " ")},
	}
	type result struct {
		code string
		err  error
	}
	done := make(chan result, 1)
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/callback" {
			http.NotFound(w, r)
			return
		}
		v := r.URL.Query()
		var res result
		switch {
		case v.Get("state") != state:
			http.Error(w, "This sign-in is not the one Aurelia started. Start it again from Aurelia.", http.StatusBadRequest)
			return
		case v.Get("error") == "access_denied":
			res.err = ErrDenied
		case v.Get("error") != "":
			res.err = &Error{Status: 400, What: "sign-in", Message: v.Get("error")}
		default:
			res.code = v.Get("code")
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		msg := "Signed in. You can close this tab and go back to Aurelia."
		if res.err != nil {
			msg = "The sign-in did not go through. Go back to Aurelia to try again."
		}
		fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><title>Aurelia</title><body style="font:16px system-ui;margin:4em auto;max-width:28em;text-align:center"><p>%s</p></body>`, html.EscapeString(msg))
		select {
		case done <- res:
		default:
		}
	})}
	go srv.Serve(ln)
	defer srv.Close()
	open(accounts + "/authorize?" + q.Encode())
	var res result
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res = <-done:
	}
	if res.err != nil {
		return nil, res.err
	}
	hc := &http.Client{Timeout: 30 * time.Second}
	t, err := tokenRequest(ctx, hc, accounts, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {res.code},
		"redirect_uri":  {redirect},
		"client_id":     {clientID},
		"code_verifier": {verifier},
	})
	if err != nil {
		return nil, err
	}
	s := Session{
		ClientID: clientID, AccessToken: t.AccessToken, RefreshToken: t.RefreshToken,
		Expiry: time.Now().Add(time.Duration(t.ExpiresIn) * time.Second),
	}
	c := New(s, nil)
	me, err := c.Me(ctx)
	if err != nil {
		return nil, err
	}
	s = c.Session()
	s.UserID, s.UserName = me.ID, me.DisplayName
	if s.UserName == "" {
		s.UserName = me.ID
	}
	return &s, nil
}

func random(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
