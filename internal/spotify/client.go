// Package spotify speaks to Spotify's Web API for a user who signed in
// with an app of their own: Spotify lets an app it has not approved serve
// five people, so each user of Aurelia registers one (Development Mode)
// and gives its client ID. The account needs Premium, for Spotify gives
// control of what plays only to those.
//
// Spotify does not give the sound of its songs to other apps: playback
// goes through Spotify Connect, to Spotify's own app or a speaker, which
// this package tells what to play.
package spotify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The addresses of Spotify's services; tests point them elsewhere.
var (
	APIBase      = "https://api.spotify.com/v1"
	AccountsBase = "https://accounts.spotify.com"
)

// Session is a user signed in through their own app, which Aurelia keeps
// between runs. It holds tokens, never a password.
type Session struct {
	ClientID     string    `json:"clientId"`
	AccessToken  string    `json:"accessToken"`
	RefreshToken string    `json:"refreshToken"`
	Expiry       time.Time `json:"expiry"`
	UserID       string    `json:"userId"`
	UserName     string    `json:"userName"`
}

// Key names the session for what is kept of it on disk: the library, the
// queue.
func (s *Session) Key() string { return "spotify-" + safe(s.UserID) }

func safe(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			return r
		}
		return '_'
	}, s)
}

// Client calls the Web API for a session, renewing its token as it runs
// out.
type Client struct {
	HTTP *http.Client
	// api and accounts are the addresses of the services, as they were
	// when the client was made.
	api, accounts string

	mu sync.Mutex
	s  Session
	// changed is told of a session whose tokens were renewed, to keep:
	// Spotify gives a new refresh token with each, and the old one stops
	// working.
	changed func(Session)
}

// New returns the client of a session; changed, when not nil, is called
// with the session each time its tokens are renewed.
func New(s Session, changed func(Session)) *Client {
	return &Client{HTTP: &http.Client{Timeout: 30 * time.Second}, api: APIBase, accounts: AccountsBase, s: s, changed: changed}
}

// Session returns the session as it is now.
func (c *Client) Session() Session {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.s
}

// ErrUnauthorized is returned when Spotify no longer accepts the sign-in:
// it was revoked, or the app's client ID changed.
var ErrUnauthorized = errors.New("spotify: the sign-in is no longer accepted")

// Error is an answer of the Web API that is not a success.
type Error struct {
	Status  int
	What    string // the request, as "GET /me/tracks"
	Message string // Spotify's own words
	// Reason is Spotify's code for some errors of the player, as
	// PREMIUM_REQUIRED or NO_ACTIVE_DEVICE.
	Reason string
	// RetryAfter is how long Spotify asked to wait, after a 429.
	RetryAfter time.Duration
}

func (e *Error) Error() string {
	msg := e.Message
	if msg == "" {
		msg = http.StatusText(e.Status)
	}
	return fmt.Sprintf("spotify: %s: %d %s", e.What, e.Status, msg)
}

// IsReason reports whether err is an error of the Web API with a reason.
func IsReason(err error, reason string) bool {
	var e *Error
	return errors.As(err, &e) && e.Reason == reason
}

// token returns an access token that is good for a minute more at
// least, renewing it if need be.
func (c *Client) token(ctx context.Context, force bool) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !force && c.s.AccessToken != "" && time.Until(c.s.Expiry) > time.Minute {
		return c.s.AccessToken, nil
	}
	if c.s.RefreshToken == "" {
		return "", ErrUnauthorized
	}
	t, err := tokenRequest(ctx, c.HTTP, c.accounts, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {c.s.RefreshToken},
		"client_id":     {c.s.ClientID},
	})
	if err != nil {
		return "", err
	}
	c.s.AccessToken, c.s.Expiry = t.AccessToken, time.Now().Add(time.Duration(t.ExpiresIn)*time.Second)
	if t.RefreshToken != "" {
		c.s.RefreshToken = t.RefreshToken
	}
	if c.changed != nil {
		c.changed(c.s)
	}
	return c.s.AccessToken, nil
}

type tokenAnswer struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	Scope        string `json:"scope"`
	Error        string `json:"error"`
	Description  string `json:"error_description"`
}

// tokenRequest asks the accounts service for a token.
func tokenRequest(ctx context.Context, hc *http.Client, accounts string, form url.Values) (*tokenAnswer, error) {
	req, err := http.NewRequestWithContext(ctx, "POST", accounts+"/api/token", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var t tokenAnswer
	json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&t)
	switch {
	case resp.StatusCode == 400 && (t.Error == "invalid_grant" || t.Error == "invalid_client"):
		// The refresh token was revoked, or the app is gone.
		return nil, ErrUnauthorized
	case resp.StatusCode != 200:
		return nil, &Error{Status: resp.StatusCode, What: "sign-in", Message: strings.TrimSpace(t.Error + " " + t.Description)}
	case t.AccessToken == "":
		return nil, &Error{Status: resp.StatusCode, What: "sign-in", Message: "no token in the answer"}
	}
	return &t, nil
}

// do sends a request to the Web API and reads its answer into out, when
// out is not nil. A token that has run out is renewed, and a request
// Spotify asks to wait for is sent again once, if the wait is short.
func (c *Client) do(ctx context.Context, method, path string, q url.Values, in, out any) error {
	var body []byte
	if in != nil {
		var err error
		if body, err = json.Marshal(in); err != nil {
			return err
		}
	}
	renewed, waited := false, false
	for {
		tok, err := c.token(ctx, false)
		if err != nil {
			return err
		}
		u := c.api + path
		if len(q) > 0 {
			u += "?" + q.Encode()
		}
		var rd io.Reader
		if body != nil {
			rd = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, u, rd)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		} else if method == "PUT" || method == "POST" {
			req.ContentLength = 0 // Spotify asks for a length, even of nothing
		}
		resp, err := c.HTTP.Do(req)
		if err != nil {
			return err
		}
		if resp.StatusCode >= 200 && resp.StatusCode <= 299 {
			defer resp.Body.Close()
			if out == nil || resp.StatusCode == 204 {
				io.Copy(io.Discard, resp.Body)
				return nil
			}
			b, err := io.ReadAll(resp.Body)
			if err != nil {
				return err
			}
			if len(bytes.TrimSpace(b)) == 0 {
				return nil // the player says nothing when nothing plays
			}
			return json.Unmarshal(b, out)
		}
		e := readError(method+" "+path, resp)
		resp.Body.Close()
		switch {
		case e.Status == 401 && !renewed:
			renewed = true
			if _, err := c.token(ctx, true); err != nil {
				return err
			}
			continue
		case e.Status == 401:
			return ErrUnauthorized
		case e.Status == 429 && !waited && e.RetryAfter <= 5*time.Second:
			waited = true
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(max(e.RetryAfter, 500*time.Millisecond)):
			}
			continue
		}
		return e
	}
}

func readError(what string, resp *http.Response) *Error {
	e := &Error{Status: resp.StatusCode, What: what}
	var body struct {
		Error struct {
			Message string `json:"message"`
			Reason  string `json:"reason"`
		} `json:"error"`
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if json.Unmarshal(b, &body) == nil {
		e.Message, e.Reason = body.Error.Message, body.Error.Reason
	}
	if e.Message == "" {
		e.Message = strings.TrimSpace(string(b[:min(len(b), 200)]))
	}
	if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil {
		e.RetryAfter = time.Duration(s) * time.Second
	}
	return e
}

// get reads a path of the Web API.
func (c *Client) get(ctx context.Context, path string, q url.Values, out any) error {
	return c.do(ctx, "GET", path, q, nil, out)
}

// pages reads every page of a list, calling each with the items of a
// page as they come, and how many there are in all. Next is Spotify's
// address of the following page.
func pages[T any](ctx context.Context, c *Client, path string, q url.Values, each func(items []T, total int)) error {
	for path != "" {
		var p Paging[T]
		if err := c.get(ctx, path, q, &p); err != nil {
			return err
		}
		each(p.Items, p.Total)
		path, q = "", nil
		if p.Next != "" {
			n, err := url.Parse(p.Next)
			if err != nil || !strings.HasPrefix(p.Next, c.api) {
				break
			}
			path, q = strings.TrimPrefix(n.Path, mustPath(c.api)), n.Query()
		}
	}
	return nil
}

func mustPath(base string) string {
	u, err := url.Parse(base)
	if err != nil {
		return ""
	}
	return u.Path
}
