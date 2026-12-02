package audio

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/jfreymuth/oggvorbis"
)

// serve serves data as a track downloading at bytesPerSecond, all at once
// for 0, and returns a way to open it in a cache.
func serve(t *testing.T, data []byte, bytesPerSecond int) func() (*File, error) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", itoa(len(data)))
		if bytesPerSecond <= 0 {
			w.Write(data)
			return
		}
		chunk := max(bytesPerSecond/50, 1)
		for off := 0; off < len(data); off += chunk {
			if _, err := w.Write(data[off:min(off+chunk, len(data))]); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	}))
	t.Cleanup(srv.Close)
	// Not t.TempDir: the cache may still hold the file open as the test
	// ends, which Windows does not delete.
	dir, err := os.MkdirTemp("", "aurelia-audio-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	cache, err := NewCache(dir, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	return func() (*File, error) {
		return cache.Open("track", func(ctx context.Context) (*http.Request, error) {
			return http.NewRequestWithContext(ctx, "GET", srv.URL, nil)
		})
	}
}

// spotifyPage is a page like the one Spotify's files begin with.
func spotifyPage() []byte {
	body := append([]byte{0x81}, bytes.Repeat([]byte{7}, 40)...)
	h := make([]byte, 28, 28+len(body))
	copy(h, "OggS")
	h[5] = 2 // the first of its stream
	binary.LittleEndian.PutUint32(h[14:], 99)
	h[26], h[27] = 1, byte(len(body))
	page := append(h, body...)
	binary.LittleEndian.PutUint32(page[22:], oggCRC(page))
	return page
}

// ctr is AES in counter mode from a zero IV, at any offset.
func ctr(key []byte) func(p []byte, off int64) {
	block, _ := aes.NewCipher(key)
	return func(p []byte, off int64) {
		iv := make([]byte, 16)
		binary.BigEndian.PutUint64(iv[8:], uint64(off/16))
		s := cipher.NewCTR(block, iv)
		skip := make([]byte, off%16)
		s.XORKeyStream(skip, skip)
		s.XORKeyStream(p, p)
	}
}

func TestVorbis(t *testing.T) {
	plain, err := os.ReadFile("testdata/chirp.ogg")
	if err != nil {
		t.Fatal(err)
	}
	want, format, err := oggvorbis.ReadAll(bytes.NewReader(plain))
	if err != nil {
		t.Fatal(err)
	}
	if format.Channels != 2 {
		t.Fatalf("the test file has %d channels", format.Channels)
	}
	key := bytes.Repeat([]byte{0x5a}, 16)
	spotify := append(spotifyPage(), plain...)
	ctr(key)(spotify, 0)

	for _, tc := range []struct {
		name string
		data []byte
		key  []byte
	}{{"plain", plain, nil}, {"Spotify's, encrypted", spotify, key}} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := serve(t, tc.data, 0)()
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if tc.key != nil {
				f.Decrypt(ctr(tc.key))
			}
			d, err := openDecoder(f, 8)
			if err != nil {
				t.Fatal(err)
			}
			if d.SampleRate() != 44100 || d.Len() != 8*44100 {
				t.Errorf("rate %d, length %d", d.SampleRate(), d.Len())
			}
			all := decodeAll(t, d)
			if len(all) != len(want) {
				t.Fatalf("decoded %d samples, not %d", len(all), len(want))
			}
			for i := range all {
				if all[i] != want[i] {
					t.Fatalf("sample %d is %v, not %v", i, all[i], want[i])
				}
			}
			frames := int64(len(all) / 2)
			buf := make([]float32, 2*1000)
			for _, at := range []int64{frames / 2, 1, frames - 500, frames / 10, 0, frames * 9 / 10, 4096, 4095, frames / 3, frames - 1} {
				if err := d.SeekFrame(at); err != nil {
					t.Fatalf("seek to %d: %v", at, err)
				}
				n, err := d.Read(buf)
				if err != nil {
					t.Fatalf("read at %d: %v", at, err)
				}
				if n == 0 || int64(n) > frames-at {
					t.Fatalf("read %d frames at %d of %d", n, at, frames)
				}
				for i := 0; i < 2*n; i++ {
					if buf[i] != all[2*at+int64(i)] {
						t.Fatalf("after a seek to %d, sample %d is %v, not %v", at, i, buf[i], all[2*at+int64(i)])
					}
				}
			}
			if err := d.SeekFrame(frames + 10); err != nil {
				t.Fatal(err)
			}
			if n, _ := d.Read(buf); n != 0 {
				t.Errorf("past the end, read %d frames", n)
			}
		})
	}
}

// A seek in a file downloading waits only for the part it needs.
func TestVorbisSeeksWhileDownloading(t *testing.T) {
	plain, err := os.ReadFile("testdata/chirp.ogg")
	if err != nil {
		t.Fatal(err)
	}
	f, err := serve(t, plain, 16<<10)() // 16 kB a second: the file takes nearly three
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	d, err := openDecoder(f, 8)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.SeekFrame(d.Len() / 4); err != nil {
		t.Fatal(err)
	}
	buf := make([]float32, 2000)
	if _, err := d.Read(buf); err != nil {
		t.Fatal(err)
	}
	have, size, done := f.Progress()
	if done || have > size/2 {
		t.Errorf("a seek a quarter in waited for %d of %d bytes", have, size)
	}
}
