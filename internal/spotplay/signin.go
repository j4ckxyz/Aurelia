package spotplay

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"time"

	librespot "github.com/devgianlu/go-librespot"
	"github.com/devgianlu/go-librespot/ap"
	pbdata "github.com/devgianlu/go-librespot/proto/spotify/clienttoken/data/v0"
	pbhttp "github.com/devgianlu/go-librespot/proto/spotify/clienttoken/http/v0"
	"golang.org/x/oauth2"
	"google.golang.org/protobuf/proto"
)

// scopes are those of Spotify's own players, which playing needs.
var scopes = []string{"streaming", "user-read-private", "user-read-email", "user-read-playback-state", "user-modify-playback-state"}

// ErrDenied is returned when the user did not agree on Spotify's page.
var ErrDenied = errors.New("spotplay: the sign-in was not allowed")

// SignIn signs in to Spotify as a player, the first time: open is given
// Spotify's page to show in the browser, which comes back to this
// computer when the user agrees.
func SignIn(ctx context.Context, deviceID string, open func(url string)) (*Player, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("spotplay: %w", err)
	}
	conf := &oauth2.Config{
		ClientID:    librespot.ClientIdHex,
		RedirectURL: fmt.Sprintf("http://%s/login", ln.Addr()),
		Scopes:      scopes,
		Endpoint: oauth2.Endpoint{
			AuthURL:  "https://accounts.spotify.com/authorize",
			TokenURL: "https://accounts.spotify.com/api/token",
		},
	}
	verifier, state := oauth2.GenerateVerifier(), oauth2.GenerateVerifier()
	type result struct {
		code string
		err  error
	}
	done := make(chan result, 1)
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/login" {
			http.NotFound(w, r)
			return
		}
		v := r.URL.Query()
		if v.Get("state") != state {
			http.Error(w, "This sign-in is not the one Aurelia started. Start it again from Aurelia.", http.StatusBadRequest)
			return
		}
		res := result{code: v.Get("code")}
		if e := v.Get("error"); e != "" || res.code == "" {
			res.err = ErrDenied
			if e != "access_denied" && e != "" {
				res.err = fmt.Errorf("spotplay: the sign-in failed: %s", e)
			}
		}
		msg := "Aurelia can play Spotify now. You can close this tab."
		if res.err != nil {
			msg = "The sign-in did not go through. Go back to Aurelia to try again."
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><title>Aurelia</title><body style="font:16px system-ui;margin:4em auto;max-width:28em;text-align:center"><p>%s</p></body>`, html.EscapeString(msg))
		select {
		case done <- res:
		default:
		}
	})}
	go srv.Serve(ln)
	defer srv.Close()
	open(conf.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier)))
	var res result
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res = <-done:
	}
	if res.err != nil {
		return nil, res.err
	}
	tok, err := conf.Exchange(ctx, res.code, oauth2.VerifierOption(verifier))
	if err != nil {
		return nil, fmt.Errorf("spotplay: the sign-in failed: %w", err)
	}
	username, _ := tok.Extra("username").(string)
	return connect(ctx, deviceID, func(a *ap.Accesspoint) error {
		return a.ConnectSpotifyToken(ctx, username, tok.AccessToken)
	})
}

// clientToken asks Spotify for the token of a client, which its servers
// want beside the user's, as go-librespot does.
func clientToken(ctx context.Context, c *http.Client, deviceID string) (string, error) {
	body, err := proto.Marshal(&pbhttp.ClientTokenRequest{
		RequestType: pbhttp.ClientTokenRequestType_REQUEST_CLIENT_DATA_REQUEST,
		Request: &pbhttp.ClientTokenRequest_ClientData{
			ClientData: &pbhttp.ClientDataRequest{
				ClientId:      librespot.ClientIdHex,
				ClientVersion: librespot.SpotifyLikeClientVersion(),
				Data: &pbhttp.ClientDataRequest_ConnectivitySdkData{
					ConnectivitySdkData: &pbdata.ConnectivitySdkData{
						DeviceId:             deviceID,
						PlatformSpecificData: librespot.GetPlatformSpecificData(),
					},
				},
			},
		},
	})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", "https://clienttoken.spotify.com/v1/clienttoken", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/x-protobuf")
	req.Header.Set("User-Agent", librespot.UserAgent())
	resp, err := c.Do(req)
	if err != nil {
		return "", fmt.Errorf("asking for a client token: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("asking for a client token: status %d", resp.StatusCode)
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	var out pbhttp.ClientTokenResponse
	if err := proto.Unmarshal(b, &out); err != nil {
		return "", err
	}
	if out.ResponseType != pbhttp.ClientTokenResponseType_RESPONSE_GRANTED_TOKEN_RESPONSE {
		return "", fmt.Errorf("asking for a client token: %v", out.ResponseType)
	}
	return out.GetGrantedToken().Token, nil
}
