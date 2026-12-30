// Package spotplay lets Aurelia play Spotify's songs itself, as Spotify's
// own apps do: it signs in to Spotify as a player, with go-librespot, and
// finds the file of a song and the key that decrypts it, for Aurelia to
// download and play through its own engine.
//
// This is not something Spotify allows apps other than its own to do.
// Aurelia does it only when asked to, in Settings, which says so.
package spotplay

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	librespot "github.com/devgianlu/go-librespot"
	"github.com/devgianlu/go-librespot/ap"
	"github.com/devgianlu/go-librespot/apresolve"
	"github.com/devgianlu/go-librespot/audio"
	"github.com/devgianlu/go-librespot/login5"
	credentialspb "github.com/devgianlu/go-librespot/proto/spotify/login5/v3/credentials"
	"github.com/devgianlu/go-librespot/spclient"
)

// Credentials sign in again without the browser: what Spotify gave the
// first time, which is no password.
type Credentials struct {
	Username string `json:"username"`
	Data     []byte `json:"data"`
	DeviceID string `json:"device"`
}

// Valid reports whether the credentials can sign in.
func (c *Credentials) Valid() bool {
	if c == nil || c.Username == "" || len(c.Data) == 0 {
		return false
	}
	id, err := hex.DecodeString(c.DeviceID)
	return err == nil && len(id) == 20
}

// NewDeviceID makes the ID of a new player: 20 random bytes, in hex.
func NewDeviceID() string {
	b := make([]byte, 20)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// Player is a connection to Spotify that finds songs' files.
type Player struct {
	creds   Credentials
	client  *http.Client
	ap      *ap.Accesspoint
	sp      *spclient.Spclient
	keys    *audio.KeyProvider
	country atomic.Pointer[string]

	closeOnce sync.Once
}

var log librespot.Logger = &librespot.NullLogger{}

// Connect signs in with credentials from before.
func Connect(ctx context.Context, c Credentials) (*Player, error) {
	if !c.Valid() {
		return nil, errors.New("spotplay: no credentials")
	}
	return connect(ctx, c.DeviceID, func(a *ap.Accesspoint) error {
		return a.ConnectStored(ctx, c.Username, c.Data)
	})
}

// newClient makes the client of everything asked of Spotify over HTTP. It
// goes by the default transport, whatever that is: Aurelia puts its own
// there, which goes through the proxy of the settings. go-librespot's
// NewHttpClient takes it for an *http.Transport, and panics.
func newClient() *http.Client { return &http.Client{Timeout: 30 * time.Second} }

// connect makes a player, signed in to the access point by login.
func connect(ctx context.Context, deviceID string, login func(*ap.Accesspoint) error) (*Player, error) {
	p := &Player{client: newClient()}
	token, err := clientToken(ctx, p.client, deviceID)
	if err != nil {
		return nil, fmt.Errorf("spotplay: %w", err)
	}
	resolver := apresolve.NewApResolver(log, p.client, nil)
	addr, err := resolver.GetAccesspoint(ctx)
	if err != nil {
		return nil, fmt.Errorf("spotplay: finding Spotify's servers: %w", err)
	}
	p.ap = ap.NewAccesspoint(log, addr, deviceID)
	if err := login(p.ap); err != nil {
		p.ap.Close()
		return nil, signInError(err)
	}
	countries := p.ap.Receive(ap.PacketTypeCountryCode)
	go func() {
		for pkt := range countries {
			code := strings.ToUpper(string(pkt.Payload))
			p.country.Store(&code)
		}
	}()
	l5 := login5.NewLogin5(log, p.client, deviceID, token)
	if err := l5.Login(ctx, &credentialspb.StoredCredential{Username: p.ap.Username(), Data: p.ap.StoredCredentials()}); err != nil {
		p.ap.Close()
		return nil, signInError(err)
	}
	spAddr, err := resolver.GetSpclient(ctx)
	if err == nil {
		p.sp, err = spclient.NewSpclient(ctx, log, p.client, spAddr, l5.AccessToken(), deviceID, token)
	}
	if err != nil {
		p.ap.Close()
		return nil, fmt.Errorf("spotplay: %w", err)
	}
	p.keys = audio.NewAudioKeyProvider(log, p.ap)
	p.creds = Credentials{Username: p.ap.Username(), Data: p.ap.StoredCredentials(), DeviceID: deviceID}
	return p, nil
}

// ErrSignIn is returned when Spotify does not take the credentials.
var ErrSignIn = errors.New("spotplay: Spotify did not take the sign-in")

func signInError(err error) error {
	var af *ap.AccesspointLoginError
	if errors.As(err, &af) {
		return fmt.Errorf("%w: %v", ErrSignIn, err)
	}
	return fmt.Errorf("spotplay: %w", err)
}

// Credentials are those to sign in with again.
func (p *Player) Credentials() Credentials { return p.creds }

// Username is the account's.
func (p *Player) Username() string { return p.creds.Username }

// Close ends the connection.
func (p *Player) Close() {
	p.closeOnce.Do(func() { p.ap.Close() })
}

// Closed reports whether the connection is over, for good.
func (p *Player) Closed() bool {
	select {
	case <-p.ap.Done():
		return true
	default:
		return false
	}
}
