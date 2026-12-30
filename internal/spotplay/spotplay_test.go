package spotplay

import (
	"context"
	"errors"
	"testing"

	_ "aurelia/internal/network" // puts its transport in place of the default, as in the app
)

// Connecting goes by the app's own transport, and does not end the app.
func TestConnectByTheAppsTransport(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // nothing is asked of Spotify
	_, err := Connect(ctx, Credentials{Username: "someone", Data: []byte("data"), DeviceID: NewDeviceID()})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("connecting: %v, want it canceled", err)
	}
}
