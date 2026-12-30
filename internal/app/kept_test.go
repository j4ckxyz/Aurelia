package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Damaged files of the app's own cost nothing: the copy is read, and the
// damaged one is set aside.
func TestDamagedSettings(t *testing.T) {
	d := dirs{data: t.TempDir()}
	s := defaultSettings()
	s.Theme, s.MaxBitrate, s.DeviceID = "nord", 320, "mine"
	if err := s.save(d); err != nil {
		t.Fatal(err)
	}
	for name, damage := range map[string]string{
		"cut short": `{"deviceId":"mine","maxBit`,
		"empty":     "",
		"zeros":     strings.Repeat("\x00", 512),
	} {
		if err := os.WriteFile(d.settingsFile(), []byte(damage), 0o600); err != nil {
			t.Fatal(err)
		}
		got := loadSettings(d)
		if got.DeviceID != "mine" || got.MaxBitrate != 320 {
			t.Errorf("%s: the settings are lost: device %q, bitrate %d", name, got.DeviceID, got.MaxBitrate)
		}
		if b, _ := os.ReadFile(d.settingsFile() + ".damaged"); string(b) != damage {
			t.Errorf("%s: the damaged file was not set aside", name)
		}
		if err := got.save(d); err != nil {
			t.Fatal(err)
		}
	}
	// What a save leaves out is not in the copy either.
	s.DeviceID = "another"
	s.save(d)
	for _, f := range []string{d.settingsFile(), copyOf(d.settingsFile())} {
		if b, _ := os.ReadFile(f); strings.Contains(string(b), "mine") {
			t.Errorf("%s still holds what was replaced", filepath.Base(f))
		}
		if st, err := os.Stat(f); err != nil {
			t.Error(err)
		} else if filepath.Separator == '/' && st.Mode().Perm() != 0o600 {
			t.Errorf("%s is readable by others: %v", filepath.Base(f), st.Mode())
		}
	}
	// A value of a kind this version does not expect costs only itself.
	os.WriteFile(d.settingsFile(), []byte(`{"deviceId":"mine","maxBitrate":"a lot"}`), 0o600)
	if got := loadSettings(d); got.DeviceID != "mine" {
		t.Errorf("one wrong value lost the rest: %q", got.DeviceID)
	}
}

// Songs downloaded stay whatever becomes of the list of them.
func TestDamagedDownloads(t *testing.T) {
	for _, tc := range []struct {
		name string
		do   func(list string)
	}{
		{"damaged", func(l string) { os.WriteFile(l, []byte(`{"songs":[{"id"`), 0o644) }},
		{"damaged, and its copy", func(l string) {
			os.WriteFile(l, nil, 0o644)
			os.WriteFile(copyOf(l), nil, 0o644)
		}},
		{"gone, and its copy", func(l string) { os.Remove(l); os.Remove(copyOf(l)) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp(t)
			src := filepath.Join(t.TempDir(), "song")
			os.WriteFile(src, []byte("music"), 0o644)
			for _, id := range []string{"s1", "s2", "elsewhere"} {
				if err := a.downloads.store.Import(id, src); err != nil {
					t.Fatal(err)
				}
			}
			for _, id := range []string{"s1", "s2"} {
				a.downloads.songs[id], a.downloads.done[id] = a.lib.Song(id), true
			}
			a.downloads.unlisted["elsewhere"] = true
			a.downloads.save()
			tc.do(a.downloads.file)

			b := newApp(a.dirs, true)
			t.Cleanup(b.queueWrites.Wait)
			b.setLibrary(a.lib)
			if n := len(b.downloads.store.Keys()); n != 3 {
				t.Fatalf("%d of the 3 songs are still on the disk", n)
			}
			if !b.downloads.done["s1"] || !b.downloads.done["s2"] {
				t.Errorf("the songs are not listed again: %v", b.downloads.done)
			}
			// And so in the run after.
			c := newApp(a.dirs, true)
			t.Cleanup(c.queueWrites.Wait)
			if n := len(c.downloads.store.Keys()); n != 3 || !c.downloads.done["s1"] {
				t.Errorf("in the run after, %d songs are there, listed: %v", n, c.downloads.done)
			}
			c.downloads.removeAll()
			if keys := c.downloads.store.Keys(); len(keys) != 0 {
				t.Errorf("removing all leaves %v", keys)
			}
		})
	}
}

// With the window closed to the tray, what the engine and the network
// tell the app is heard, in order.
func TestUpdatesWithoutAWindow(t *testing.T) {
	a := testApp(t)
	main := make(chan func(), 16)
	was := onMain
	onMain = func(fn func()) { main <- fn }
	defer func() { onMain = was }()
	a.opened.Store(true) // and closed since: a.win is nil
	var got []int
	for i := range 3 {
		a.update(func() { got = append(got, i) })
	}
	for range 3 {
		select {
		case fn := <-main:
			fn()
		case <-time.After(5 * time.Second):
			t.Fatal("what was told with the window closed was never run")
		}
	}
	if len(got) != 3 || got[0] != 0 || got[2] != 2 {
		t.Errorf("ran %v, not 0 1 2", got)
	}
}
