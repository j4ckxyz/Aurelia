package app

import (
	"context"
	"math"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"aurelia/assets"
	"aurelia/internal/audio"
	"aurelia/internal/jellyfin"
	"aurelia/internal/library"
	"aurelia/internal/lrclib"
)

// playerBar is the bar along the bottom of the window: what plays, the
// buttons that play, and the volume.
func (a *App) playerBar(c *ui.Context) {
	p := a.pal
	pl := a.player
	song := pl.current()
	st := pl.state()
	if song != nil && !st.Paused {
		// The times change every second; the bar itself moves by its
		// own drawing.
		c.After(time.Second - st.Position%time.Second + 10*time.Millisecond)
		pl.reportProgress(false)
	}
	// A narrow window keeps the song and the buttons that play it, and
	// lets go of the rest by steps.
	width, _ := c.Size()
	roomy, tight := width >= 980, width < 700
	gap := float32(16)
	if tight {
		gap = 10
	}
	ui.Row(c).Height(playerH).Shrink(0).Padding(0, gap).Gap(gap).Background(p.bar).BorderWidth(1, 0, 0, 0).BorderColor(p.border).Children(func() {
		// What plays: a right click on it has the menu of the song.
		now := ui.Row(c).Grow(1).Basis(0).MinWidth(0).Gap(12)
		if song != nil {
			now.ContextMenu(func(m *ui.Menu) { a.songMenu(m, song) })
		}
		now.Children(func() {
			if song == nil {
				return
			}
			art := float32(50)
			if tight {
				art = 44
			}
			pic := a.art(c, song.ImageItem, song.ImageTag, thumbArt, "music", nil).Size(art, art).Radius(max(p.radius-2, 3)).Shrink(0).Cursor(ui.CursorPointer)
			if pic.Clicked() && song.AlbumID != "" {
				a.goTo("/album/" + song.AlbumID)
			}
			ui.Column(c).MinWidth(0).Shrink(1).Gap(3).Children(func() {
				title := ui.Text(c, song.Name).FontWeight(600).SingleLine().Cursor(ui.CursorPointer)
				if title.Hovered() {
					title.Underline()
				}
				if title.Clicked() && song.AlbumID != "" {
					a.goTo("/album/" + song.AlbumID)
				}
				artist := ui.Text(c, song.Artist).FontSize(12).TextColor(p.muted).SingleLine()
				if id := a.artistOf(song.ArtistIDs, song.AlbumArtistIDs); id != "" {
					artist.Cursor(ui.CursorPointer)
					if artist.Hovered() {
						artist.Underline().TextColor(p.text)
					}
					if artist.Clicked() {
						a.goTo("/artist/" + id)
					}
				}
			})
			glyph, label := "heart", "Add to Favorites"
			if song.Favorite {
				glyph, label = "heart-fill", "Remove from Favorites"
			}
			if !tight && !a.foreign(song) && a.toggleIcon(c, glyph, label, song.Favorite, 30, 16).Clicked() {
				a.setFavorite(song.ID, &song.Favorite, !song.Favorite)
			}
		})

		// The buttons, over the place in the song. In a narrow window
		// they and the buttons at the right take only their room, and
		// the song's title has the rest.
		middle := ui.Column(c).Gap(2).AlignItems(ui.Stretch)
		if tight {
			middle.Width(184).Shrink(0)
		} else {
			middle.Grow(1.4).Basis(0).MinWidth(260).MaxWidth(680)
		}
		middle.Children(func() {
			ui.Row(c).Justify(ui.Center).Gap(8).Children(func() {
				if !tight && a.toggleIcon(c, "shuffle", "Shuffle", pl.shuffled(), 32, 16).Clicked() {
					pl.setShuffle(!pl.shuffled())
				}
				if a.iconButton(c, "skip-back-fill", "Previous", 32, 17).Disabled(song == nil).Clicked() {
					pl.previous()
				}
				a.playButton(c, song, st)
				if a.iconButton(c, "skip-forward-fill", "Next", 32, 17).Disabled(song == nil).Clicked() {
					pl.skip()
				}
				glyph, label := "repeat", "Repeat"
				switch pl.repeat() {
				case repeatAll:
					label = "Repeat all"
				case repeatOne:
					glyph, label = "repeat-1", "Repeat one"
				}
				if !tight && a.toggleIcon(c, glyph, label, pl.repeat() != repeatOff, 32, 16).Clicked() {
					pl.cycleRepeat()
				}
			})
			a.seekBar(c, song, st)
		})

		// Now Playing, the queue, the rest under "…", and the volume.
		right := ui.Row(c).Justify(ui.End).Gap(4)
		if tight {
			right.Shrink(0)
		} else {
			right.Grow(1).Basis(0).MinWidth(0)
		}
		right.Children(func() {
			if a.iconButton(c, "square-play", "Now Playing", 32, 16).Disabled(song == nil).Clicked() {
				a.openStage()
			}
			// The queue shows beside the page, where there is room for both.
			if width >= queueMinW && a.toggleIcon(c, "list-end", "Queue", a.settings.QueueOpen, 32, 16).Clicked() {
				a.settings.QueueOpen = !a.settings.QueueOpen
				a.saveSettings()
			}
			if !tight {
				a.jamButton(c)
			}
			a.playerMore(c, tight)
			a.volume(c, roomy)
		})
	})
}

// playerMore is the "…" of the player's bar: the sleep timer and where
// the music plays, and in a narrow window shuffle and repeat, which have
// no room of their own there. While the timer is set the button is the
// moon, in the accent, and says when the music stops.
func (a *App) playerMore(c *ui.Context, tight bool) {
	pl := a.player
	sleep := pl.sleepText(time.Now())
	glyph, tip := "ellipsis", "More"
	if sleep != "" {
		glyph, tip = "moon", sleep
		if pl.sleep.mode == sleepTime {
			c.After(10 * time.Second) // the time left, kept near
		}
	}
	b := a.toggleIcon(c.Key("player-more"), glyph, playerMoreLabel, sleep != "", 32, 16).Tooltip(tip)
	if b.Hovered() {
		a.refreshDevices() // ready by the click
	}
	b.Menu(func(m *ui.Menu) {
		if tight {
			if m.Item("Shuffle").Checked(pl.shuffled()).Chosen() {
				pl.setShuffle(!pl.shuffled())
			}
			m.Submenu("Repeat", func(m *ui.Menu) {
				for mode, label := range []string{repeatOff: "Off", repeatAll: "All", repeatOne: "One"} {
					if m.Item(label).Checked(pl.repeat() == mode).Chosen() {
						pl.setRepeat(mode)
					}
				}
			})
			m.Separator()
		}
		m.Submenu("Sleep Timer", a.sleepMenu)
		if (a.settings.Jam || a.jam.in()) && a.hasJellyfin() {
			if m.Item("Jam…").Chosen() {
				a.openJam()
			}
		}
		m.Submenu("Play On", a.deviceMenu)
		if a.hasJellyfin() { // Spotify makes the sound itself
			m.Submenu("Spatial Audio", a.spatialMenu)
			if m.Item("Vinyl").Checked(a.settings.Vinyl).Chosen() {
				a.setVinyl(!a.settings.Vinyl)
			}
		}
	})
}

// playerMoreLabel names the player bar's "…" for assistive technology,
// whatever it shows.
const playerMoreLabel = "More playback options"

// playButton plays and pauses; it turns while a song waits for its
// download.
func (a *App) playButton(c *ui.Context, song *library.Song, st audio.State) {
	p := a.pal
	glyph, label := "play-fill", "Play"
	if song != nil && !st.Paused {
		glyph, label = "pause-fill", "Pause"
	}
	b := ui.ButtonBase(c.Key("play")).Size(36, 36).Radius(18).Shrink(0).Label(label).Tooltip(label).Disabled(song == nil).Cursor(ui.CursorPointer)
	fg := p.bg
	switch {
	case song == nil:
		b.Background(p.surface)
		fg = p.faint
	case b.Hovered():
		b.Background(p.text)
	default:
		b.Background(p.text.Alpha(0.92))
	}
	b.Children(func() {
		if song != nil && st.Buffering {
			spin := ui.Icon(c, assets.Icon("loader-circle")).Size(17, 17).TextColor(fg)
			spin.Rotate(spin.Loop("spin", 900*time.Millisecond, ui.Linear) * 360)
			return
		}
		ic := ui.Icon(c, assets.Icon(glyph)).Size(15, 15).TextColor(fg)
		if glyph == "play-fill" {
			ic.Margin(0, 0, 0, 2)
		}
	})
	if b.Clicked() {
		a.player.toggle()
	}
}

// seekBar shows the place in the song between its times, and moves there
// when dragged.
func (a *App) seekBar(c *ui.Context, song *library.Song, st audio.State) {
	p := a.pal
	dur := st.Duration
	pos := st.Position
	if a.scrubbing {
		pos = time.Duration(a.scrub * float64(dur))
	}
	ui.Row(c).Gap(10).Children(func() {
		times := func(s string, align ui.Align) {
			ui.Text(c, s).FontSize(11).TextColor(p.muted).FontFeatures("tnum").Width(40).TextAlign(align).Shrink(0)
		}
		if song == nil {
			times("", ui.End)
		} else {
			times(clock(pos), ui.End)
		}
		frac := 0.0
		if dur > 0 {
			frac = float64(pos) / float64(dur)
		}
		v := frac
		bar := ui.SliderBase(c.Key("seek"), &v, 0, 1).Grow(1).Height(16).Label("Position").Disabled(song == nil || dur == 0)
		if bar.Changed() {
			a.scrubbing, a.scrub = true, v
		}
		if a.scrubbing && !bar.Pressed() {
			// Let go: the song moves there.
			a.player.seek(time.Duration(a.scrub * float64(dur)))
			a.scrubbing = false
		}
		active := bar.Hovered() || bar.Pressed()
		scrubbing, scrub := a.scrubbing, a.scrub
		bar.Draw(func(g *ui.Painter, r ui.Rect) {
			// Painted again as the song advances, without building the
			// window anew.
			f := scrub
			loaded := 0.0
			if !scrubbing {
				f = 0
				if now := a.player.state(); now.Duration > 0 && a.player.current() != nil {
					f = float64(now.Position) / float64(now.Duration)
					loaded = now.Loaded
					if !now.Paused {
						// As often as the bar moves a pixel.
						step := time.Duration(float64(now.Duration) / float64(max(r.W*g.Scale(), 1)))
						g.After(max(16*time.Millisecond, min(step, 500*time.Millisecond)))
					}
				}
			}
			f = math.Max(0, math.Min(1, f))
			h := float32(4)
			track := ui.Rect{X: r.X, Y: r.Y + (r.H-h)/2, W: r.W, H: h}
			g.Fill(track, p.text.Alpha(0.14), h/2)
			if loaded > 0 && loaded < 1 {
				g.Fill(ui.Rect{X: track.X, Y: track.Y, W: track.W * float32(loaded), H: h}, p.text.Alpha(0.16), h/2)
			}
			fill := p.text
			if active {
				fill = p.accent
			}
			if w := track.W * float32(f); w > 0 {
				g.Fill(ui.Rect{X: track.X, Y: track.Y, W: max(w, h), H: h}, fill, h/2)
			}
			if active {
				const knob = 12
				x := track.X + track.W*float32(f)
				g.Fill(ui.Rect{X: min(max(x-knob/2, r.X), r.X+r.W-knob), Y: r.Y + (r.H-knob)/2, W: knob, H: knob}, p.text, knob/2)
			}
		})
		if song == nil {
			times("", ui.Start)
		} else {
			times(clock(dur), ui.Start)
		}
	})
}

// volume is the volume's button, which mutes, and its slider where the
// window has room for one.
func (a *App) volume(c *ui.Context, slider bool) {
	p := a.pal
	far := a.player.far
	v, muted := a.volumeNow()
	if muted {
		v = 0
	}
	glyph := "volume-2"
	switch {
	case v == 0:
		glyph = "volume-x"
	case v < 0.5:
		glyph = "volume-1"
	}
	label := "Mute"
	if muted {
		label = "Unmute"
	}
	if a.iconButton(c, glyph, label, 32, 16).Clicked() {
		a.toggleMute()
	}
	if !slider {
		return // the button mutes; the keys and the system set the volume
	}
	bar := ui.SliderBase(c.Key("volume"), &v, 0, 1).Width(96).Height(16).Label("Volume").Shrink(0)
	if bar.Changed() {
		if far != nil {
			a.farVolume(v)
		} else {
			a.settings.Volume, a.settings.Muted = v, false
			a.player.applyVolume()
			a.volumeDirty = true
		}
	}
	if a.volumeDirty && !bar.Pressed() {
		// Saved when let go, not for every pixel on the way.
		a.volumeDirty = false
		a.saveSettings()
	}
	active := bar.Hovered() || bar.Pressed()
	bar.Draw(func(g *ui.Painter, r ui.Rect) {
		h := float32(4)
		track := ui.Rect{X: r.X, Y: r.Y + (r.H-h)/2, W: r.W, H: h}
		g.Fill(track, p.text.Alpha(0.14), h/2)
		fill := p.muted
		if active {
			fill = p.accent
		}
		if w := track.W * float32(v); w > 0 {
			g.Fill(ui.Rect{X: track.X, Y: track.Y, W: max(w, h), H: h}, fill, h/2)
		}
		if active {
			const knob = 12
			x := track.X + track.W*float32(v)
			g.Fill(ui.Rect{X: min(max(x-knob/2, r.X), r.X+r.W-knob), Y: r.Y + (r.H-knob)/2, W: knob, H: knob}, p.text, knob/2)
		}
	})
}

// queuePanel lists what plays and what follows, beside the pages.
func (a *App) queuePanel(c *ui.Context) {
	p := a.pal
	pl := a.player
	panel := ui.Column(c.Key("queue-panel")).Width(queueW).Shrink(0).Transition(tween(panelIn)).Background(p.sidebar).BorderWidth(0, 0, 0, 1).BorderColor(p.border)
	a.queueTakes(panel) // songs dragged to it
	panel.Children(func() {
		// The system's buttons at the right of the window are over the
		// queue's top: its own close button gives way to them, not to be
		// taken for the window's, and the player bar's closes it.
		under := c.TitleBar().Right
		ui.Row(c).Height(topBarH).Shrink(0).Padding(0, max(10, under+6), 0, 18).DragWindow().Children(func() {
			ui.Text(c, "Queue").FontSize(15).FontWeight(700).Grow(1).SingleLine().MinWidth(0)
			if len(pl.queue) > 0 && a.signedIn() && a.textButton(c, "Save").Clicked() {
				a.saveQueueAsPlaylist()
			}
			if len(pl.queue) > pl.index+1 && pl.index >= 0 && !pl.farOwns() && a.jamControls() {
				if a.textButton(c, "Clear").Clicked() {
					a.clearUpcoming()
				}
			}
			if under == 0 && a.iconButton(c, "x", "Close the queue", 30, 16).Clicked() {
				a.settings.QueueOpen = false
				a.saveSettings()
			}
		})
		if pl.current() == nil {
			a.emptyState(c, "list-end", "Nothing is playing", "Songs you play line up here.")
			return
		}
		// The song playing, then the songs after it, which drag to
		// another place.
		label := func(c *ui.Context, text string, top float32) ui.Element {
			return ui.Text(c, text).FontSize(11).FontWeight(600).LetterSpacing(0.6).TextColor(p.faint).Padding(top, 18, 6).Shrink(0)
		}
		label(c, "NOW PLAYING", 6)
		ui.Box(c).Shrink(0).Children(func() { a.queueRow(c.Key("current"), pl.current(), pl.index) })
		rows := queueRows{start: pl.index + 1, added: pl.added, n: len(pl.queue) - pl.index - 1}
		if rows.n <= 0 {
			return
		}
		if rows.added == 0 {
			label(c, "NEXT UP", 16)
		}
		remove := -1
		state := &a.pages.queueList
		state.Header = rows.header
		state.Reorder = func(moved []int, to int) {
			from := make([]int, len(moved))
			for i, r := range moved {
				from[i] = rows.at(r)
			}
			pl.move(from, rows.at(to))
		}
		if pl.farOwns() {
			// The queue is the device's, which only it changes: its songs
			// neither drag nor go.
			state.Reorder = nil
			ui.Text(c, "Songs are moved and removed on "+pl.far.dev.Title()+".").FontSize(12).TextColor(p.muted).Padding(0, 18, 8).Shrink(0)
		}
		if !a.jamControls() {
			state.Reorder = nil
			ui.Text(c, "Only "+a.jam.hostName+" moves and removes songs in this Jam.").FontSize(12).TextColor(p.muted).Padding(0, 18, 8).Shrink(0)
		}
		// A click chooses a song and a double click plays it: the list
		// tells, so that its rows stay free to be dragged.
		chosen := &a.pages.queueChosen
		if *chosen >= rows.count() {
			*chosen = -1
		}
		state.Selected = chosen
		list := ui.List(c.Key("queue"), state, rows.count(), func(i int) {
			at := rows.at(i)
			switch {
			case rows.header(i):
				text, top := "NEXT IN QUEUE", float32(16)
				if i > 0 {
					text, top = "NEXT UP", 12
				}
				label(c.Key(text), text, top).Background(p.sidebar)
			case at < len(pl.queue) && a.queueRow(c.Key(at), pl.queue[at], at):
				remove = at
			}
		}).Grow(1).MinHeight(0).Padding(0, 0, 12)
		switch {
		case remove >= 0:
			pl.remove(remove)
			*chosen = -1
		case list.Submitted() && *chosen >= 0 && !rows.header(*chosen):
			pl.jump(rows.at(*chosen))
			*chosen = -1
		}
	})
}

// clearUpcoming empties the queue after the song playing, as the queue's
// Clear does, and offers the songs back for a while.
func (a *App) clearUpcoming() {
	pl := a.player
	cur := pl.current()
	if cur == nil || pl.index+1 >= len(pl.queue) {
		return
	}
	cleared := slices.Clone(pl.queue[pl.index+1:])
	added, playNexts := pl.added, pl.playNexts
	pl.clearUpcoming()
	if len(pl.queue) > pl.index+1 {
		return // a device plays, whose queue is its own
	}
	toasts = append(toasts, ui.Toast{
		ID:      "queue-cleared",
		Title:   "Cleared " + count(len(cleared), "song", "songs") + " from the queue",
		Action:  "Undo",
		Timeout: 8 * time.Second,
		OnAction: func() {
			// The songs go back as they were, those added still added;
			// once another song plays they would not belong.
			if pl.current() != cur {
				a.toast("Another song plays now: the queue stays as it is")
				return
			}
			pl.playNext(cleared[:playNexts])
			pl.enqueue(cleared[playNexts:added])
			pl.extend(cleared[added:])
		},
	})
	if a.win != nil {
		a.win.Invalidate()
	}
}

// queueRows are the rows of the songs after the one playing, in the
// queue's panel: with songs added, a heading over them and another over
// the rest, as Spotify has.
type queueRows struct {
	start, added, n int // where the songs start in the queue, how many were added, and how many
}

func (r queueRows) count() int {
	switch {
	case r.added == 0:
		return r.n
	case r.n > r.added:
		return r.n + 2
	}
	return r.n + 1
}

// header reports whether row i is a heading.
func (r queueRows) header(i int) bool {
	return r.added > 0 && (i == 0 || i == r.added+1 && r.n > r.added)
}

// at returns the place in the queue of the song of row i, or of the song
// after it for a heading, and the queue's end for the row past the last.
func (r queueRows) at(i int) int {
	above := 0
	if r.added > 0 && i > 0 {
		above++
	}
	if r.added > 0 && r.n > r.added && i > r.added+1 {
		above++
	}
	return r.start + i - above
}

// queueRow is a song of the queue; it reports whether its button took it
// out.
func (a *App) queueRow(c *ui.Context, s *library.Song, at int) (removed bool) {
	p := a.pal
	pl := a.player
	current := at == pl.index
	fixed := current || pl.farOwns() || !a.jamControls() // what stays in the queue
	row := ui.Row(c).Height(48).Padding(0, 8, 0, 10).Gap(10).Radius(p.radius).Margin(0, 8)
	hovered := row.Hovered()
	if hovered {
		row.Background(p.surface)
	}
	row.Children(func() {
		a.art(c, s.ImageItem, s.ImageTag, thumbArt, "music", nil).Size(36, 36).Radius(max(p.radius-4, 3))
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			title := ui.Text(c, s.Name).FontWeight(500).SingleLine()
			if current {
				title.TextColor(p.accent)
			}
			sub := s.Artist
			if by := a.jam.by[s]; by != "" {
				sub += " · added by " + by
			}
			ui.Text(c, sub).FontSize(12).TextColor(p.muted).SingleLine()
		})
		if hovered && !fixed {
			if a.iconButton(c, "x", "Remove from the queue", 26, 14).Clicked() {
				removed = true
			}
		} else {
			ui.Text(c, clock(s.Duration())).FontSize(12).TextColor(p.muted).FontFeatures("tnum").Shrink(0)
		}
	})
	row.ContextMenu(func(m *ui.Menu) {
		if !current && a.jamControls() && m.Item("Play").Chosen() {
			pl.jump(at)
		}
		if !fixed && m.Item("Remove from Queue").Chosen() {
			removed = true
		}
		a.songMenu(m, s)
	})
	return removed
}

// lyricsState is the lyrics of songs, as the server gave them.
type lyricsState struct {
	bySong  map[string][]jellyfin.LyricLine
	asked   map[string]bool
	current int // the line being sung, to scroll to it once
	forSong string
}

// lines returns the lyrics of a song, nil while they come or when it has
// none, and whether the answer is known. The server's come first; when it
// has none and the settings allow it, LRCLIB is asked.
func (a *App) lyricLines(s *library.Song) (lines []jellyfin.LyricLine, known bool) {
	ly := &a.lyrics
	if ly.bySong == nil {
		ly.bySong, ly.asked = map[string][]jellyfin.LyricLine{}, map[string]bool{}
	}
	if lines, ok := ly.bySong[s.ID]; ok {
		return lines, true
	}
	if u := a.jamLyricsURL(s); u != "" {
		// A song of another's server, in a Jam: they have its lyrics.
		if !ly.asked[s.ID] {
			ly.asked[s.ID] = true
			a.fetchJamLyrics(s, u)
		}
		return nil, false
	}
	cl := a.songClient(s)
	if !s.HasLyrics {
		if a.settings.Lrclib && a.online() && !ly.asked[s.ID] {
			ly.asked[s.ID] = true
			a.fetchLyrics(s, nil)
			return nil, false
		}
		return nil, true
	}
	if cl != nil && !ly.asked[s.ID] {
		ly.asked[s.ID] = true
		id := s.ID
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			lines, err := cl.Lyrics(ctx, id)
			a.update(func() {
				if err != nil {
					delete(ly.asked, id) // asked again when the page shows again
					return
				}
				if len(lines) == 0 && a.settings.Lrclib {
					a.fetchLyrics(s, lines)
					return
				}
				ly.bySong[id] = lines
			})
		}()
	}
	return nil, false
}

// fetchLyrics asks LRCLIB for a song's lyrics; what it finds is kept for
// the session, nothing when it has none (instead of the server's own).
func (a *App) fetchLyrics(s *library.Song, fallback []jellyfin.LyricLine) {
	ly := &a.lyrics
	id, base := s.ID, a.settings.LrclibURL
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		lines, err := lrclib.Lyrics(ctx, base, s)
		a.update(func() {
			if err != nil {
				delete(ly.asked, id)
				ly.bySong[id] = fallback
				return
			}
			ly.bySong[id] = lines
		})
	}()
}

// lyricsPage shows the song playing large, with its lyrics, the line
// being sung lit.
func (a *App) lyricsPage(c *ui.Context) {
	p := a.pal
	song := a.player.current()
	if song == nil {
		a.emptyState(c, "text-quote", "Nothing is playing", "Play a song to see its lyrics.")
		return
	}
	lines, known := a.lyricLines(song)
	st := a.player.state()
	ui.Row(c).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Padding(0, pagePad, 0).Gap(36).Children(func() {
		ui.Column(c).Width(bigArt).Shrink(0).Justify(ui.Center).Gap(6).Padding(0, 0, 40).Children(func() {
			a.art(c, song.ImageItem, song.ImageTag, bigArt, "music", nil).Size(bigArt, bigArt).Radius(p.radius+4).Shadow(0, 16, 40, 0, p.shadow)
			ui.Text(c, song.Name).FontSize(20).FontWeight(700).MaxLines(2).Margin(18, 0, 0)
			ui.Text(c, song.Artist).TextColor(p.muted).SingleLine()
			if song.Album != "" {
				ui.Text(c, song.Album).TextColor(p.faint).FontSize(12).SingleLine()
			}
		})
		switch {
		case !known:
			ui.Column(c).Grow(1).Center().Children(func() {
				ui.Text(c, "Fetching the lyrics…").TextColor(p.muted)
			})
		case len(lines) == 0:
			ui.Column(c).Grow(1).Center().Gap(10).Children(func() {
				ui.Icon(c, assets.Icon("text-quote")).Size(36, 36).TextColor(p.faint)
				ui.Text(c, "No lyrics for this song").FontWeight(600).FontSize(16)
				ui.Text(c, "Jellyfin shows lyrics for songs with a .lrc file or embedded lyrics.").TextColor(p.muted).TextAlign(ui.Center).MaxWidth(360)
			})
		default:
			// The line being sung: the last that began.
			timed := lines[0].Start >= 0
			cur := -1
			if timed {
				for i, l := range lines {
					if l.Start <= st.Position+150*time.Millisecond {
						cur = i
					}
				}
				if !st.Paused {
					c.After(120 * time.Millisecond)
				}
			}
			ly := &a.lyrics
			moved := ly.forSong != song.ID || ly.current != cur
			ly.forSong, ly.current = song.ID, cur
			ui.Scroll(c.Key("lyrics-"+song.ID)).Grow(1).MinWidth(0).Padding(60, 12, 200, 0).Gap(14).Children(func() {
				for i, l := range lines {
					text := l.Text
					if text == "" {
						text = "♪"
					}
					line := ui.Text(c.Key(i), text).FontSize(24).FontWeight(700).LineHeight(1.3)
					switch {
					case !timed:
						line.TextColor(p.text).FontSize(18).FontWeight(500)
					case i == cur:
						line.TextColor(p.text)
						if moved {
							line.ScrollIntoView()
						}
					default:
						line.TextColor(p.text.Alpha(0.32))
					}
					if timed {
						line.Cursor(ui.CursorPointer)
						if line.Hovered() && i != cur {
							line.TextColor(p.text.Alpha(0.7))
						}
						if line.Clicked() {
							a.player.seek(l.Start)
						}
					}
				}
			})
		}
	})
}
