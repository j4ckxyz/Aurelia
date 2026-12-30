// Package app is Aurelia itself: the window and its pages, the player and
// its queue, and what ties them to the servers, the system and Jams.
//
// It is one package because it is one thing: every page and part is of the
// App (app.go). What does not need the App is in a package of its own,
// beside this one.
package app

import (
	"context"
	"log"
	"os"
	"runtime"
	"runtime/debug"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"aurelia/internal/jellyfin"
)

// Run is the app, from its command line to its end.
func Run() {
	if commandLine(os.Args[1:]) {
		return
	}
	// A music player's heap is small and steady: collect it eagerly, so
	// that the app stays near the memory it needs.
	debug.SetGCPercent(15)
	debug.SetMemoryLimit(56 << 20)

	// One Aurelia at a time: opening it again shows the one running.
	// Development runs several, each with a directory of its own.
	single := os.Getenv("AURELIA_DIR") == ""
	if single && !mygo.App.RequestSingleInstanceLock() {
		return
	}
	jellyfin.Version = appVersion()
	a := newApp(appDirs(), false)
	if single {
		mygo.App.OnSecondInstance(func([]string, string) { a.show() })
	}
	mygo.App.SetMenu(a.menu())
	mygo.App.WhenReady(a.open)
	mygo.App.OnActivate(func(hasVisibleWindows bool) {
		if !hasVisibleWindows {
			a.show()
		}
	})
	mygo.App.OnWindowAllClosed(func() {
		// On macOS the music plays on with the window closed, as in
		// the system's own player.
		// With an icon in the tray it is the same elsewhere: the music
		// plays on, and the icon opens the window again.
		if runtime.GOOS != "darwin" && !a.settings.Tray {
			mygo.App.Quit()
		}
	})
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		a.quitting = true
		a.quit()
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

// open opens the window.
func (a *App) open() {
	a.systemDark = mygo.Theme.IsDark()
	a.applyMotion()
	opts := mygo.WindowOptions{
		Title:           "Aurelia",
		Width:           1240,
		Height:          800,
		MinWidth:        windowMinW,
		MinHeight:       windowMinH,
		StateKey:        "main",
		BackgroundColor: a.theme().Background.Hex(),
		Content:         ui.View(a.view),
	}
	// The view draws under the window's own buttons, which the system
	// draws: the traffic lights on macOS, Windows 11's caption buttons
	// (with their snap layouts) on Windows, and the desktop's own title
	// buttons on Linux, where a desktop that decorates windows itself
	// keeps its title bar.
	opts.TitleBarStyle = mygo.TitleBarHidden
	switch runtime.GOOS {
	case "darwin":
		opts.TrafficLightPosition = &mygo.Point{X: 18, Y: 18}
	default:
		// As tall as the top bar, whose middle the buttons share.
		opts.TitleBarHeight = topBarH
		// The menu bar shows with Alt or F10, and the app's menu button
		// opens the same menus; on Windows a window without a caption
		// opens them in a popup.
		opts.AutoHideMenuBar = true
	}
	a.native = true
	a.applyAppearance()
	win := mygo.NewWindow(opts)
	a.win = win
	a.opened.Store(true)
	a.listenForSwipes()
	a.rescale()
	win.OnMove(a.rescale)
	if runtime.GOOS == "darwin" {
		// Closing the window hides it, and the music plays on, as in
		// the system's own player; the Dock's icon shows it again.
		win.OnClose(func(e *mygo.CloseEvent) {
			if !a.quitting {
				e.PreventDefault()
				win.Hide()
			}
		})
	}
	win.OnClosed(func() { a.win = nil })
	// Leaving full screen by the system's own means leaves the stage.
	win.OnLeaveFullScreen(func() {
		a.update(func() {
			a.stage.full = false // the window is as it was
		})
	})
	mygo.Theme.OnUpdated(func() {
		// While the app forces the system's chrome to its theme's
		// appearance, that is all IsDark tells; once it follows the
		// system again, the change brings the system's own.
		dark := mygo.Theme.IsDark()
		a.update(func() {
			if a.appearance == mygo.ThemeSystem || a.appearance == "" {
				a.systemDark = dark
			}
		})
	})
	win.Update(a.drain) // what happened before there was a window
	if !a.started {
		a.started = true
		a.start()
		a.startUpdates()
		// What the system offers beyond the window is a courtesy: where
		// it fails, the player still plays.
		func() {
			defer func() {
				if err := recover(); err != nil {
					log.Printf("telling the system what plays: %v\n%s", err, debug.Stack())
				}
			}()
			a.system.init(a)
			a.mediaKeys()
		}()
		go a.keepHouse()
		go a.jamClock()
		go a.voiceClock()
		a.startTail()
	}
	a.debugHook()
}

// keepHouse does, every second, what must go on whether or not the
// window draws: a window that is hidden, covered or behind a locked
// screen builds no frames, and the music plays on. The system is told of
// the song that began meanwhile, and the server of how far it is.
func (a *App) keepHouse() {
	for range time.Tick(time.Second) {
		mygo.RunOnMain(func() {
			a.tellSystem()
			if a.player.playing() {
				a.player.reportProgress(false)
			}
			a.watchServer()
			a.watchOutput()
			a.player.tickSleep(time.Now())
			a.scrobbleTick(time.Now())
			// What a device playing in this computer's place does.
			if f := a.player.far; a.hasSpotify() && (f == nil && !a.playsSpotify() || f.isSpotify()) {
				a.spotifyTick()
			} else if f != nil && time.Since(f.polledAt) >= farPoll {
				a.pollFar()
			}
		})
	}
}

// jamClock keeps a Jam going, ten times a second whether or not the
// window draws: the host tells what changed, and a guest keeps in step.
func (a *App) jamClock() {
	for range time.Tick(100 * time.Millisecond) {
		if jamOn.Load() {
			mygo.RunOnMain(a.jamTick)
		}
	}
}

// show brings the window back, or opens one.
func (a *App) show() {
	if a.win == nil {
		a.open()
		return
	}
	a.win.Show()
	a.win.Focus()
}

// rescale notes the pixels per point of the display the window is on,
// for the size of the pictures to ask for.
func (a *App) rescale() {
	win := a.win
	if win == nil {
		return
	}
	b := win.Bounds()
	if s := mygo.Screen.DisplayMatching(b).ScaleFactor; s > 0 && s != a.scale {
		win.Update(func() { a.scale = s })
	}
}

// mediaKeys makes the keyboard's play, next and previous keys work while
// other apps are in front, where the system lets an app take them.
func (a *App) mediaKeys() {
	if a.system.handlesKeys() {
		return // the system sends them to the app playing, with what it shows of it
	}
	for key, fn := range map[string]func(){
		"MediaPlayPause":     func() { a.player.toggleHere() },
		"MediaNextTrack":     func() { a.player.skip() },
		"MediaPreviousTrack": func() { a.player.previous() },
	} {
		if err := mygo.GlobalShortcut.Register(key, func() { a.update(fn) }); err != nil {
			log.Printf("the %s key is not available: %v", key, err)
		}
	}
}

// quit tells the server the song stopped, and keeps the settings.
func (a *App) quit() {
	p := a.player
	if s := p.current(); s != nil && a.songClient(s) != nil && p.session != "" && !p.finished && p.far == nil {
		c := a.songClient(s)
		pb := jellyfin.Playback{SongID: s.ID, SessionID: p.session, Position: p.state().Position}
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		c.ReportStop(ctx, pb)
		cancel()
	}
	a.saveQueue()
	if sp := a.voice.sp; sp != nil {
		sp.Close()
	}
	if p.engine != nil {
		p.engine.Close()
	}
	a.saveSettings()
	a.closeTail()
	a.queueWrites.Wait() // the queue's file is written on another goroutine
}

// menuAccelerator is the key the menu bar shows for a command, and takes
// for it from the whole window. A key with no modifier, as Space or V, is
// left to the window's own shortcuts, which leave it to a field being
// typed in: the menu bar would take it from what is typed, on every page,
// the sign-in's too.
func menuAccelerator(cmd *command) string {
	k := cmd.keys[0]
	if cmd.id == "back" || cmd.id == "onward" {
		// The brackets: the arrows with Command move in a field's text,
		// which a menu would take them from.
		k = cmd.keys[1]
	}
	if k.mods == 0 {
		return ""
	}
	return k.accelerator()
}

// menu is the app's menu bar.
func (a *App) menu() *mygo.Menu {
	item := func(label, accel string, fn func()) *mygo.MenuItem {
		return &mygo.MenuItem{Label: label, Accelerator: accel, Click: func(*mygo.MenuItem, *mygo.Window) {
			a.update(fn)
		}}
	}
	// The commands of a menu, with their keys.
	of := func(title string) []*mygo.MenuItem {
		var items []*mygo.MenuItem
		for i := range commands {
			if cmd := &commands[i]; cmd.menu == title {
				accel := menuAccelerator(cmd)
				items = append(items, item(cmd.label, accel, func() { a.do(cmd) }))
			}
		}
		return items
	}
	return mygo.NewMenu([]*mygo.MenuItem{
		{Role: mygo.RoleAppMenu},
		{Label: "File", Submenu: []*mygo.MenuItem{
			item("Check for Updates…", "", func() {
				if a.signedIn() {
					a.goTo("/settings")
				}
				a.checkForUpdates(checkAsked)
			}),
		}},
		{Label: "Edit", Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleUndo},
			{Role: mygo.RoleRedo},
			mygo.Separator(),
			{Role: mygo.RoleCut},
			{Role: mygo.RoleCopy},
			{Role: mygo.RolePaste},
			{Role: mygo.RoleSelectAll},
		}},
		{Label: "View", Submenu: append(of("View"), mygo.Separator(), &mygo.MenuItem{Role: mygo.RoleToggleFullScreen})},
		{Label: "Playback", Submenu: of("Playback")},
		{Label: "Library", Submenu: of("Library")},
		{Role: mygo.RoleWindowMenu},
	})
}
