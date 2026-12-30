package app

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"aurelia/assets"
	"aurelia/internal/library"
)

// The sizes of the window's parts, in points.
const (
	sidebarW  = 228
	queueW    = 320
	topBarH   = 52
	playerH   = 78
	pagePad   = 28
	tilePad   = 8
	tileMin   = 148 // the least width of an album in a grid
	thumbArt  = 48  // pictures in rows
	tileArt   = 160 // pictures in grids
	heroArt   = 208 // the picture of the page
	bigArt    = 300 // the picture of the song playing, by its lyrics
	rowHeight = 52
)

// frame prepares a frame: the theme, the toasts, and what follows the
// route.
func (a *App) frame(c *ui.Context) {
	a.images.Tick()
	a.spotty.services = c.Services()
	if a.editing != nil && !strings.HasPrefix(a.router.Path(), "/theme/") {
		a.editing = nil // left without saving
	}
	t := a.theme()
	key := fmt.Sprintf("%p %d", t, a.themeGen)
	if a.pal == nil || a.palFor != key {
		a.pal, a.palFor = newPalette(t), key
	}
	c.SetTheme(a.pal.widgets)
	a.applyAppearance()
	a.followTheme()
	root := c.Root().Background(a.pal.bg).TextColor(a.pal.text)
	// Theme files dropped on the window are imported.
	if files := root.DroppedFiles(); len(files) > 0 {
		a.importThemeFiles(files)
	}
	for _, t := range toasts {
		c.AddToast(t)
	}
	toasts = toasts[:0]
	for _, id := range closedToasts {
		c.CloseToast(id)
	}
	closedToasts = closedToasts[:0]
	a.search.follow(a)
	if a.downloads.busy() {
		c.After(300 * time.Millisecond) // the rings of what downloads fill
	}
}

// view builds the window.
func (a *App) view(c *ui.Context) {
	a.followSystem(c)
	a.frame(c)
	if a.updates.offer {
		// A new version, found as the app opened, before anything else.
		a.updatePage(c)
		a.toastLayer(c, 16)
		return
	}
	if a.login.adding {
		a.loginPage(c)
		a.toastLayer(c, 16)
		return
	}
	if !a.signedIn() {
		if a.jam.guest != nil {
			a.jamOnlyView(c)
			return
		}
		a.loginPage(c)
		a.jamDialog(c)
		a.tailInviteDialog(c)
		a.toastLayer(c, 16)
		return
	}
	if a.stage.on && !a.stage.mini {
		a.stagePage(c)
		a.toastLayer(c, 16)
		return
	}
	if w, _ := c.Size(); w < narrowW {
		a.narrow = true
	} else {
		a.narrow, a.sidebarPeek = false, false
	}
	a.cursor.begin(a.router.Location())
	root := ui.Column(c).Fill()
	a.shortcuts(c, root)
	if a.cursor.wake {
		a.cursor.wake = false
		c.After(time.Millisecond) // the rows scrolled to are built in the next frame
	}
	a.remember()
	a.tellSystem()
	root.Children(func() {
		ui.Row(c).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
			if a.sidebarShown(c) {
				a.sidebar(c)
			}
			content := ui.Column(c).Grow(1).MinWidth(0)
			a.swiping.can = a.canNavigate
			content.HandleInput(a.swipeInput(a.navigate))
			if a.router.Path() == "/home" {
				// A wash of the accent from the top, which Home scrolls over.
				content.LinearGradient(ui.LinearGradient{From: a.pal.accent.Alpha(0.2), To: a.pal.accent.Alpha(0), Angle: 180, End: 0.5, Oklab: true})
			}
			content.Children(func() {
				a.topBar(c)
				// A page comes in a little way up; the one before goes at
				// once. Keyed by its path, not its query: typing a search
				// does not move the page.
				ui.Column(c.Key("page:" + a.router.Path())).Grow(1).MinHeight(0).Transition(tween(pageIn)).Children(func() {
					a.router.View(c, func(r *ui.Route) { a.route(c, r) })
				})
				a.swipeArrow(c)
			})
			if a.queueShown(c) {
				a.queuePanel(c)
			}
		})
		a.farStrip(c)
		a.jamStrip(c)
		a.playerBar(c)
	})
	bottom := float32(playerH + 14)
	if a.player.far != nil {
		bottom += farStripH
	}
	if a.jam.in() {
		bottom += jamStripH
	}
	a.shareDialog(c)
	a.infoDialog(c)
	a.promptDialog(c)
	a.pickerDialog(c)
	a.jamDialog(c)
	a.tailInviteDialog(c)
	a.toastLayer(c, bottom)
}

// sections are the parts of the library the sidebar leads to: the page
// each opens at, and what the pages inside it begin with.
var sections = []struct{ root, under string }{
	{"/home", ""}, {"/albums", "/album/"}, {"/artists", "/artist/"}, {"/songs", ""},
	{"/genres", "/genre/"}, {"/genres", "/decade/"}, {"/genres", "/listening"},
	{"/favorites", ""}, {"/playlists", "/playlist/"}, {"/downloads", ""},
}

// sectionOf returns the section a page is in, "" for the pages of none.
func sectionOf(path string) string {
	for _, s := range sections {
		if path == s.root || s.under != "" && strings.HasPrefix(path, s.under) {
			return s.root
		}
	}
	return ""
}

// remember keeps the page each section shows, for the sidebar to come
// back to.
func (a *App) remember() {
	if sec := sectionOf(a.router.Path()); sec != "" {
		if a.lastIn == nil {
			a.lastIn = map[string]string{}
		}
		a.lastIn[sec] = a.router.Location()
	}
}

// openSection shows a section where it was left; from inside it, its
// first page.
func (a *App) openSection(root string) {
	if sectionOf(a.router.Path()) == root {
		a.goTo(root)
		return
	}
	if at := a.lastIn[root]; at != "" {
		a.goTo(at)
		return
	}
	a.goTo(root)
}

// toastLayer shows the app's messages in its own look, at the right
// above bottom, clear of the player's buttons.
func (a *App) toastLayer(c *ui.Context, bottom float32) {
	p := a.pal
	ui.ToastViewportBase(c, func(viewport ui.Element, shown []ui.Toast) {
		viewport.Padding(16, 18, bottom).AlignItems(ui.End).Gap(8)
		for _, t := range shown {
			toast := ui.ToastBase(c.Key(t.ID), t)
			toast.Root.Row().AlignItems(ui.Start).Gap(10).Padding(11, 12, 11, 14).MaxWidth(380).Radius(p.radius+2).
				Background(p.surface).Border(1, p.border).Shadow(0, 8, 28, 0, p.shadow).
				Transition(ui.ElementTransition{Enter: &ui.Motion{Y: 10}, Exit: &ui.Motion{}, Duration: 140 * time.Millisecond})
			toast.Root.Children(func() {
				if t.Type == "error" {
					ui.Icon(c, assets.Icon("circle-alert")).Size(16, 16).TextColor(p.danger).Margin(1, 0, 0)
				} else {
					ui.Icon(c, assets.Icon("check")).Size(16, 16).TextColor(p.accent).Margin(1, 0, 0)
				}
				ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
					ui.Text(c, t.Title).FontWeight(600).TextColor(p.text)
					if t.Description != "" {
						ui.Text(c, t.Description).FontSize(12).TextColor(p.muted).MaxLines(4)
					}
				})
				if t.Action != "" {
					act := toast.ActionButton().Height(26).Padding(0, 12).Radius(13).Background(p.accent).Shrink(0)
					if act.Hovered() {
						act.Background(p.accentHover)
					}
					act.Children(func() { ui.Text(c, t.Action).FontSize(12).FontWeight(600).TextColor(p.onAcc) })
				}
				cl := toast.CloseButton().Size(22, 22).Radius(11).Label("Dismiss")
				if cl.Hovered() {
					cl.Background(p.hover)
				}
				cl.Children(func() { ui.Icon(c, assets.Icon("x")).Size(13, 13).TextColor(p.muted) })
			})
		}
	})
}

// route builds the page of the route.
func (a *App) route(c *ui.Context, r *ui.Route) {
	switch {
	case r.Match("/home"):
		r.Title("Home")
		a.homePage(c)
	case r.Match("/albums"):
		r.Title("Albums")
		a.albumsPage(c)
	case r.Match("/album/{id}"):
		a.albumPage(c, r)
	case r.Match("/artists"):
		r.Title("Artists")
		a.artistsPage(c)
	case r.Match("/artist/{id}"):
		a.artistPage(c, r)
	case r.Match("/songs"):
		r.Title("Songs")
		a.songsPage(c)
	case r.Match("/listening"):
		r.Title("Your listening")
		a.listeningPage(c)
	case r.Match("/genres"):
		r.Title("Browse")
		a.genresPage(c)
	case r.Match("/genre/{slug}"):
		r.Title("Genre")
		a.facetPage(c, "genre", r.Param("slug"))
	case r.Match("/decade/{year}"):
		r.Title(r.Param("year") + "s")
		a.facetPage(c, "decade", r.Param("year"))
	case r.Match("/playlists"):
		r.Title("Playlists")
		a.playlistsPage(c)
	case r.Match("/playlist/{id}"):
		a.playlistPage(c, r)
	case r.Match("/favorites"):
		r.Title("Favorites")
		a.favoritesPage(c)
	case r.Match("/downloads"):
		r.Title("Downloads")
		a.downloadsPage(c)
	case r.Match("/search"):
		r.Title("Search")
		a.searchPage(c, r)
	case r.Match("/lyrics"):
		r.Title("Lyrics")
		a.lyricsPage(c)
	case r.Match("/equalizer"):
		r.Title("Equalizer")
		a.equalizerPage(c)
	case r.Match("/settings"):
		r.Title("Settings")
		a.settingsPage(c)
	case r.Match("/shortcuts"):
		r.Title("Keyboard shortcuts")
		a.shortcutsPage(c)
	case r.Match("/theme/{id}"):
		r.Title("Edit theme")
		a.themeEditorPage(c, r.Param("id"))
	default:
		a.emptyState(c, "circle-alert", "Nothing here", "This page does not exist.")
	}
}

// goTo shows a page, unless it shows.
func (a *App) goTo(path string) {
	if a.router.Location() != path {
		a.router.Push(path)
	}
}

func (a *App) setVolume(v float64) {
	if a.player.far != nil {
		a.farVolume(max(0, min(1, v)))
		return
	}
	a.settings.Volume = max(0, min(1, v))
	a.settings.Muted = false
	a.player.applyVolume()
	a.saveSettings()
}

// The window adapts to its width: under narrowW the sidebar is put away
// until its button asks for it, under queueMinW the queue has no room
// beside the page, and the player's bar drops what matters least first.
const (
	narrowW    = 760
	queueMinW  = 920
	sidebarMin = 170
	sidebarMax = 380
	// The least size of the window: a page of two albums across, and the
	// player's bar.
	windowMinW = 480
	windowMinH = 420
)

// sidebarWidth is the width of the sidebar: the user's, or its own.
func (a *App) sidebarWidth() float32 {
	if w := a.settings.SidebarW; w > 0 {
		return float32(max(sidebarMin, min(sidebarMax, w)))
	}
	return sidebarW
}

// sidebarShown reports whether the sidebar shows: where the user has it
// in a window with room for it, and when asked for in a narrow one.
func (a *App) sidebarShown(c *ui.Context) bool {
	if w, _ := c.Size(); w < narrowW {
		return a.sidebarPeek
	}
	return !a.settings.SidebarHidden
}

// toggleSidebar puts the sidebar away, or brings it back.
func (a *App) toggleSidebar() {
	if a.narrow {
		a.sidebarPeek = !a.sidebarPeek
		return
	}
	a.settings.SidebarHidden = !a.settings.SidebarHidden
	a.saveSettings()
}

// queueShown reports whether the queue shows beside the page.
func (a *App) queueShown(c *ui.Context) bool {
	w, _ := c.Size()
	return a.settings.QueueOpen && w >= queueMinW
}

// contentWidth is the width pages have, for grids to count their columns.
func (a *App) contentWidth(c *ui.Context) float32 {
	w, _ := c.Size()
	if a.sidebarShown(c) {
		w -= a.sidebarWidth()
	}
	if a.queueShown(c) {
		w -= queueW
	}
	return max(w, 280)
}

// columns is how many tiles fit a row of a page.
func (a *App) columns(c *ui.Context) int {
	w := a.contentWidth(c) - 2*(pagePad-tilePad)
	return max(2, int(w/tileMin))
}

// pixels returns the size to ask the server for a picture shown at dip
// points: one of a few sizes, so that pictures are shared between pages.
func (a *App) pixels(dip float32) int {
	need := float64(dip) * a.scale
	for _, px := range []int{48, 96, 160, 320, 512, 768} {
		if float64(px) >= need*0.9 {
			return px
		}
	}
	return 1024
}

// imageKey names a picture at a size, as the name of its file. A tag
// that cannot be part of one, as Spotify's addresses, goes by a hash.
func imageKey(id, tag string, px int) string {
	if len(tag) > 48 || strings.ContainsAny(tag, "/:|=?&\\") {
		sum := sha256.Sum256([]byte(tag))
		tag = hex.EncodeToString(sum[:12])
	}
	return fmt.Sprintf("%s-%s-%d", id, tag, px)
}

// picture returns the picture of an item, or nil while it loads or when
// it has none.
func (a *App) picture(id, tag string, dip float32) *ui.Bitmap {
	if a.pictures != nil {
		return a.pictures(id)
	}
	px := a.pixels(dip)
	u := a.imageURL(id, tag, px)
	if u == "" {
		return nil
	}
	return a.images.Get(imageKey(id, tag, px), u)
}

// art builds the picture of an item in a box the caller sizes: the
// picture once it is there, an icon until then and for items without
// one. over builds what lies over it.
func (a *App) art(c *ui.Context, id, tag string, dip float32, glyph string, over func()) ui.Element {
	p := a.pal
	box := ui.Box(c).Background(p.artwork).Clip().Shrink(0)
	bmp := a.picture(id, tag, dip)
	box.Children(func() {
		if bmp != nil {
			// Keyed by the picture, so that one that comes late or changes
			// fades in, and the one it replaces fades out.
			ui.Image(c.Key("pic:"+id+tag), bmp).Absolute().Top(0).Left(0).Right(0).Bottom(0).Fit(ui.Cover).Transition(tween(picturesIn))
		} else {
			ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Center().Children(func() {
				ui.Icon(c, assets.Icon(glyph)).FontSize(max(16, min(dip*0.3, 56))).TextColor(p.faint)
			})
		}
		if over != nil {
			over()
		}
	})
	return box
}

// sidebar builds the navigation: the history buttons at its top, by the
// window's controls, the parts of the library, and the playlists.
func (a *App) sidebar(c *ui.Context) {
	p := a.pal
	bar := c.TitleBar()
	ui.Column(c.Key("sidebar")).Width(a.sidebarWidth()).Shrink(0).Transition(tween(sidebarIn)).Background(p.sidebar).BorderWidth(0, 1, 0, 0).BorderColor(p.border).Children(func() {
		a.sidebarHandle(c)
		ui.Row(c).Height(topBarH).Shrink(0).Padding(0, 10, 0, max(bar.Left+4, 12)).Gap(2).DragWindow().Children(func() {
			if bar.Left == 0 {
				a.appMenuButton(c)
			}
			ui.Spacer(c)
			a.sidebarButton(c, true)
			a.historyButton(c, false)
			a.historyButton(c, true)
		})
		ui.Column(c).Padding(4, 10, 8).Gap(1).Shrink(0).Children(func() {
			a.navItem(c, "house", "Home", "/home", "")
			a.navItem(c, "disc-3", "Albums", "/albums", "/album/")
			a.navItem(c, "mic-vocal", "Artists", "/artists", "/artist/")
			a.navItem(c, "music", "Songs", "/songs", "")
			a.navItem(c, "library", "Browse", "/genres", "/genre/")
			a.navItem(c, "heart", "Favorites", "/favorites", "")
			a.navItem(c, "list-music", "Playlists", "/playlists", "/playlist/")
			if a.hasJellyfin() {
				a.navItem(c, "circle-arrow-down", "Downloads", "/downloads", "")
			}
		})
		ui.Scroll(c).Grow(1).MinHeight(0).Padding(4, 10, 10).Gap(1).Children(func() {
			head := func(title string) {
				ui.Text(c, title).FontSize(11).FontWeight(600).LetterSpacing(0.6).TextColor(p.faint).Padding(10, 10, 6)
			}
			shown := false
			for _, pin := range a.settings.Pinned {
				name, path, glyph, ok := a.pinned(pin)
				if !ok {
					continue
				}
				if !shown {
					head("PINNED")
					shown = true
				}
				a.navItemAs(c, "pin:"+path, glyph, name, path, "").ContextMenu(func(m *ui.Menu) { a.pinMenu(m, pin.Kind, pin.ID, pin.Name) })
			}
			playlists := a.playlists()
			if len(playlists) > 0 {
				ui.Text(c, "PLAYLISTS").FontSize(11).FontWeight(600).LetterSpacing(0.6).TextColor(p.faint).Padding(10, 10, 6)
			}
			for _, pl := range playlists {
				a.takeSongs(a.sidebarPlaylist(c, pl), pl)
			}
		})
		ui.Column(c).Padding(8, 10, 10).Gap(1).Shrink(0).BorderWidth(1, 0, 0, 0).BorderColor(p.border).Children(func() {
			a.syncStatus(c)
			a.navItem(c, "settings", "Settings", "/settings", "/theme/")
		})
	})
}

// sidebarButton puts the sidebar away, or brings it back.
func (a *App) sidebarButton(c *ui.Context, shown bool) {
	glyph, label := "panel-left-open", "Show the sidebar"
	if shown {
		glyph, label = "panel-left-close", "Hide the sidebar"
	}
	if a.iconButton(c, glyph, label, 30, 16).Clicked() {
		a.toggleSidebar()
	}
}

// sidebarHandle is the edge of the sidebar, which the pointer drags to
// make it wider or narrower; a double click gives it its own width back.
func (a *App) sidebarHandle(c *ui.Context) {
	h := ui.Box(c).Attach(ui.AnchorTopRight, ui.AnchorTopRight).Right(-3).Width(7).HeightPercent(100).Cursor(ui.CursorResizeColumn).Label("Resize the sidebar")
	if h.Hovered() || h.Pressed() {
		h.Children(func() {
			ui.Box(c).Width(2).HeightPercent(100).Margin(0, 0, 0, 2).Background(a.pal.accent.Alpha(0.7))
		})
	}
	switch dx, _, dragged := h.Dragged(); {
	case h.DoubleClicked():
		a.settings.SidebarW = 0
		a.saveSettings()
	case dragged && dx != 0:
		// The width follows the pointer, not the sum of its steps, which
		// would drift once it is past the least or the most.
		a.sidebarDrag += dx
		a.settings.SidebarW = int(max(sidebarMin, min(sidebarMax, a.sidebarFrom+a.sidebarDrag)))
		a.sidebarDirty = true
	case !h.Pressed():
		a.sidebarFrom, a.sidebarDrag = a.sidebarWidth(), 0
		if a.sidebarDirty {
			a.sidebarDirty = false
			a.saveSettings()
		}
	}
}

// historyButton goes back or forward through the pages shown; a right
// click lists them.
func (a *App) historyButton(c *ui.Context, forward bool) {
	p := a.pal
	var b ui.Element
	if forward {
		b = ui.ForwardButton(c, a.router)
	} else {
		b = ui.BackButton(c, a.router)
	}
	b.Size(30, 30).Padding(0).Radius(15).Background(ui.Transparent).Border(0, ui.Transparent).FontSize(17)
	switch {
	case b.IsDisabled():
		b.TextColor(p.faint)
	case b.Pressed():
		b.Background(p.active).TextColor(p.text)
	case b.Hovered():
		b.Background(p.hover).TextColor(p.text)
	default:
		b.TextColor(p.muted)
	}
}

// navItem is a row of the sidebar that shows a page.
func (a *App) navItem(c *ui.Context, glyph, label, path, under string) ui.Element {
	return a.navItemAs(c, path, glyph, label, path, under)
}

// navItemAs is navItem under a key of its own, for a page the sidebar
// lists twice.
func (a *App) navItemAs(c *ui.Context, key, glyph, label, path, under string) ui.Element {
	return a.navItemNoted(c, key, glyph, label, "", path, under)
}

// navItemNoted is navItemAs with a note after the label, in quieter text.
func (a *App) navItemNoted(c *ui.Context, key, glyph, label, note, path, under string) ui.Element {
	p := a.pal
	at := a.router.Path()
	active := at == path || (under != "" && strings.HasPrefix(at, under))
	b := ui.ButtonBase(c.Key(key)).Height(32).Padding(0, 10).Gap(10).Radius(p.radius).Justify(ui.Start).Shrink(0).Label(label)
	fg := p.muted
	switch {
	case active:
		b.Background(p.surface)
		fg = p.text
	case b.Hovered():
		b.Background(p.hover.Alpha(0.6))
		fg = p.text
	}
	b.Children(func() {
		if pic := assets.ColorIcon(glyph); pic != nil {
			ui.Image(c, pic).Size(18, 18).Shrink(0)
		} else if glyph != "" {
			ig := fg
			if active {
				ig = p.accent
			}
			ui.Icon(c, assets.Icon(glyph)).Size(17, 17).TextColor(ig)
		}
		ui.Text(c, label).TextColor(fg).FontWeight(500).SingleLine().Grow(1).MinWidth(0)
		if note != "" {
			ui.Text(c, note).FontSize(11).TextColor(p.faint).SingleLine().Shrink(0)
		}
	})
	if b.Clicked() {
		if sectionOf(path) == path {
			a.openSection(path) // where it was left; clicked again, its first page
		} else {
			a.goTo(path)
		}
		a.sidebarPeek = false // in a narrow window it was only asked for
	}
	return b
}

// syncStatus tells of the library being read, or of why it could not be.
func (a *App) syncStatus(c *ui.Context) {
	p := a.pal
	switch {
	case a.syncing:
		ui.Row(c).Height(30).Padding(0, 10).Gap(10).Children(func() {
			spin := ui.Icon(c, assets.Icon("loader-circle")).Size(15, 15).TextColor(p.muted)
			spin.Rotate(spin.Loop("spin", time.Second, ui.Linear) * 360)
			label := "Updating library…"
			if a.progress.Total > 0 {
				label = fmt.Sprintf("Updating library… %d%%", 100*a.progress.Done/a.progress.Total)
			}
			ui.Text(c, label).FontSize(12).TextColor(p.muted).SingleLine()
		})
	case a.syncErr != "":
		b := ui.ButtonBase(c).Height(30).Padding(0, 10).Gap(10).Radius(p.radius).Justify(ui.Start).Tooltip(a.syncErr + " Click to try again.")
		if b.Hovered() {
			b.Background(p.hover.Alpha(0.6))
		}
		b.Children(func() {
			ui.Icon(c, assets.Icon("circle-alert")).Size(15, 15).TextColor(p.warning)
			ui.Text(c, "Library not updated").FontSize(12).TextColor(p.muted).SingleLine()
		})
		if b.Clicked() {
			a.sync()
		}
	}
}

// topBar holds the search field, over the pages.
func (a *App) topBar(c *ui.Context) {
	p := a.pal
	left := float32(pagePad)
	away := !a.sidebarShown(c)
	if away {
		left = max(c.TitleBar().Left+4, 12)
	}
	right := float32(16)
	if !a.queueShown(c) {
		// The system's buttons at the right of the window are over it.
		right = max(right, c.TitleBar().Right+8)
	}
	ui.Row(c).Height(topBarH).Shrink(0).Padding(0, right, 0, left).Gap(8).DragWindow().Children(func() {
		if away {
			ui.Row(c).Gap(2).Shrink(0).Margin(0, 4, 0, 0).Children(func() {
				a.sidebarButton(c, false)
				a.historyButton(c, false)
				a.historyButton(c, true)
			})
		}
		a.search.field(a, c)
		ui.Spacer(c)
		if a.offline {
			// The server does not answer: what is downloaded plays.
			b := ui.ButtonBase(c).Height(28).Padding(0, 12, 0, 10).Gap(7).Radius(14).Background(p.surface).Shrink(0).
				Tooltip("The server is not answering. Downloaded songs still play. Click to try again.")
			if b.Hovered() {
				b.Background(p.hover)
			}
			b.Children(func() {
				ui.Icon(c, assets.Icon("wifi-off")).Size(14, 14).TextColor(p.warning)
				ui.Text(c, "Offline").FontSize(12).FontWeight(600).TextColor(p.muted)
			})
			if b.Clicked() {
				a.sync()
			}
		}
	})
	_ = p
}

// emptyState fills a page that has nothing to show.
func (a *App) emptyState(c *ui.Context, glyph, title, detail string) {
	p := a.pal
	ui.Column(c).Grow(1).Center().Gap(10).Padding(40).Children(func() {
		ui.Icon(c, assets.Icon(glyph)).Size(40, 40).TextColor(p.faint)
		ui.Text(c, title).FontSize(17).FontWeight(600).Margin(8, 0, 0)
		if detail != "" {
			ui.Text(c, detail).TextColor(p.muted).TextAlign(ui.Center).MaxWidth(420)
		}
	})
}

// loading fills a page whose library is still coming.
func (a *App) loadingOr(c *ui.Context, glyph, title, detail string) {
	if a.syncing && a.lib.IsEmpty() {
		p := a.pal
		ui.Column(c).Grow(1).Center().Gap(14).Children(func() {
			spin := ui.Icon(c, assets.Icon("loader-circle")).Size(28, 28).TextColor(p.muted)
			spin.Rotate(spin.Loop("spin", time.Second, ui.Linear) * 360)
			ui.Text(c, "Reading your library…").TextColor(p.muted)
		})
		return
	}
	a.emptyState(c, glyph, title, detail)
}

// artistLink is the ID of the artist a song or an album leads to: one the
// library has a page for.
func (a *App) artistOf(ids ...[]string) string {
	for _, list := range ids {
		for _, id := range list {
			if a.lib.Artist(id) != nil {
				return id
			}
		}
	}
	// Spotify has a page for every artist, which it is asked for.
	if a.hasSpotify() {
		for _, list := range ids {
			for _, id := range list {
				if id != "" && a.spotifyItem(id) {
					return id
				}
			}
		}
	}
	return ""
}

// songMenu is the menu of a song, wherever it shows.
func (a *App) songMenu(m *ui.Menu, s *library.Song) {
	guest := a.jamGuest() // which tells of the songs it adds itself
	if m.Item("Play Next").Chosen() {
		a.player.playNext([]*library.Song{s})
		if !guest {
			a.toast("Playing next")
		}
	}
	if m.Item("Add to Queue").Chosen() {
		a.player.enqueue([]*library.Song{s})
		if !guest {
			a.toast("Added to the queue")
		}
	}
	if a.foreign(s) {
		// A song of another's server, in a Jam: this server knows nothing
		// of it.
		m.Separator()
		if m.Item("Share as a Picture…").Chosen() {
			a.shareSong(s)
		}
		if m.Item("Song Info…").Chosen() {
			a.openInfo(s)
		}
		return
	}
	a.addToPlaylistMenu(m, []*library.Song{s}, s.Name, "")
	m.Separator()
	if s.AlbumID != "" && m.Item("Go to Album").Chosen() {
		a.goTo("/album/" + s.AlbumID)
	}
	if id := a.artistOf(s.ArtistIDs, s.AlbumArtistIDs); id != "" && m.Item("Go to Artist").Chosen() {
		a.goTo("/artist/" + id)
	}
	m.Separator()
	if m.Item("Share as a Picture…").Chosen() {
		a.shareSong(s)
	}
	if !a.spotifySong(s) && m.Item("Start Radio").Chosen() {
		a.startRadio("Songs", s.ID, s.Name, s)
	}
	if m.Item("Song Info…").Chosen() {
		a.openInfo(s)
	}
	label := "Add to Favorites"
	if s.Favorite {
		label = "Remove from Favorites"
	}
	if m.Item(label).Chosen() {
		a.setFavorite(s.ID, &s.Favorite, !s.Favorite)
	}
	if a.spotifySong(s) {
		// Spotify's songs are not kept anywhere but in its app.
	} else if st, _ := a.downloads.state(s.ID); st == dlNone {
		if m.Item("Download").Chosen() {
			a.downloads.add(s)
		}
	} else if m.Item("Remove Download").Disabled(a.downloads.held(s.ID)).Chosen() {
		a.downloads.remove(s)
	}
}

// albumMenu is the menu of an album.
func (a *App) albumMenu(m *ui.Menu, al *library.Album) {
	songs := a.lib.AlbumSongs(al.ID)
	if al.Partial {
		// Its songs are read as it plays.
		if m.Item("Play").Chosen() {
			a.playAlbum(al, false)
		}
		if m.Item("Shuffle").Chosen() {
			a.playAlbum(al, true)
		}
		songs = nil
	} else {
		if m.Item("Play").Disabled(len(songs) == 0).Chosen() {
			a.player.play(songs, 0)
		}
		if m.Item("Shuffle").Disabled(len(songs) == 0).Chosen() {
			a.player.playShuffled(songs)
		}
	}
	if m.Item("Play Next").Disabled(len(songs) == 0).Chosen() {
		a.player.playNext(songs)
		a.toast("Playing next")
	}
	if m.Item("Add to Queue").Disabled(len(songs) == 0).Chosen() {
		a.player.enqueue(songs)
		a.toast("Added to the queue")
	}
	a.addToPlaylistMenu(m, songs, al.Name, "")
	m.Separator()
	if id := a.artistOf(al.ArtistIDs); id != "" && m.Item("Go to Artist").Chosen() {
		a.goTo("/artist/" + id)
	}
	if !a.spotifyItem(al.ID) && m.Item("Start Radio").Chosen() {
		a.startRadio("Albums", al.ID, al.Name, nil)
	}
	a.pinMenu(m, "album", al.ID, al.Name)
	if m.Item("Share as a Picture…").Chosen() {
		a.shareAlbum(al)
	}
	m.Separator()
	label := "Add to Favorites"
	if al.Favorite {
		label = "Remove from Favorites"
	}
	if m.Item(label).Chosen() {
		a.setFavorite(al.ID, &al.Favorite, !al.Favorite)
	}
	if a.spotifyItem(al.ID) {
		// Spotify's songs are not kept anywhere but in its app.
	} else if st, _ := a.downloads.group(songs); st == dlNone {
		if m.Item("Download").Disabled(len(songs) == 0).Chosen() {
			a.downloads.addAlbum(al, songs)
		}
	} else if m.Item("Remove Download").Chosen() {
		a.downloads.removeAlbum(al)
	}
}
