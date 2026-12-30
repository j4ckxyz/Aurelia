package audio

import (
	"testing"
	"time"
)

// A track another program plays takes its time and makes no sound, and is
// not crossfaded with the songs about it.
func TestElsewhere(t *testing.T) {
	te := newTestEngine(t)
	a := &Track{ID: "a", Duration: 2 * time.Second, Elsewhere: true}
	b := te.track(t, "b", 880, 2, false)
	b2 := &Track{ID: "c", Duration: time.Second, Elsewhere: true}
	te.SetCrossfade(time.Second)
	te.Play(a, 0)
	te.SetNext(b)
	runs := map[string]uint64{}
	for ended := false; !ended; {
		select {
		case ev := <-te.events:
			switch {
			case ev.Kind == Failed:
				t.Fatal(ev.Err)
			case ev.Kind == Ended:
				ended = true
			case ev.TrackID == "b":
				runs["b"] = te.State().Run
				te.SetNext(b2)
			case ev.TrackID == "c":
				runs["c"] = te.State().Run
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the tracks did not end")
		}
	}
	te.sink.mu.Lock()
	got := te.sink.got
	te.sink.mu.Unlock()
	loud := func(from, to int) (n int) {
		for _, v := range got[2*from : 2*to] {
			if v != 0 {
				n++
			}
		}
		return n
	}
	// Two seconds of nothing, two of the tone, and one of nothing.
	if n := len(got) / 2; n < 5*testRate || n > 5*testRate+testRate/4 {
		t.Errorf("%.2f s in all, want 5", float64(n)/testRate)
	}
	if n := loud(0, 2*testRate); n > 0 {
		t.Errorf("%d samples sound in the silence before", n)
	}
	if n := loud(2*testRate+100, 4*testRate-100); n < 3*testRate {
		t.Errorf("the song between sounds for %d samples only", n)
	}
	if n := loud(4*testRate+100, 5*testRate); n > 0 {
		t.Errorf("%d samples sound in the silence after", n)
	}
	if runs["b"] == 0 || runs["c"] <= runs["b"] {
		t.Errorf("the runs are not told apart: %v", runs)
	}
}

func TestElsewhereSeek(t *testing.T) {
	ends := make(chan Event, 4)
	e := NewClock(44100, func(ev Event) { ends <- ev })
	defer e.Close()
	e.Play(&Track{ID: "a", Duration: time.Minute, Elsewhere: true}, 10*time.Second)
	time.Sleep(200 * time.Millisecond)
	st := e.State()
	if st.Position < 10*time.Second || st.Position > 11*time.Second || st.Loaded != 1 {
		t.Fatalf("at %v, loaded %v", st.Position, st.Loaded)
	}
	e.SeekTo(59800 * time.Millisecond)
	if n := e.State(); n.Run == st.Run || n.TrackID != "a" {
		t.Errorf("a move is not told: %+v", n)
	}
	select {
	case ev := <-ends:
		if ev.Kind != Ended {
			t.Errorf("%+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("it did not end")
	}
	e.Play(&Track{ID: "b", Elsewhere: true}, 0)
	if ev := <-ends; ev.Kind != Failed {
		t.Errorf("a track of no known length: %+v", ev)
	}
}

// A move in the last moments of a track, when the one after it is decoded
// already, moves the track playing, and the other still follows it.
func TestSeekNearTheEnd(t *testing.T) {
	te := newTestEngine(t)
	a, b := te.track(t, "a", 440, 8, true), te.track(t, "b", 880, 3, true)
	te.Play(a, 7*time.Second)
	te.SetNext(b)
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		te.mu.Lock()
		both := len(te.segs) > 1
		te.mu.Unlock()
		if both {
			break
		}
		if time.Now().After(end) {
			t.Skip("the second track was not decoded ahead")
		}
	}
	te.sink.mu.Lock()
	te.sink.got = nil
	te.sink.mu.Unlock()
	te.SeekTo(4 * time.Second)
	if st := te.State(); st.TrackID != "a" || st.Position < 4*time.Second || st.Position > 5*time.Second {
		t.Fatalf("moved, it is at %+v", st)
	}
	var changed int
	for ended := false; !ended; {
		select {
		case ev := <-te.events:
			switch ev.Kind {
			case TrackChanged:
				changed++
			case Ended:
				ended = true
			case Failed:
				t.Fatal(ev.Err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("it did not end")
		}
	}
	te.sink.mu.Lock()
	got := te.sink.got
	te.sink.mu.Unlock()
	if n := float64(len(got)/2) / testRate; n < 6.8 || n > 7.3 {
		t.Errorf("%.2f s sound after the move, want 7", n)
	}
	if low, high := amplitude(got, 440, testRate, 2*testRate), amplitude(got, 880, testRate, 2*testRate); low < 0.4 || high > 0.1 {
		t.Errorf("after the move sounds 440 Hz %.2f, 880 Hz %.2f", low, high)
	}
	if high := amplitude(got, 880, 5*testRate, 6*testRate); changed != 1 || high < 0.4 {
		t.Errorf("the next track: %d changes, 880 Hz %.2f", changed, high)
	}
}
