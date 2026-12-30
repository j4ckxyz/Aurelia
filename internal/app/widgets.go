package app

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"

	"aurelia/assets"
	"aurelia/internal/library"
)

// tile is a picture over a title and a line under it, as an album in a
// grid: it opens on a click, and the button on its picture plays it.
type tile struct {
	key        string
	id, tag    string
	glyph      string
	title, sub string
	round      bool // the picture is a disc, as an artist's
	// owners are the accounts of what it shows, whose services are marked
	// beside its line.
	owners library.Owners
	play   func()
	open   func()
	menu   func(m *ui.Menu)
}

func (a *App) tile(c *ui.Context, t tile) {
	p := a.pal
	b := ui.ButtonBase(c.Key(t.key)).Column().AlignItems(ui.Stretch).Justify(ui.Start).
		Grow(1).Basis(0).MinWidth(0).Padding(tilePad).Gap(0).Radius(p.radius + 4).Cursor(ui.CursorPointer).Label(t.title)
	hovered := b.Hovered()
	if hovered {
		b.Background(p.surface)
	}
	b.Transition(fade)
	played := false
	b.Children(func() {
		pic := a.art(c, t.id, t.tag, tileArt, t.glyph, func() {
			if t.play == nil || !hovered {
				return
			}
			// The play button, over the picture's corner.
			pb := ui.ButtonBase(c.Key("play")).Size(42, 42).Radius(21).Transition(tween(risesIn)).Attach(ui.AnchorBottomRight, ui.AnchorBottomRight).Right(8).Bottom(8).
				Background(p.accent).Shadow(0, 4, 12, 0, p.shadow).Label("Play " + t.title).Cursor(ui.CursorPointer)
			if pb.Hovered() {
				pb.Background(p.accentHover)
			}
			pb.Children(func() {
				ui.Icon(c, assets.Icon("play-fill")).Size(17, 17).TextColor(p.onAcc).Margin(0, 0, 0, 2)
			})
			if pb.Clicked() {
				played = true
			}
		}).AspectRatio(1)
		if t.round {
			pic.Radius(999)
		} else {
			pic.Radius(p.radius)
		}
		title := ui.Text(c, t.title).FontWeight(600).SingleLine().Margin(10, 0, 0)
		if t.round {
			title.TextAlign(ui.Center)
		}
		if t.sub != "" {
			line := ui.Row(c).Gap(5).Margin(2, 0, 2).AlignItems(ui.Center)
			if t.round {
				line.Justify(ui.Center)
			}
			line.Children(func() {
				a.sourceMark(c, t.owners, t.id, 11)
				sub := ui.Text(c, t.sub).FontSize(12).TextColor(p.muted).SingleLine().Shrink(1).MinWidth(0)
				if t.round {
					sub.TextAlign(ui.Center)
				}
			})
		}
	})
	if t.menu != nil {
		b.ContextMenu(t.menu)
	}
	if a.cursorItem(b, t.open) {
		b.Background(p.surface)
	}
	switch {
	case played:
		t.play()
	case b.Clicked():
		t.open()
	}
}

func (a *App) albumTile(c *ui.Context, al *library.Album, sub string) {
	if sub == "" {
		sub = al.Artist
	}
	a.tile(c, tile{
		key: al.ID, id: al.ID, tag: al.ImageTag, glyph: "disc-3", title: al.Name, sub: sub, owners: al.Owners,
		play: func() { a.playAlbum(al, false) },
		open: func() { a.goTo("/album/" + al.ID) },
		menu: func(m *ui.Menu) { a.albumMenu(m, al) },
	})
}

func (a *App) artistTile(c *ui.Context, ar *library.Artist) {
	a.tile(c, tile{
		key: ar.ID, id: ar.ID, tag: ar.ImageTag, glyph: "mic-vocal", title: ar.Name, round: true, owners: ar.Owners,
		sub:  count(len(a.lib.ArtistAlbums(ar.ID)), "album", "albums"),
		play: func() { a.player.play(a.artistSongs(ar.ID), 0) },
		open: func() { a.goTo("/artist/" + ar.ID) },
		menu: func(m *ui.Menu) { a.artistMenu(m, ar) },
	})
}

func (a *App) playlistTile(c *ui.Context, pl *library.Playlist) {
	a.tile(c, tile{
		key: pl.ID, id: pl.ID, tag: pl.ImageTag, glyph: "list-music", title: pl.Name, owners: pl.Owners,
		sub:  count(pl.Songs, "song", "songs"),
		play: func() { a.playPlaylist(pl, playNow) },
		open: func() { a.goTo("/playlist/" + pl.ID) },
		menu: func(m *ui.Menu) { a.playlistMenu(m, pl) },
	})
}

// tileRow lays n tiles out in a row of cols columns; a row with fewer
// keeps their width.
func tileRow(c *ui.Context, n, cols int, build func(i int)) {
	ui.Row(c).AlignItems(ui.Start).Padding(0, pagePad-tilePad).Children(func() {
		for i := 0; i < cols; i++ {
			if i < n {
				build(i)
			} else {
				ui.Box(c).Grow(1).Basis(0).MinWidth(0)
			}
		}
	})
}

// playAlbum plays an album from its first song, or shuffled.
func (a *App) playAlbum(al *library.Album, shuffled bool) {
	songs := a.lib.AlbumSongs(al.ID)
	if len(songs) == 0 || al.Partial {
		// The library's songs are still coming, or the album is known
		// only in part: ask for its songs.
		a.fetchAlbumSongs(al.ID, func(songs []*library.Song) {
			if shuffled {
				a.player.playShuffled(songs)
			} else {
				a.player.play(songs, 0)
			}
		})
		return
	}
	if shuffled {
		a.player.playShuffled(songs)
	} else {
		a.player.play(songs, 0)
	}
}

// artistSongs returns the songs of an artist's albums in order, the
// newest album first, then the songs on others' albums.
func (a *App) artistSongs(id string) []*library.Song {
	var out []*library.Song
	for _, al := range a.lib.ArtistAlbums(id) {
		out = append(out, a.lib.AlbumSongs(al.ID)...)
	}
	seen := make(map[*library.Song]bool, len(out))
	for _, s := range out {
		seen[s] = true
	}
	for _, s := range a.lib.ArtistSongs(id) {
		if !seen[s] {
			out = append(out, s)
		}
	}
	return out
}

// songRow is how a song shows in a list.
type songRow struct {
	song *library.Song
	// number shows in place of the picture, as in an album; 0 shows the
	// picture.
	number int
	// showAlbum adds the album's column.
	showAlbum bool
	// hideArtist leaves the artist out, as in an album all by one.
	hideArtist bool
	// hideDownloaded leaves out the mark of a song downloaded, where all
	// are: a download on its way or failed still shows.
	hideDownloaded bool
	play           func()
	// extra adds items at the top of the row's menu.
	extra func(m *ui.Menu)
	// list is the songs of the list the row is at place at of: they are
	// chosen with clicks, and dragged.
	list []*library.Song
	at   int
	// move, when set, lets songs of the list be dragged to another place
	// in it: those at places from go before the one at place to, the
	// number of songs for the end.
	move func(from []int, to int)
}

func (a *App) songRow(c *ui.Context, r songRow) ui.Element {
	p := a.pal
	s := r.song
	cur := a.player.current()
	current := cur != nil && cur.ID == s.ID
	row := ui.Row(c).Height(rowHeight).Padding(0, 12).Gap(12).Radius(p.radius).Margin(0, pagePad-12)
	hovered := row.Hovered()
	page := ""
	chosen, dragging := false, false
	if r.list != nil {
		page = a.router.Location()
		chosen = a.chosen.has(page, r.at, s.ID)
		row.Drag(&songDrag{a: a, page: page, list: r.list, at: r.at})
		dragging = row.Dragging()
	}
	switch {
	case chosen:
		row.Background(p.selection)
	case hovered:
		row.Background(p.surface)
	}
	if dragging {
		row.Opacity(0.4) // where it was, as it goes with the pointer
	}
	titleColor := p.text
	switch {
	case current:
		titleColor = p.accent
	case (a.offline || a.songOffline(s)) && !a.downloads.done[s.ID]:
		titleColor = p.faint // not here, and its server is away
	}
	play := false
	row.Children(func() {
		// The lead: a number or the picture, the play button over it
		// under the pointer.
		lead := ui.Box(c).Size(40, 40).Center().Shrink(0)
		lead.Children(func() {
			switch {
			case hovered:
				// On the song playing it pauses and plays on, as starting
				// it again from the top is not what is meant.
				glyph, label, nudge := "play-fill", "Play "+s.Name, float32(1)
				if current && a.player.playing() {
					glyph, label, nudge = "pause-fill", "Pause "+s.Name, 0
				}
				b := ui.ButtonBase(c).Size(32, 32).Radius(16).Label(label)
				if b.Hovered() {
					b.Background(p.hover)
				}
				b.Children(func() {
					ui.Icon(c, assets.Icon(glyph)).Size(14, 14).TextColor(p.text).Margin(0, 0, 0, nudge)
				})
				if b.Clicked() {
					if current && !a.player.finished {
						a.player.toggle()
					} else {
						play = true
					}
				}
			case current:
				a.playingBars(c, 18)
			case r.number > 0:
				ui.Textf(c, "%d", r.number).TextColor(p.muted).FontFeatures("tnum")
			default:
				a.art(c, s.ImageItem, s.ImageTag, thumbArt, "music", nil).Size(40, 40).Radius(max(p.radius-3, 3))
			}
		})
		ui.Column(c).Grow(3).Basis(0).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, s.Name).TextColor(titleColor).FontWeight(500).SingleLine()
			artist := !r.hideArtist && s.Artist != ""
			if artist || a.mixedServices() {
				ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
					a.sourceMark(c, s.Owners, s.ID, 11)
					if artist {
						ui.Text(c, s.Artist).FontSize(12).TextColor(p.muted).SingleLine().Shrink(1).MinWidth(0)
					}
				})
			}
		})
		if r.showAlbum {
			ui.Text(c, s.Album).TextColor(p.muted).SingleLine().Grow(2).Basis(0).MinWidth(0)
		}
		// Whether it is downloaded, or how far.
		ui.Box(c).Size(16, 16).Center().Shrink(0).Children(func() {
			if st, part := a.downloads.state(s.ID); st != dlNone && !(st == dlDone && r.hideDownloaded) {
				a.downloadMark(c, st, part, 16)
			}
		})
		// The heart shows on favorites, and under the pointer.
		heart := ui.Box(c).Size(30, 30).Center().Shrink(0)
		heart.Children(func() {
			if !s.Favorite && !hovered {
				return
			}
			glyph, label := "heart", "Add to Favorites"
			if s.Favorite {
				glyph, label = "heart-fill", "Remove from Favorites"
			}
			if a.toggleIcon(c, glyph, label, s.Favorite, 30, 15).Clicked() {
				a.setFavorite(s.ID, &s.Favorite, !s.Favorite)
			}
		})
		ui.Text(c, clock(s.Duration())).TextColor(p.muted).FontFeatures("tnum").Width(44).TextAlign(ui.End).Shrink(0)
	})
	if r.move != nil {
		a.dropBetween(row, r)
	}
	row.ContextMenu(func(m *ui.Menu) {
		// On a song chosen with others, the menu is of them all.
		if r.list != nil {
			if places := a.chosen.places(page, r.list, r.at); len(places) > 1 {
				a.songsMenu(m, songsAt(r.list, places))
				return
			}
		}
		if m.Item("Play").Chosen() && r.play != nil {
			a.playRow(r.play)
		}
		if r.extra != nil {
			r.extra(m)
		}
		a.songMenu(m, s)
	})
	if a.cursorItem(row, r.play) {
		row.Background(p.surface)
	}
	if r.list != nil && row.Clicked() {
		a.chosen.click(page, r.list, r.at, row.ClickModifiers())
	}
	if (play || row.DoubleClicked()) && r.play != nil {
		a.playRow(r.play)
	}
	return row
}

// playRow plays a song from its row: in a Jam a guest is, that song
// alone is added.
func (a *App) playRow(play func()) {
	a.player.fromRow = true
	defer func() { a.player.fromRow = false }()
	play()
}

// dropBetween makes a song's row take songs of its list dragged to it:
// they go before it, or after it under its lower half, where a line
// shows them going.
func (a *App) dropBetween(row ui.Element, r songRow) {
	// to returns where the songs would go, and whether that moves them.
	to := func(d *songDrag) (int, []int, bool) {
		at := r.at
		if _, y, _ := row.PointerPosition(); y > rowHeight/2 {
			at++
		}
		from := d.places()
		return at, from, d.from(r.list) && !(len(from) == 1 && (at == from[0] || at == from[0]+1))
	}
	if d, ok := ui.DragOver[*songDrag](row); ok {
		if at, _, moves := to(d); moves {
			below, accent := at > r.at, a.pal.accent
			row.DrawOver(func(g *ui.Painter, b ui.Rect) {
				y := b.Y
				if below {
					y += b.H
				}
				g.Fill(ui.Rect{X: b.X, Y: y - 1, W: b.W, H: 2}, accent, 1)
			})
		}
	}
	if d, ok := ui.Drop[*songDrag](row); ok {
		if at, from, moves := to(d); moves {
			r.move(from, at)
		}
	}
}

// listHeader heads the columns of a list of songs.
func (a *App) listHeader(c *ui.Context, lead string, showAlbum bool) {
	p := a.pal
	ui.Row(c).Height(30).Padding(0, 12).Gap(12).Margin(0, pagePad-12).BorderWidth(0, 0, 1, 0).BorderColor(p.border).Children(func() {
		head := func(s string) ui.Element {
			return ui.Text(c, s).FontSize(11).FontWeight(600).LetterSpacing(0.6).TextColor(p.faint).SingleLine()
		}
		head(lead).Width(40).TextAlign(ui.Center).Shrink(0)
		head("TITLE").Grow(3).Basis(0)
		if showAlbum {
			head("ALBUM").Grow(2).Basis(0)
		}
		ui.Box(c).Size(16+12+30, 1).Shrink(0)
		ui.Box(c).Width(44).Shrink(0).AlignItems(ui.End).Children(func() {
			ui.Icon(c, assets.Icon("clock")).Size(13, 13).TextColor(p.faint)
		})
	})
}

// pageTitle heads a page: its name, a line under it, and what its
// builder adds at the right.
func (a *App) pageTitle(c *ui.Context, title, sub string, right func()) {
	p := a.pal
	ui.Row(c).Padding(8, pagePad, 14).Gap(12).AlignItems(ui.End).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
			ui.Text(c, title).FontSize(28).FontWeight(700).SingleLine()
			if sub != "" {
				ui.Text(c, sub).TextColor(p.muted).SingleLine()
			}
		})
		if right != nil {
			right()
		}
	})
}

// sortSelect is the drop-down that orders a page.
func (a *App) sortSelect(c *ui.Context, key string, value *string, options []string) bool {
	changed := false
	ui.Row(c).Gap(8).Shrink(0).Children(func() {
		ui.Text(c, "Sort by").TextColor(a.pal.muted).SingleLine()
		if ui.Select(c.Key(key), value, options).Width(170).Changed() {
			changed = true
		}
	})
	return changed
}

// playingBars is the sign of the song playing in a list: three bars that
// rise and fall with the music, and rest while it is paused. They are
// painted about twenty times a second, without the page being built
// again, and only while a song plays and the window shows them.
func (a *App) playingBars(c *ui.Context, size float32) {
	p := a.pal
	box := ui.Box(c).Size(size, size).Shrink(0)
	box.Draw(func(g *ui.Painter, r ui.Rect) {
		playing := a.player.playing()
		t := float64(time.Now().UnixMilli()%100000) / 1000
		w := size * 0.2
		gap := size * 0.11
		x := r.X + (r.W-(3*w+2*gap))/2
		for i := 0; i < 3; i++ {
			h := size * 0.34
			if playing {
				h = size * 0.3
				if animate {
					h = size * float32(0.3+0.6*(0.5+0.5*math.Sin(t*(5.2+1.9*float64(i))+float64(i)*2.1)))
				} else {
					h = size * []float32{0.55, 0.85, 0.65}[i]
				}
			}
			g.Fill(ui.Rect{X: x + float32(i)*(w+gap), Y: r.Y + (r.H+size)/2 - h, W: w, H: h}, p.accent, w/2)
		}
		if playing && animate {
			g.After(50 * time.Millisecond)
		}
	})
}
