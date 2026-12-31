package soloist

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"aurelia/internal/soloist/soloisttest"
)

// The tests' own program stands in for Soloist's.
func TestMain(m *testing.M) {
	if os.Getenv("AURELIA_FAKE_SOLOIST") != "" {
		os.Exit(soloisttest.Main(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never: " + what)
		}
	}
}

func fake(t *testing.T) Config {
	t.Setenv("AURELIA_FAKE_SOLOIST", "1")
	dir := t.TempDir()
	return Config{Exe: os.Args[0], Data: filepath.Join(dir, "data"), Cache: filepath.Join(dir, "cache"), Name: "Aurelia", Volume: 30, Loudness: "off"}
}

func TestStart(t *testing.T) {
	c := fake(t)
	ctx := context.Background()
	if err := SaveKey(ctx, c.Exe, c.Data, " a-key\n"); err != nil {
		t.Fatal(err)
	}
	p, err := Start(ctx, c, func() {})
	if err != nil {
		t.Fatal(err)
	}
	until(t, "signed in", func() bool { return p.State().LoggedIn })
	until(t, "days left", func() bool { return p.Days() == 42 })
	const song = "spotify:track:4uLU6hMCjMI75M1A2tKUQC"
	p.Play(song)
	until(t, "playing", func() bool { s := p.State(); return s.Playing() && s.URI == song })
	p.Seek(time.Minute)
	until(t, "moved", func() bool {
		s := p.State()
		at := s.Now(time.Now())
		return s.Playing() && at >= time.Minute && at < time.Minute+5*time.Second
	})
	p.Pause()
	until(t, "paused", func() bool { s := p.State(); return s.Status == "paused" && s.Speed == 0 })

	// Aurelia started again, the one before it having crashed: its Soloist
	// is ended, and another holds the directory.
	q, err := Start(ctx, c, func() {})
	if err != nil {
		t.Fatal(err)
	}
	until(t, "the first ended", func() bool { gone, _ := p.Closed(); return gone })
	until(t, "the second signed in", func() bool { return q.State().LoggedIn })
	q.Close()
	if gone, _ := q.Closed(); !gone {
		t.Error("closed, and not gone")
	}
	// Windows has no way to ask it to end: what it wrote of where it
	// listens stays, and the next start clears it.
	if runtime.GOOS != "windows" && listening(c.Data) != "" {
		t.Error("it was not let end by itself")
	}
}

func TestStartFails(t *testing.T) {
	c := fake(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := Start(ctx, c, func() {}); err == nil || !strings.Contains(err.Error(), "no API key") {
		t.Errorf("without a key: %v", err)
	}
	SaveKey(ctx, c.Exe, c.Data, "expired")
	if _, err := Start(ctx, c, func() {}); !errors.Is(err, ErrExpired) {
		t.Errorf("a build too old: %v", err)
	}
	SaveKey(ctx, c.Exe, c.Data, "wrong")
	p, err := Start(ctx, c, func() {})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	until(t, "the key is told of", func() bool { return p.State().KeyBad })
	if err := SaveKey(ctx, c.Exe, c.Data, "two words"); err == nil {
		t.Error("a key with a space was taken")
	}
}

func TestInstall(t *testing.T) {
	t.Setenv("AURELIA_FAKE_SOLOIST", "1")
	dir := t.TempDir()
	// A program that says it is Soloist, whatever it is asked.
	exe, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	var tgz bytes.Buffer
	gz := gzip.NewWriter(&tgz)
	tw := tar.NewWriter(gz)
	for name, body := range map[string][]byte{"CHANGELOG.md": []byte("x"), Exe(): exe} {
		tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(body))})
		tw.Write(body)
	}
	tw.Close()
	gz.Close()
	var zipped bytes.Buffer
	zw := zip.NewWriter(&zipped)
	w, _ := zw.Create("soloist/" + Exe())
	w.Write(exe)
	zw.Close()

	to := filepath.Join(dir, "bin", Exe())
	for name, body := range map[string][]byte{"a.tar.gz": tgz.Bytes(), "b.zip": zipped.Bytes(), Exe(): exe} {
		from := filepath.Join(dir, name)
		os.WriteFile(from, body, 0o600)
		if v, err := Install(context.Background(), from, to); err != nil || v != "9.8.7" {
			t.Errorf("%s: %q, %v", name, v, err)
		}
	}
	bad := filepath.Join(dir, "c.zip")
	os.WriteFile(bad, []byte("a picture, or so"), 0o600)
	if _, err := Install(context.Background(), bad, to); err == nil {
		t.Error("something else was taken for Soloist")
	}
	if _, err := Version(context.Background(), to); err != nil {
		t.Errorf("what was there is gone: %v", err)
	}
}

func TestFindDownload(t *testing.T) {
	if Archive() == "" {
		t.Skip("no Soloist for this computer")
	}
	dir := t.TempDir()
	if got := FindDownload(dir); got != "" {
		t.Errorf("found %s in nothing", got)
	}
	stem, ext, _ := strings.Cut(Archive(), ".")
	old, now := filepath.Join(dir, Archive()), filepath.Join(dir, stem+" (1)."+ext)
	for _, f := range []string{old, now, filepath.Join(dir, Archive()+".part"), filepath.Join(dir, "soloist_release_other.tar.gz")} {
		os.WriteFile(f, []byte("x"), 0o600)
	}
	os.Chtimes(old, time.Now().Add(-time.Hour), time.Now().Add(-time.Hour))
	if got := FindDownload(dir); got != now {
		t.Errorf("found %s, want %s", got, now)
	}
}
