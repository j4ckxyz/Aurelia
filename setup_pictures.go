package main

import (
	"bytes"
	"embed"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"sync"

	"github.com/egoist/mygo/ui"
)

// The pictures of the steps of setting up Spotify: step-1, step-2 and
// step-3, as .png or .jpg, of Spotify's developer dashboard. A step
// without one shows none. See assets/spotify-setup/README.md.
//
//go:embed assets/spotify-setup
var setupFiles embed.FS

var setupPics = struct {
	sync.Mutex
	done map[int]bool
	bmp  map[int]*ui.Bitmap
	size map[int]image.Point
}{done: map[int]bool{}, bmp: map[int]*ui.Bitmap{}, size: map[int]image.Point{}}

// setupPicture returns the picture of a step and its size, decoded the
// first time it shows; nil when the app has none.
func setupPicture(n int) (*ui.Bitmap, int, int) {
	setupPics.Lock()
	defer setupPics.Unlock()
	if !setupPics.done[n] {
		setupPics.done[n] = true
		for _, ext := range []string{"png", "jpg"} {
			b, err := setupFiles.ReadFile(fmt.Sprintf("assets/spotify-setup/step-%d.%s", n, ext))
			if err != nil {
				continue
			}
			img, _, err := image.Decode(bytes.NewReader(b))
			if err != nil {
				continue
			}
			setupPics.bmp[n] = ui.NewBitmap(img)
			setupPics.size[n] = img.Bounds().Size()
			break
		}
	}
	sz := setupPics.size[n]
	return setupPics.bmp[n], sz.X, sz.Y
}
