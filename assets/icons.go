// Package assets holds the pictures built into Aurelia: its icons and
// logo, and those of the steps of setting up Spotify.
package assets

import (
	"bytes"
	"embed"
	"strings"

	"github.com/egoist/mygo/ui"
)

// The icons are Lucide's (assets/icons/LICENSE), but for brand-jellyfin
// and brand-spotify, the marks of the services, which are Simple Icons'
// (CC0, simpleicons.org); the logo is Aurelia's own.
//
//go:embed icons/*.svg icons/color/*.svg logo.svg
var iconFiles embed.FS

var icons = map[string]*ui.SVG{}

// Icon returns an icon by its Lucide name. A name ending in "-fill" is
// the icon with its shapes filled, as the play button's.
func Icon(name string) *ui.SVG {
	if s, ok := icons[name]; ok {
		return s
	}
	file, fill := strings.CutSuffix(name, "-fill")
	path := "icons/" + file + ".svg"
	if file == "logo" {
		path = "logo.svg"
	}
	data, err := iconFiles.ReadFile(path)
	if err != nil {
		panic("no icon named " + name)
	}
	if fill {
		data = bytes.Replace(data, []byte(`fill="none"`), []byte(`fill="currentColor"`), 1)
	}
	s := ui.MustParseSVG(data)
	icons[name] = s
	return s
}

// ColorIcon returns the picture of an icon in the colors of the thing it
// shows, as the sidebar has them, or nil when it has none: they are drawn
// after Lucide's shapes (assets/icons/color).
func ColorIcon(name string) *ui.SVG {
	key := "color/" + name
	if s, ok := icons[key]; ok {
		return s
	}
	var s *ui.SVG
	if data, err := iconFiles.ReadFile("icons/" + key + ".svg"); err == nil {
		s = ui.MustParseSVG(data)
	}
	icons[key] = s
	return s
}
