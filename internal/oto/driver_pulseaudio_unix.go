// Copyright 2026 The Oto Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

//go:build !android && !darwin && !js && !windows && !nintendosdk && !playstation5

package oto

import (
	stdcontext "context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jfreymuth/pulse"
	"github.com/jfreymuth/pulse/proto"

	"aurelia/internal/oto/internal/mux"
)

type pulseContext struct {
	client *pulse.Client
	stream *pulse.PlaybackStream

	suspended bool
	closed    bool
	cond      *sync.Cond

	mux *mux.Mux
	err atomicError
}

func newPulseContext(sampleRate int, channelCount int, mux *mux.Mux, bufferSizeInBytes int, applicationName string, sinkName string) (*pulseContext, error) {
	c := &pulseContext{
		cond: sync.NewCond(&sync.Mutex{}),
		mux:  mux,
	}

	if applicationName == "" {
		if name, _ := os.Executable(); name != "" {
			applicationName = filepath.Base(name)
		} else {
			applicationName = "Oto"
		}
	}

	client, err := pulse.NewClient(pulse.ClientApplicationName(applicationName))
	if err != nil {
		return nil, fmt.Errorf("oto: PulseAudio client initialization failed: %w", err)
	}
	c.client = client

	options := []pulse.PlaybackOption{
		pulse.PlaybackMediaName(applicationName),
	}
	if sinkName != "" {
		sink, err := client.SinkByID(sinkName)
		if err != nil {
			client.Close()
			return nil, fmt.Errorf("oto: PulseAudio has no output %q: %w", sinkName, err)
		}
		options = append(options, pulse.PlaybackSink(sink))
	}
	switch channelCount {
	case 1:
		options = append(options, pulse.PlaybackMono)
	case 2:
		options = append(options, pulse.PlaybackStereo)
	default:
		c.client.Close()
		return nil, fmt.Errorf("oto: PulseAudio backend supports only mono or stereo output: %d", channelCount)
	}
	options = append(options, pulse.PlaybackSampleRate(sampleRate))
	{
		latency := float64(bufferSizeInBytes) / float64(sampleRate*channelCount*4)
		if latency <= 0 {
			// If no buffer size is specified, default to a 100ms latency.
			// Without this, PulseAudio uses its own large default buffer (~2s),
			// which causes a noticeable delay before audio starts playing.
			latency = 0.1
		}
		options = append(options, pulse.PlaybackLatency(latency))
	}

	stream, err := c.client.NewPlayback(pulse.Float32Reader(c.read), options...)
	if err != nil {
		c.client.Close()
		return nil, fmt.Errorf("oto: PulseAudio playback initialization failed: %w", err)
	}
	c.stream = stream
	// Start waits for the server to say that it plays, which one that goes
	// away meanwhile never does.
	started := make(chan struct{})
	go func() {
		c.stream.Start()
		close(started)
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		c.cond.L.Lock()
		c.closed = true
		c.cond.L.Unlock()
		c.client.Close()
		return nil, errors.New("oto: PulseAudio did not start to play")
	}

	return c, nil
}

// alive reports whether the server still answers. The
// stream is not asked: a connection cut short leaves no error in it, and
// it notes the others without a lock.
func (c *pulseContext) alive() bool {
	if c.err.Load() != nil {
		return false
	}
	err := c.client.RawRequest(&proto.GetServerInfo{}, &proto.GetServerInfoReply{})
	// One too busy to answer in time is still there.
	return err == nil || errors.Is(err, stdcontext.DeadlineExceeded)
}

func (c *pulseContext) read(buf []float32) (int, error) {
	if err := c.waitUntilResumed(); err != nil {
		return 0, err
	}
	c.cond.L.Lock()
	closed := c.closed
	c.cond.L.Unlock()
	if closed {
		return 0, pulse.EndOfData
	}

	c.mux.ReadFloat32s(buf)
	return len(buf), nil
}

// waitUntilResumed blocks while the context is suspended.
func (c *pulseContext) waitUntilResumed() error {
	c.cond.L.Lock()
	defer c.cond.L.Unlock()

	for c.suspended && !c.closed && c.err.Load() == nil {
		c.cond.Wait()
	}
	return c.err.Load()
}

// setSuspended updates the suspended state and wakes up a waiting reader.
func (c *pulseContext) setSuspended(suspended bool) error {
	c.cond.L.Lock()
	defer c.cond.L.Unlock()

	if err := c.err.Load(); err != nil {
		return err
	}
	if err := c.stream.Error(); err != nil {
		return fmt.Errorf("oto: PulseAudio error: %w", err)
	}

	c.suspended = suspended
	if !suspended {
		c.cond.Signal()
	}
	return nil
}

// Suspend stops the playback. Audio that the server has already buffered still plays.
func (c *pulseContext) Suspend() error {
	return c.setSuspended(true)
}

func (c *pulseContext) Resume() error {
	return c.setSuspended(false)
}

func (c *pulseContext) Err() error {
	if err := c.err.Load(); err != nil {
		return err
	}
	if err := c.stream.Error(); err != nil {
		return fmt.Errorf("oto: PulseAudio error: %w", err)
	}
	return nil
}

// Close ends the stream and the connection: the sound is dropped.
func (c *pulseContext) Close() error {
	c.cond.L.Lock()
	c.closed = true
	c.cond.Broadcast()
	c.cond.L.Unlock()
	c.stream.Stop()
	c.stream.Close()
	c.client.Close()
	return nil
}

// pulseDevices lists the outputs of the PulseAudio server, and the name of
// the one it plays on by default.
func pulseDevices() (devices []Device, err error) {
	client, err := pulse.NewClient(pulse.ClientApplicationName("Aurelia"))
	if err != nil {
		return nil, err
	}
	defer client.Close()
	// The sinks as the server describes them, with their properties.
	var sinks proto.GetSinkInfoListReply
	if err := client.RawRequest(&proto.GetSinkInfoList{}, &sinks); err != nil {
		return nil, err
	}
	def := ""
	if d, err := client.DefaultSink(); err == nil {
		def = d.ID()
	}
	for _, s := range sinks {
		name := s.Device
		if name == "" {
			name = s.SinkName
		}
		devices = append(devices, Device{ID: pulsePrefix + s.SinkName, Name: name, Default: s.SinkName == def, Headphones: pulseHeadphones(s)})
	}
	return devices, nil
}

// pulseHeadphones tells headphones as PulseAudio and PipeWire describe
// them: by their form factor, by Bluetooth, which nearly always is, or by
// the port playing, as a laptop's headphone jack.
func pulseHeadphones(s *proto.GetSinkInfoReply) bool {
	prop := func(key string) string {
		if v, ok := s.Properties[key]; ok {
			return strings.ToLower(v.String())
		}
		return ""
	}
	switch prop("device.form_factor") {
	case "headphone", "headset", "hands-free":
		return true
	case "speaker", "internal", "tv", "computer", "hifi", "car":
		return false
	}
	if prop("device.bus") == "bluetooth" || strings.HasPrefix(s.SinkName, "bluez_") {
		return true
	}
	if strings.Contains(strings.ToLower(s.ActivePortName), "headphone") {
		return true
	}
	return namedHeadphones(s.Device)
}
