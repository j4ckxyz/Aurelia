package app

import (
	"net/http"
	"sync/atomic"
	"testing"
)

func TestLyricsFallBackToLRCLIB(t *testing.T) {
	var asked atomic.Int32
	ts := newServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		w.Write([]byte(`{"syncedLyrics":"[00:01.00] found it"}`))
	}))
	a := testApp(t)
	s := a.lib.Song("s1")
	s.HasLyrics = false
	// Off, the server's word is final, and LRCLIB is not asked.
	if lines, known := a.lyricLines(s); lines != nil || !known {
		t.Fatalf("with the setting off: %v, %v", lines, known)
	}
	if asked.Load() != 0 {
		t.Errorf("LRCLIB was asked with the setting off")
	}
	a.settings.Lrclib, a.settings.LrclibURL = true, ts.URL
	if _, known := a.lyricLines(s); known {
		t.Fatal("the answer was known before LRCLIB spoke")
	}
	wait(t, a, "LRCLIB's lyrics", func() bool { _, ok := a.lyrics.bySong[s.ID]; return ok })
	lines, known := a.lyricLines(s)
	if !known || len(lines) != 1 || lines[0].Text != "found it" {
		t.Errorf("the lyrics are %+v, %v", lines, known)
	}
	if n := asked.Load(); n != 1 {
		t.Errorf("LRCLIB was asked %d times", n)
	}
}
