package app

import (
	"os"
	"testing"

	"aurelia/internal/soloist/soloisttest"
)

func TestMain(m *testing.M) {
	if os.Getenv("AURELIA_FAKE_SOLOIST") != "" {
		os.Exit(soloisttest.Main(os.Args[1:])) // Aurelia ran it as Soloist
	}
	// The tests' Jams are reached on this computer, not through the
	// public relay.
	publicRelay = ""
	os.Exit(m.Run())
}
