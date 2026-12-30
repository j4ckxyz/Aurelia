// Aurelia is a music player for Jellyfin, in MyGo's native UI: no
// webview, one small binary, and a library kept on disk so that every
// page shows at once.
//
//	go tool mygo dev      the app, rebuilt as the code changes
//	go test ./...         the packages, and the view without a window
//	go tool mygo build    the app for this platform, in build/
//
// The app itself is in internal/app.
package main

import "aurelia/internal/app"

func main() { app.Run() }
