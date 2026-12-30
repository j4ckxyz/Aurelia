//go:build !android && !darwin && !js && !windows && !nintendosdk && !playstation5

package oto

import (
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"aurelia/internal/oto/internal/mux"
)

// countingReader is a tone that counts how much of it was taken.
type countingReader struct {
	sineReader
	n atomic.Int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.sineReader.Read(p)
	c.n.Add(int64(n))
	return n, err
}

// The sound goes on once the sound server is back, whether it ended in
// good order or was killed, and with no server there meanwhile. The test
// runs a PulseAudio of its own, apart from the desktop's.
func TestPulseRestart(t *testing.T) {
	if _, err := exec.LookPath("pulseaudio"); err != nil {
		if os.Getenv("AURELIA_REQUIRE_PULSE") != "" {
			t.Fatal(err)
		}
		t.Skip("no PulseAudio here")
	}
	dir, err := os.MkdirTemp("", "aurelia-pulse-") // a short path, as a socket needs
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s")
	t.Setenv("PULSE_SERVER", "unix:"+socket)
	serve := func() *exec.Cmd {
		t.Helper()
		os.Remove(socket)
		cmd := exec.Command("pulseaudio", "-n", "--daemonize=no", "--use-pid-file=no", "--exit-idle-time=-1", "--disable-shm=yes",
			"-L", "module-null-sink sink_name=aurelia_test", "-L", "module-native-protocol-unix auth-anonymous=1 socket="+socket)
		cmd.Env = append(os.Environ(), "HOME="+dir, "XDG_RUNTIME_DIR="+dir, "XDG_CONFIG_HOME="+dir, "PULSE_SERVER=", "DBUS_SESSION_BUS_ADDRESS=")
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		for range 100 {
			if devs, err := pulseDevices(); err == nil && len(devs) > 0 {
				return cmd
			}
			time.Sleep(50 * time.Millisecond)
		}
		cmd.Process.Kill()
		t.Fatal("PulseAudio did not start")
		return nil
	}
	server := serve()
	t.Cleanup(func() { server.Process.Kill(); server.Wait() })

	ctx, ready, err := newContext(44100, 2, mux.Format(FormatFloat32LE), 0, "Aurelia test", pulsePrefix+"aurelia_test")
	if err != nil {
		t.Fatal(err)
	}
	<-ready
	if err := ctx.Err(); err != nil {
		t.Fatal(err)
	}
	src := &countingReader{}
	player := (&Context{context: ctx}).NewPlayer(src)
	player.Play()
	plays := func() bool {
		was := src.n.Load()
		for range 40 {
			time.Sleep(50 * time.Millisecond)
			if src.n.Load()-was > 44100*8/2 { // half a second of it
				return true
			}
		}
		return false
	}
	if !plays() {
		t.Fatal("nothing plays to begin with")
	}
	if again, err := ctx.Check(); again || err != nil {
		t.Fatalf("a server that is well was opened again: %v", err)
	}
	for _, sig := range []os.Signal{os.Interrupt, os.Kill} {
		server.Process.Signal(sig)
		server.Wait()
		// Away for a while: nothing to open, and ALSA is not taken.
		for range 3 {
			if again, _ := ctx.Check(); again {
				t.Fatalf("%v: something was opened with the server away", sig)
			}
		}
		server = serve()
		again, err := ctx.Check()
		if !again || err != nil {
			t.Fatalf("%v: the server that is back was not opened: %v, %v", sig, again, err)
		}
		if !plays() {
			t.Fatalf("%v: nothing plays on the server that is back", sig)
		}
	}
	player.Pause()
}
