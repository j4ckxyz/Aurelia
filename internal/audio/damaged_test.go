package audio

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A damaged Ogg file loses what is damaged, or does not play: it never
// ends the app.
func TestDamagedVorbis(t *testing.T) {
	plain, err := os.ReadFile("testdata/chirp.ogg")
	if err != nil {
		t.Fatal(err)
	}
	var headers, played, lost atomic.Int32
	damage := func(t *testing.T, seed uint64) {
		r := rand.New(rand.NewPCG(seed, 1))
		data := bytes.Clone(plain)
		from := 0
		if seed%3 != 0 {
			from = 6000 // the sound alone, after the headers
		}
		for range 1 + r.IntN(40) {
			data[from+r.IntN(len(data)-from)] = byte(r.Uint32())
		}
		f, err := serve(t, data, 0)()
		if err != nil {
			t.Fatal(err)
		}
		d, err := openDecoder(f, 8)
		if err != nil {
			headers.Add(1)
			f.Close()
			return
		}
		buf := make([]float32, 8192)
		n := 0
		for err == nil && n < 100*44100 {
			var k int
			k, err = d.Read(buf)
			n += k
		}
		if err == io.EOF && n > 7*44100 {
			played.Add(1)
		} else {
			lost.Add(1)
		}
		d.SeekFrame(int64(r.IntN(8 * 44100)))
		d.Read(buf)
		f.Close()
	}
	t.Run("files", func(t *testing.T) {
		for seed := range uint64(80) {
			t.Run("", func(t *testing.T) { t.Parallel(); damage(t, seed) })
		}
	})
	t.Logf("%d files with damaged headers, %d played through, %d ended early", headers.Load(), played.Load(), lost.Load())
	if headers.Load() == 0 || played.Load() == 0 {
		t.Error("the test damages nothing, or everything")
	}
}

// Damage in the tables at the start of an Ogg file is an error of the
// file, whether its checksums tell of it or not.
func TestDamagedVorbisHeaders(t *testing.T) {
	plain, err := os.ReadFile("testdata/chirp.ogg")
	if err != nil {
		t.Fatal(err)
	}
	// Bytes of the headers that the decoder's tables are read wrong from.
	for _, at := range []int{362, 393, 495, 587, 2478, 2768} {
		for bit := range 8 {
			for _, summed := range []bool{false, true} {
				t.Run(fmt.Sprintf("%d.%d %v", at, bit, summed), func(t *testing.T) {
					t.Parallel()
					data := bytes.Clone(plain)
					data[at] ^= 1 << bit
					for off := 0; summed && off+27 < len(data); {
						size := 27 + int(data[off+26])
						for _, l := range data[off+27 : off+size] {
							size += int(l)
						}
						binary.LittleEndian.PutUint32(data[off+22:], oggCRC(data[off:off+size]))
						off += size
					}
					f, err := serve(t, data, 0)()
					if err != nil {
						t.Fatal(err)
					}
					defer f.Close()
					d, err := openDecoder(f, 8)
					if err == nil && !summed {
						t.Fatal("a file whose checksum is wrong was opened")
					}
					buf := make([]float32, 8192)
					for i := 0; i < 50 && err == nil; i++ {
						_, err = d.Read(buf)
					}
				})
			}
		}
	}
}

// silentMP3 is an MP3 of n frames of silence, 1152 samples each.
func silentMP3(n int) []byte {
	frame := make([]byte, 417)
	copy(frame, []byte{0xff, 0xfb, 0x90, 0x00}) // MPEG-1 layer III, 128 kbit/s, 44.1 kHz, stereo
	return bytes.Repeat(frame, n)
}

// Moving in an MP3 that is shorter than the server said, to its end and
// past it, ends the song.
func TestMP3PastItsEnd(t *testing.T) {
	const frames = 100
	for _, cut := range []int{0, 200} { // whole, and with half a last frame
		data := silentMP3(frames)
		f, err := serve(t, data[:len(data)-cut], 0)()
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		d, err := openDecoder(f, 60)
		if err != nil {
			t.Fatal(err)
		}
		buf := make([]float32, 8192)
		for _, at := range []int64{0, frames*1152 - 1200, frames*1152 - 1, frames * 1152, frames*1152 + 1, 50 * 44100} {
			if err := d.SeekFrame(at); err != nil {
				t.Errorf("moving to %d: %v", at, err)
				continue
			}
			n := int64(0)
			for {
				k, err := d.Read(buf)
				n += int64(k)
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatalf("reading from %d: %v", at, err)
				}
			}
			if want := max(frames*1152-at, 0); cut == 0 && n != want {
				t.Errorf("from %d there are %d frames, not %d", at, n, want)
			}
		}
	}
}

// cutting serves data and cuts the connection every part bytes; how it
// serves the rest is the test's to say.
func cutting(t *testing.T, data []byte, part int, how string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	asked := new(atomic.Int32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := asked.Add(1)
		from := 0
		if rg := r.Header.Get("Range"); rg != "" {
			switch how {
			case "ranges":
				fmt.Sscanf(rg, "bytes=%d-", &from)
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, len(data)-1, len(data)))
			case "refused":
				http.Error(w, "no", http.StatusForbidden)
				return
			case "trouble":
				if n%2 == 0 {
					http.Error(w, "wait", http.StatusServiceUnavailable)
					return
				}
			}
		}
		if how != "no length" {
			w.Header().Set("Content-Length", itoa(len(data)-from))
		}
		if from > 0 {
			w.WriteHeader(http.StatusPartialContent)
		}
		upTo := min(from+part, len(data))
		if how == "again" || how == "trouble" {
			upTo = min(int(n)*part, len(data)) // it does not know ranges, and gets further each time
		}
		w.Write(data[from:upTo])
		w.(http.Flusher).Flush()
		if upTo < len(data) {
			panic(http.ErrAbortHandler)
		}
	}))
	srv.Config.ErrorLog = nil
	t.Cleanup(srv.Close)
	return srv, asked
}

// quickly makes downloads that were cut ask again at once.
func quickly(t *testing.T) {
	was := resumeWaits
	resumeWaits = []time.Duration{0, time.Millisecond, time.Millisecond, time.Millisecond}
	t.Cleanup(func() { resumeWaits = was })
}

// A download that is cut goes on where it was cut, whether or not the
// server knows ranges.
func TestCutDownloadGoesOn(t *testing.T) {
	quickly(t)
	data := make([]byte, 1<<20)
	rand.NewChaCha8([32]byte{1}).Read(data)
	for _, how := range []string{"ranges", "again", "trouble"} {
		t.Run(how, func(t *testing.T) {
			srv, asked := cutting(t, data, 300_000, how)
			cache, err := NewCache(t.TempDir(), 0, nil)
			if err != nil {
				t.Fatal(err)
			}
			f, err := cache.Open("k", func(ctx context.Context) (*http.Request, error) {
				return http.NewRequestWithContext(ctx, "GET", srv.URL, nil)
			})
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			got, err := io.ReadAll(f)
			if err != nil || !bytes.Equal(got, data) {
				t.Fatalf("after %d requests: %d bytes of %d, %v", asked.Load(), len(got), len(data), err)
			}
			if asked.Load() < 4 {
				t.Errorf("only %d requests: nothing was cut", asked.Load())
			}
		})
	}
}

// What cannot go on is told as a failure of the song, once, and not as
// its end, which would count as a play.
func TestCutDownloadIsNoEnd(t *testing.T) {
	quickly(t)
	data := toneFLAC(t, 440, 30, 0.5)
	for _, how := range []string{"no length", "refused"} {
		t.Run(how, func(t *testing.T) {
			srv, _ := cutting(t, data, len(data)/10, how)
			te := newTestEngine(t)
			te.Play(&Track{ID: "a", Duration: 30 * time.Second, Open: func() (*File, error) {
				return te.cache.Open("a", func(ctx context.Context) (*http.Request, error) {
					return http.NewRequestWithContext(ctx, "GET", srv.URL, nil)
				})
			}}, 0)
			failed := 0
			timeout := time.After(10 * time.Second)
			for {
				select {
				case ev := <-te.events:
					switch ev.Kind {
					case Ended:
						t.Fatal("the song cut short passes for one that ended")
					case Failed:
						failed++
						if !strings.Contains(ev.Err.Error(), "cut") {
							t.Errorf("it failed with %v", ev.Err)
						}
						timeout = time.After(300 * time.Millisecond)
					}
				case <-timeout:
					if failed != 1 {
						t.Fatalf("the failure was told %d times, not once", failed)
					}
					return
				}
			}
		})
	}
}
