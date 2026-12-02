package spotify

import (
	"context"
	"net/url"
	"strconv"
	"time"
)

// The reasons Spotify gives for the errors of the player.
const (
	ReasonNoDevice = "NO_ACTIVE_DEVICE"
	ReasonPremium  = "PREMIUM_REQUIRED"
)

// Devices returns the places the user's Spotify can play on now.
func (c *Client) Devices(ctx context.Context) ([]Device, error) {
	var out struct {
		Devices []Device `json:"devices"`
	}
	err := c.get(ctx, "/me/player/devices", nil, &out)
	return out.Devices, err
}

// State returns what plays, and where; nil when nothing does.
func (c *Client) State(ctx context.Context) (*PlaybackState, error) {
	var st PlaybackState
	if err := c.get(ctx, "/me/player", url.Values{"additional_types": {"track"}}, &st); err != nil {
		return nil, err
	}
	if st.Device.ID == "" && st.Item == nil {
		return nil, nil
	}
	return &st, nil
}

// Queue returns the song playing and those to follow.
func (c *Client) Queue(ctx context.Context) (*Queue, error) {
	var q Queue
	err := c.get(ctx, "/me/player/queue", nil, &q)
	return &q, err
}

// Play is what to play: songs, from the one at Offset, or a context (an
// album, a playlist, an artist), from the song OffsetURI when given.
type Play struct {
	URIs       []string
	Offset     int
	ContextURI string
	OffsetURI  string
	Position   time.Duration
}

func device(id string) url.Values {
	if id == "" {
		return nil
	}
	return url.Values{"device_id": {id}}
}

// PlayOn has a device play, in place of what it played; device "" is
// the one active.
func (c *Client) PlayOn(ctx context.Context, deviceID string, p Play) error {
	body := map[string]any{"position_ms": p.Position.Milliseconds()}
	switch {
	case p.ContextURI != "":
		body["context_uri"] = p.ContextURI
		if p.OffsetURI != "" {
			body["offset"] = map[string]any{"uri": p.OffsetURI}
		}
	default:
		body["uris"] = p.URIs
		body["offset"] = map[string]any{"position": p.Offset}
	}
	return c.do(ctx, "PUT", "/me/player/play", device(deviceID), body, nil)
}

// Resume plays on what was paused.
func (c *Client) Resume(ctx context.Context, deviceID string) error {
	return c.do(ctx, "PUT", "/me/player/play", device(deviceID), nil, nil)
}

// Pause pauses.
func (c *Client) Pause(ctx context.Context, deviceID string) error {
	return c.do(ctx, "PUT", "/me/player/pause", device(deviceID), nil, nil)
}

// Next goes to the next song.
func (c *Client) Next(ctx context.Context, deviceID string) error {
	return c.do(ctx, "POST", "/me/player/next", device(deviceID), nil, nil)
}

// Previous goes to the song before, or the start of this one.
func (c *Client) Previous(ctx context.Context, deviceID string) error {
	return c.do(ctx, "POST", "/me/player/previous", device(deviceID), nil, nil)
}

func with(q url.Values, k, v string) url.Values {
	if q == nil {
		q = url.Values{}
	}
	q.Set(k, v)
	return q
}

// Seek moves to a place in the song.
func (c *Client) Seek(ctx context.Context, deviceID string, at time.Duration) error {
	return c.do(ctx, "PUT", "/me/player/seek", with(device(deviceID), "position_ms", strconv.FormatInt(at.Milliseconds(), 10)), nil, nil)
}

// SetVolume sets the device's volume, from 0 to 100.
func (c *Client) SetVolume(ctx context.Context, deviceID string, percent int) error {
	return c.do(ctx, "PUT", "/me/player/volume", with(device(deviceID), "volume_percent", strconv.Itoa(max(0, min(100, percent)))), nil, nil)
}

// SetShuffle turns Spotify's own shuffle on or off.
func (c *Client) SetShuffle(ctx context.Context, deviceID string, on bool) error {
	return c.do(ctx, "PUT", "/me/player/shuffle", with(device(deviceID), "state", strconv.FormatBool(on)), nil, nil)
}

// SetRepeat sets repeating: "off", "context" (all) or "track" (one).
func (c *Client) SetRepeat(ctx context.Context, deviceID, state string) error {
	return c.do(ctx, "PUT", "/me/player/repeat", with(device(deviceID), "state", state), nil, nil)
}

// AddToQueue puts a song in the queue, after the songs added before it.
func (c *Client) AddToQueue(ctx context.Context, deviceID, uri string) error {
	return c.do(ctx, "POST", "/me/player/queue", with(device(deviceID), "uri", uri), nil, nil)
}

// Transfer moves playback to a device, which plays on if play is set.
func (c *Client) Transfer(ctx context.Context, deviceID string, play bool) error {
	return c.do(ctx, "PUT", "/me/player", nil, map[string]any{"device_ids": []string{deviceID}, "play": play}, nil)
}
