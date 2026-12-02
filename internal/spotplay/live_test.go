package spotplay

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/devgianlu/go-librespot/apresolve"
)

// The live tests talk to Spotify, when AURELIA_SPOTPLAY_LIVE is set.
// With AURELIA_SPOTPLAY_CREDS naming a file of Credentials, as JSON,
// they sign in and download a song: AURELIA_SPOTPLAY_SIGNIN=1 makes the
// file, signing in in the browser.
func live(t *testing.T) {
	if os.Getenv("AURELIA_SPOTPLAY_LIVE") == "" {
		t.Skip("AURELIA_SPOTPLAY_LIVE is not set")
	}
}

func TestLiveServers(t *testing.T) {
	live(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 20 * time.Second}
	tok, err := clientToken(ctx, client, NewDeviceID())
	if err != nil || tok == "" {
		t.Fatalf("client token: %q, %v", tok, err)
	}
	r := apresolve.NewApResolver(log, client, nil)
	addr, err := r.GetAccesspoint(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("access point %s", addr(ctx))
}

func TestLiveSong(t *testing.T) {
	live(t)
	path := os.Getenv("AURELIA_SPOTPLAY_CREDS")
	if path == "" {
		t.Skip("AURELIA_SPOTPLAY_CREDS names no file")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	var p *Player
	var err error
	if os.Getenv("AURELIA_SPOTPLAY_SIGNIN") != "" {
		p, err = SignIn(ctx, NewDeviceID(), func(u string) { t.Logf("sign in at %s", u) })
		if err == nil {
			b, _ := json.Marshal(p.Credentials())
			err = os.WriteFile(path, b, 0o600)
		}
	} else {
		var c Credentials
		b, rerr := os.ReadFile(path)
		if rerr != nil {
			t.Fatal(rerr)
		}
		if err := json.Unmarshal(b, &c); err != nil {
			t.Fatal(err)
		}
		p, err = Connect(ctx, c)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	t.Logf("signed in as %s", p.Username())
	id := os.Getenv("AURELIA_SPOTPLAY_TRACK")
	if id == "" {
		id = "4uLU6hMCjMI75M1A2tKUQC" // a song every country has
	}
	st, err := p.Song(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("file %s, loudness %.1f", st.FileID, st.LoudnessDB)
	urls, err := p.URLs(ctx, st.FileID)
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", urls[0], nil)
	req.Header.Set("Range", "bytes=0-1023")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	head, _ := io.ReadAll(resp.Body)
	xor, err := Decrypt(st.Key)
	if err != nil {
		t.Fatal(err)
	}
	xor(head, 0)
	if !bytes.HasPrefix(head, []byte("OggS")) {
		t.Fatalf("decrypted, the file begins %q", head[:min(16, len(head))])
	}
	// Spotify's page, then the stream's first header.
	if head[28] != 0x81 || !bytes.Contains(head[:300], []byte("\x01vorbis")) {
		t.Errorf("decrypted, the file begins %q", head[:64])
	}
}
