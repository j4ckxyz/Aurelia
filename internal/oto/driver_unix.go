// Copyright 2021 The Oto Authors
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
	"errors"
	"fmt"
	"strings"
	"sync"

	"aurelia/internal/oto/internal/mux"
)

// unixBackend is the part of a context that talks to the actual audio device.
type unixBackend interface {
	Suspend() error
	Resume() error
	Err() error
	// Close stops the backend and gives its device back. The mixer it read
	// from stays.
	Close() error
}

// newALSAContext creates the ALSA fallback backend. driver_alsa_unix.go's init sets it on the
// platforms where that file is built; it is nil elsewhere (e.g. OpenBSD), in which case only the
// PulseAudio backend is attempted.
var newALSAContext func(sampleRate, channelCount int, mux *mux.Mux, bufferSizeInBytes int, device string) (unixBackend, error)

type context struct {
	mux     *mux.Mux
	backend unixBackend

	sampleRate, channelCount, bufferSizeInBytes int
	applicationName                             string

	// switching serializes the changes of device; backendMu guards backend.
	switching sync.Mutex
	backendMu sync.Mutex

	// deviceID is the device asked for, and lost counts the times in a row
	// that PulseAudio, which played, was looked for in vain: under
	// switching.
	deviceID string
	lost     int

	ready chan struct{}
	err   atomicError
}

// The devices are named "pulse:" and the name of a sink of PulseAudio, or
// "alsa:" and the name of a PCM of ALSA; "" is the system's default.
const (
	pulsePrefix = "pulse:"
	alsaPrefix  = "alsa:"
)

func newContext(sampleRate int, channelCount int, format mux.Format, bufferSizeInBytes int, applicationName string, deviceID string) (*context, chan struct{}, error) {
	ctx := &context{
		mux:               mux.New(sampleRate, channelCount, format),
		ready:             make(chan struct{}),
		sampleRate:        sampleRate,
		channelCount:      channelCount,
		bufferSizeInBytes: bufferSizeInBytes,
		applicationName:   applicationName,
		deviceID:          deviceID,
	}

	// Initializing a driver might take some time, so do it asynchronously.
	// PulseAudio is the default; if no server is reachable, fall back to ALSA.
	go func() {
		defer close(ctx.ready)
		b, err := ctx.open(deviceID)
		if err != nil && deviceID != "" {
			// The device chosen is not there: the default plays.
			b, err = ctx.open("")
		}
		if err != nil {
			ctx.err.Join(err)
			return
		}
		ctx.setBackend(b)
	}()

	return ctx, ctx.ready, nil
}

// open starts a backend on the device.
func (c *context) open(deviceID string) (unixBackend, error) {
	switch {
	case strings.HasPrefix(deviceID, alsaPrefix):
		if newALSAContext == nil {
			return nil, errors.New("oto: ALSA is not available")
		}
		return newALSAContext(c.sampleRate, c.channelCount, c.mux, c.bufferSizeInBytes, strings.TrimPrefix(deviceID, alsaPrefix))
	case strings.HasPrefix(deviceID, pulsePrefix):
		return newPulseContext(c.sampleRate, c.channelCount, c.mux, c.bufferSizeInBytes, c.applicationName, strings.TrimPrefix(deviceID, pulsePrefix))
	}
	pc, err0 := newPulseContext(c.sampleRate, c.channelCount, c.mux, c.bufferSizeInBytes, c.applicationName, "")
	if err0 == nil {
		return pc, nil
	}
	if newALSAContext == nil {
		return nil, err0
	}
	ac, err1 := newALSAContext(c.sampleRate, c.channelCount, c.mux, c.bufferSizeInBytes, "")
	if err1 == nil {
		return ac, nil
	}
	return nil, fmt.Errorf("oto: initialization failed: PulseAudio: %w; ALSA: %w", err0, err1)
}

// SetDevice moves the sound to another device, which the mixer goes on
// feeding: what plays continues there after a moment of silence. When the
// device cannot be opened the one before is opened again, and the error
// returned.
func (c *context) SetDevice(deviceID string) error {
	<-c.ready
	c.switching.Lock()
	defer c.switching.Unlock()
	c.deviceID = deviceID
	return c.reopen()
}

// reopen opens the device asked for, or the default in its place, instead
// of what is open. With neither there is no backend, which Check goes on
// looking for. The caller holds switching.
func (c *context) reopen() error {
	if old := c.setBackend(nil); old != nil {
		old.Close()
	}
	b, err := c.open(c.deviceID)
	if err != nil {
		var err2 error
		if b, err2 = c.open(""); err2 != nil {
			return errors.Join(err, err2)
		}
	}
	c.setBackend(b)
	return err
}

// setBackend puts a backend in the place of the one it returns.
func (c *context) setBackend(b unixBackend) unixBackend {
	c.backendMu.Lock()
	defer c.backendMu.Unlock()
	old := c.backend
	c.backend = b
	return old
}

// pulseTries is how many checks in a row look for PulseAudio alone after
// it went away: it is back in a moment, and ALSA would take the sound
// card from it meanwhile.
const pulseTries = 10

// Check sees whether the sound server still plays, and if it does not,
// as after it was restarted, opens it again: what plays goes on there. It
// reports whether it opened anything, and why it is not the device asked
// for.
func (c *context) Check() (reopened bool, err error) {
	select {
	case <-c.ready:
	default:
		return false, nil
	}
	if c.err.Load() != nil {
		return false, nil // there never was any sound
	}
	c.switching.Lock()
	defer c.switching.Unlock()
	switch b := c.current().(type) {
	case nil:
	case *pulseContext:
		if b.alive() {
			return false, nil
		}
		c.setBackend(nil)
		b.Close()
		c.lost = pulseTries
	default:
		if b.Err() == nil {
			return false, nil
		}
	}
	if c.lost > 0 {
		c.lost--
		if devs, err := pulseDevices(); err != nil || len(devs) == 0 {
			return false, nil // not back yet
		}
	}
	err = c.reopen()
	if c.current() == nil {
		return false, err
	}
	c.lost = 0
	return true, err
}

// current returns the backend, nil while it is being changed.
func (c *context) current() unixBackend {
	c.backendMu.Lock()
	defer c.backendMu.Unlock()
	return c.backend
}

func (c *context) Suspend() error {
	<-c.ready
	if b := c.current(); b != nil {
		return b.Suspend()
	}
	return nil
}

func (c *context) Resume() error {
	<-c.ready
	if b := c.current(); b != nil {
		return b.Resume()
	}
	return nil
}

func (c *context) Err() error {
	if err := c.err.Load(); err != nil {
		return err
	}

	select {
	case <-c.ready:
	default:
		return nil
	}

	if b := c.current(); b != nil {
		return b.Err()
	}
	return nil
}
