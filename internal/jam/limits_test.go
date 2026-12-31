package jam

import (
	"context"
	"encoding/json"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"aurelia/internal/library"
)

// heapGrowth is the most the heap grew by while fn ran, as looked at every
// millisecond.
func heapGrowth(fn func()) uint64 {
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	before, most := ms.HeapAlloc, uint64(0)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(time.Millisecond):
				var ms runtime.MemStats
				runtime.ReadMemStats(&ms)
				most = max(most, ms.HeapAlloc)
			}
		}
	})
	fn()
	close(stop)
	wg.Wait()
	return most - min(before, most)
}

// say connects to a host and sends it texts, as anyone on the network can;
// it returns once the host has hung up, or a while after. After a hello it
// waits to be let in, as a guest does: until then the host reads no more
// than a hello is, and would hang up on a longer ask right behind it.
func say(t *testing.T, h *Host, texts ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws://"+h.ln.Addr().String()+"/ws", nil)
	if err != nil {
		t.Error(err)
		return
	}
	defer conn.CloseNow()
	for _, s := range texts {
		conn.Write(ctx, websocket.MessageText, []byte(s)) // the host may have hung up
		for in := !strings.HasPrefix(s, `{"t":"hello"`); !in; {
			msg, err := readMsg(ctx, conn)
			if err != nil {
				t.Errorf("not let in: %v", err)
				return
			}
			in = msg.T == tWelcome
		}
	}
	for {
		if _, _, err := conn.Read(ctx); err != nil {
			if ctx.Err() != nil {
				t.Error("the host listens on")
			}
			return
		}
	}
}

// A stranger's message, of any size, takes little memory: before the hello
// the host reads no more than a hello is.
func TestStrangerMemory(t *testing.T) {
	h := newHost(t)
	big := `{"t":"ask","ask":{"songs":[` + strings.Repeat("{},", 8<<20/3) + `{}]}}`
	if grew := heapGrowth(func() { say(t, h, big) }); grew > 48<<20 {
		t.Errorf("a stranger's message of 8 MB took %d MB", grew>>20)
	}
	if n := len(h.Members()); n != 0 {
		t.Errorf("%d in the Jam", n)
	}
}

// A guest's ask is read as far as an ask goes.
func TestGuestAsks(t *testing.T) {
	asked := make(chan Ask, 1)
	h := newHost(t, func(h *Host) { h.OnAsk = func(_ Member, a Ask) { asked <- a } })
	hello := `{"t":"hello","hello":{"proto":` + string('0'+rune(Proto)) + `,"name":"Bo","server":"../x","code":"` + h.Code() + `"}}`
	many := `{"t":"ask","ask":{"op":"add","songs":[{"sv":"srv","id":"s1","name":"One","seconds":200}` + strings.Repeat(",{}", 300_000) + `]}}`
	go say(t, h, hello, many, `{"t":"bye"}`)
	var a Ask
	if grew := heapGrowth(func() {
		select {
		case a = <-asked:
		case <-time.After(20 * time.Second):
			t.Error("the ask never came")
		}
	}); grew > 48<<20 {
		t.Errorf("a guest's message took %d MB", grew>>20)
	}
	if len(a.Songs) != maxAskSongs || a.Op != OpAdd || a.Songs[0].Name != "One" || a.Songs[0].Server != "srv" || a.Songs[0].Seconds != 200 {
		t.Errorf("asked %s of %d songs, the first %+v", a.Op, len(a.Songs), a.Songs[:min(1, len(a.Songs))])
	}
	// Places without end are not a guest's.
	say(t, h, hello, `{"t":"ask","ask":{"op":"move","at":[0`+strings.Repeat(",0", 400)+`]}}`)
	select {
	case a := <-asked:
		t.Errorf("asked %d places", len(a.At))
	default:
	}
}

// Songs that come over the network are cleaned.
func TestCleanSong(t *testing.T) {
	s := Song{Server: "srv", Song: library.Song{ID: "../../etc/passwd", ImageItem: "a/../b", ImageTag: "t", AlbumID: "al", ArtistIDs: []string{"ar"}, Name: strings.Repeat("é", 1000), Seconds: -1}}
	s.clean()
	if s.ID != "" || s.ImageItem != "" || s.AlbumID != "" || s.ArtistIDs != nil || len(s.Name) > 400 || strings.ContainsRune(s.Name, 0xfffd) || s.Seconds != 0 {
		t.Errorf("cleaned: %+v", s)
	}
	for tag, ok := range map[string]bool{
		"640=ab67616d0000b273ff|300=ab67616d00001e02ff":        true,
		"640=https://mosaic.scdn.co/640/ab":                    true,
		"0=https://image-cdn-ak.spotifycdn.com/image/ab":       true,
		"640=http://192.168.1.1/reboot":                        false,
		"640=https://evil.example/scdn.co":                     false,
		"640=https://i.scdn.co@evil.example/x":                 false,
		"640=ab67616d0000b273ff|300=https://evilscdn.co/image": false,
	} {
		s := Song{Server: SpotifyServer, Song: library.Song{ID: "4uLU6hMCjMI75M1A2tKUQC", AlbumID: "6N9PS4QXF1D0OWPk0Sxtb4", ImageTag: tag}}
		s.clean()
		if (s.ImageTag != "") != ok || s.AlbumID == "" {
			t.Errorf("%s: %+v", tag, s)
		}
	}
	// What a guest is sent, too: the host is anyone as well.
	var st State
	json.Unmarshal([]byte(`{"queue":[{"k":"x","s":{"sv":"a/b","id":"ok"}},{"k":"y"}]}`), &st)
	for i := range st.Queue {
		st.Queue[i].Song.clean()
	}
	if st.Queue[0].Song.Server != "" || st.Queue[0].Song.ID != "ok" {
		t.Errorf("%+v", st.Queue[0].Song)
	}
}

// Someone who asks to come in and gives up is asked for no more.
func TestRequestEnds(t *testing.T) {
	asked, ended := make(chan string, 1), make(chan string, 1)
	h := newHost(t, func(h *Host) {
		h.OnRequest = func(r Request) { asked <- r.ID }
		h.OnRequestEnd = func(id string) { ended <- id }
	})
	ctx, cancel := context.WithCancel(context.Background())
	go Join(ctx, h.ln.Addr().String(), Hello{Name: "Bo"}, Handlers{})
	id := <-asked
	cancel()
	select {
	case e := <-ended:
		if e != id {
			t.Errorf("%s ended, %s asked", e, id)
		}
	case <-time.After(5 * time.Second):
		t.Error("who gave up is asked for still")
	}
}
