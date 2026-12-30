package audio

import (
	"sync"
	"time"
)

// NewClock is an engine without a sound card, that takes its sound at the
// pace a card would, and drops it: for tests of what plays when.
func NewClock(rate int, onEvent func(Event)) *Engine {
	e := newEngine(rate, onEvent)
	e.player = &clockSink{e: e}
	e.start()
	return e
}

type clockSink struct {
	e       *Engine
	mu      sync.Mutex
	playing bool
	gen     int
}

func (c *clockSink) Play() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.playing {
		return
	}
	c.playing = true
	c.gen++
	go c.run(c.gen)
}

func (c *clockSink) run(gen int) {
	buf := make([]byte, 0)
	last, owed := time.Now(), 0.0
	for {
		time.Sleep(5 * time.Millisecond)
		c.mu.Lock()
		on := c.playing && c.gen == gen
		c.mu.Unlock()
		if !on {
			return
		}
		now := time.Now()
		owed += now.Sub(last).Seconds() * float64(c.e.rate)
		last = now
		if n := int(owed); n > 0 {
			owed -= float64(n)
			if len(buf) < 8*n {
				buf = make([]byte, 8*n)
			}
			c.e.read(buf[:8*n])
		}
	}
}

func (c *clockSink) Pause()                         { c.mu.Lock(); c.playing = false; c.mu.Unlock() }
func (c *clockSink) IsPlaying() bool                { c.mu.Lock(); defer c.mu.Unlock(); return c.playing }
func (c *clockSink) Seek(int64, int) (int64, error) { return 0, nil }
func (c *clockSink) SetVolume(float64)              {}
func (c *clockSink) BufferedSize() int              { return 0 }
func (c *clockSink) SetBufferSize(int)              {}
