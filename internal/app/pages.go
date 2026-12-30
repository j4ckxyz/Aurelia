package app

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"aurelia/assets"
	"aurelia/internal/library"
	"aurelia/internal/network"
)

// pageStates is what pages derive from the library, kept until the
// library or what orders them changes.
type pageStates struct {
	albums, added sorted[*library.Album]
	artistList    sorted[*library.Artist]
	// Those of the account the pages show (App.source).
	srcAlbums     sorted[*library.Album]
	srcArtists    sorted[*library.Artist]
	srcSongs      sorted[*library.Song]
	playlists     sorted[*library.Playlist]
	playlistNotes map[string]string // of those shown that share a name
	topArtists    sorted[*library.Artist]
	songs, titles sorted[*library.Song]
	rows          map[string]*rowList
	lists         map[string]*ui.ListState
	listOrder     []string // the pages of lists, the first seen first
	// The places of the long lists, which stay as other pages show.
	albumList, artistsList, songList, queueList ui.ListState
	genreList, facetList                        ui.ListState
	queueChosen                                 int
	reordered                                   int                        // songs of a playlist moved here, which its rows show
	fetched                                     map[string][]*library.Song // songs asked of the server, by album or playlist
	fetching                                    map[string]bool
	fetchErr                                    map[string]string
}

// sorted is a list in an order, with what it was made for.
type sorted[T any] struct {
	key  string
	list []T
}

// rowList is the rows of a page, each a function building it, with what
// they were made for.
type rowList struct {
	key  string
	rows []func(c *ui.Context)
}

// rows returns the rows of a page, made by build when the library, the
// favorites, the width or extra changed since they were.
func (a *App) rows(c *ui.Context, page, extra string, build func(add func(func(c *ui.Context)))) []func(c *ui.Context) {
	if a.pages.rows == nil {
		a.pages.rows = map[string]*rowList{}
	}
	key := a.rowsKey(c) + extra
	rl := a.pages.rows[page]
	if rl == nil || rl.key != key {
		rl = &rowList{key: key}
		build(func(fn func(c *ui.Context)) { rl.rows = append(rl.rows, fn) })
		// A few pages' worth: those of the history.
		if len(a.pages.rows) > 24 {
			clear(a.pages.rows)
		}
		a.pages.rows[page] = rl
	}
	return rl.rows
}

// rowsKey names what the rows of every page depend on.
func (a *App) rowsKey(c *ui.Context) string {
	return fmt.Sprint(a.libGen, " ", a.favGen, " ", a.columns(c), " ")
}

// list shows rows in a list that builds only those in view.
func (a *App) list(c *ui.Context, rows []func(c *ui.Context)) {
	st := a.pageList()
	ui.List(c, st, len(rows), func(i int) {
		a.cursor.in(st, i)
		rows[i](c)
		a.cursor.in(nil, 0)
	}).Grow(1).MinHeight(0).Padding(0, 0, 28)
}

// pageList is the place of the list of the page showing, kept while
// the pages of the history are: coming back to one finds it where it
// was left.
func (a *App) pageList() *ui.ListState {
	at := a.router.Location()
	st := a.pages.lists[at]
	if st == nil {
		if a.pages.lists == nil {
			a.pages.lists = map[string]*ui.ListState{}
		}
		// Past maxLists the page seen first forgets its place, and only
		// it.
		if len(a.pages.listOrder) >= maxLists {
			delete(a.pages.lists, a.pages.listOrder[0])
			a.pages.listOrder = slices.Delete(a.pages.listOrder, 0, 1)
		}
		st = &ui.ListState{}
		a.pages.lists[at] = st
		a.pages.listOrder = append(a.pages.listOrder, at)
	}
	return st
}

// maxLists is how many pages keep their place.
const maxLists = 33

// tileRows adds the rows of a grid of n tiles.
func tileRows(add func(func(c *ui.Context)), n, cols int, build func(c *ui.Context, i int)) {
	for start := 0; start < n; start += cols {
		count := min(cols, n-start)
		add(func(c *ui.Context) {
			tileRow(c, count, cols, func(i int) { build(c, start+i) })
		})
	}
}

// section adds a title over what follows.
func (a *App) section(add func(func(c *ui.Context)), title string, right func(c *ui.Context)) {
	add(func(c *ui.Context) {
		ui.Row(c).Padding(22, pagePad, 8).Gap(12).AlignItems(ui.Center).Children(func() {
			a.sectionTitle(c, title).Grow(1)
			if right != nil {
				right(c)
			}
		})
	})
}

func greeting() string {
	switch h := time.Now().Hour(); {
	case h < 5:
		return "Good night"
	case h < 12:
		return "Good morning"
	case h < 18:
		return "Good afternoon"
	}
	return "Good evening"
}

// playedAlbums returns the albums played last, the last first, those
// played most, and when each was last played.
func (a *App) playedAlbums() (recent, most []*library.Album, last map[*library.Album]int64) {
	last = map[*library.Album]int64{}
	plays := map[*library.Album]int{}
	for i := range len(a.lib.Songs) + len(a.lib.MoreSongs) {
		var s *library.Song
		if i < len(a.lib.Songs) {
			s = &a.lib.Songs[i]
		} else {
			s = a.lib.Song(a.lib.MoreSongs[i-len(a.lib.Songs)].ID)
		}
		if s == nil || s.Plays == 0 && s.LastPlayed == 0 {
			continue
		}
		al := a.lib.Album(s.AlbumID)
		if al == nil {
			continue
		}
		plays[al] += s.Plays
		last[al] = max(last[al], s.LastPlayed)
	}
	for al, at := range last {
		if at > 0 {
			recent = append(recent, al)
		}
	}
	slices.SortFunc(recent, func(x, y *library.Album) int {
		return cmp.Or(cmp.Compare(last[y], last[x]), cmp.Compare(x.SortKey, y.SortKey))
	})
	for al, n := range plays {
		if n > 0 {
			most = append(most, al)
		}
	}
	slices.SortFunc(most, func(x, y *library.Album) int {
		return cmp.Or(cmp.Compare(plays[y], plays[x]), cmp.Compare(x.SortKey, y.SortKey))
	})
	return recent[:min(len(recent), 40)], most[:min(len(most), 24)], last
}

var albumSorts = []string{"Name", "Artist", "Year", "Recently Added"}

// albumsBy returns the library's albums in an order.
func (a *App) albumsBy(order string) []*library.Album {
	key := fmt.Sprint(a.libGen, order)
	s := &a.pages.albums
	if order == "Recently Added" {
		s = &a.pages.added // a list of its own, so that Home and Albums keep theirs
	}
	if s.key == key {
		return s.list
	}
	list := make([]*library.Album, len(a.lib.Albums))
	for i := range a.lib.Albums {
		list[i] = &a.lib.Albums[i]
	}
	byName := func(x, y *library.Album) int { return cmp.Compare(x.SortKey, y.SortKey) }
	switch order {
	case "Artist":
		slices.SortStableFunc(list, func(x, y *library.Album) int {
			return cmp.Or(cmp.Compare(x.ArtistKey, y.ArtistKey), cmp.Compare(x.Year, y.Year), byName(x, y))
		})
	case "Year":
		slices.SortStableFunc(list, func(x, y *library.Album) int {
			return cmp.Or(cmp.Compare(y.Year, x.Year), byName(x, y))
		})
	case "Recently Added":
		slices.SortStableFunc(list, func(x, y *library.Album) int {
			return cmp.Or(cmp.Compare(y.Added, x.Added), byName(x, y))
		})
	default:
		slices.SortStableFunc(list, byName)
	}
	s.key, s.list = key, list
	return list
}

// albumsPage shows every album.
func (a *App) albumsPage(c *ui.Context) {
	if len(a.lib.Albums) == 0 {
		a.loadingOr(c, "disc-3", "No albums", "This library has no albums yet.")
		return
	}
	if !slices.Contains(albumSorts, a.settings.AlbumSort) {
		a.settings.AlbumSort = albumSorts[0]
	}
	// A page that asks for an order, as Home's "Show all" does, shows in
	// it without changing the order the user chose.
	order := a.settings.AlbumSort
	asked := a.router.Query("sort")
	if slices.Contains(albumSorts, asked) {
		order = asked
	}
	albums := ofSource(a, &a.pages.srcAlbums, a.albumsBy(order), func(al *library.Album) (library.Owners, string) { return al.Owners, al.ID })
	cols := a.columns(c)
	sub := func(al *library.Album) string {
		if order == "Year" && al.Year > 0 {
			return fmt.Sprintf("%d · %s", al.Year, al.Artist)
		}
		return al.Artist
	}
	n := 1 + (len(albums)+cols-1)/cols
	ui.List(c.Key("albums"), &a.pages.albumList, n, func(i int) {
		a.cursor.in(&a.pages.albumList, i)
		defer a.cursor.in(nil, 0)
		if i == 0 {
			a.pageTitle(c, "Albums", count(len(albums), "album", "albums"), func() {
				a.sourceSelect(c)
				if a.sortSelect(c, "album-sort", &order, albumSorts) {
					// Choosing an order here makes it the user's.
					a.settings.AlbumSort = order
					a.saveSettings()
					if asked != "" {
						a.router.Replace("/albums")
					}
				}
			})
			return
		}
		start := (i - 1) * cols
		tileRow(c, min(cols, len(albums)-start), cols, func(j int) {
			a.albumTile(c, albums[start+j], sub(albums[start+j]))
		})
	}).Grow(1).MinHeight(0).Padding(0, 0, 28)
}

// artistsPage shows every artist that albums are by.
func (a *App) artistsPage(c *ui.Context) {
	if len(a.lib.Artists) == 0 {
		a.loadingOr(c, "mic-vocal", "No artists", "This library has no artists yet.")
		return
	}
	s := &a.pages.artistList
	if key := fmt.Sprint(a.libGen); s.key != key {
		list := make([]*library.Artist, len(a.lib.Artists))
		for i := range a.lib.Artists {
			list[i] = &a.lib.Artists[i]
		}
		slices.SortStableFunc(list, func(x, y *library.Artist) int { return cmp.Compare(x.SortKey, y.SortKey) })
		s.key, s.list = key, list
	}
	artists := ofSource(a, &a.pages.srcArtists, s.list, func(ar *library.Artist) (library.Owners, string) { return ar.Owners, ar.ID })
	cols := a.columns(c)
	n := 1 + (len(artists)+cols-1)/cols
	ui.List(c.Key("artists"), &a.pages.artistsList, n, func(i int) {
		a.cursor.in(&a.pages.artistsList, i)
		defer a.cursor.in(nil, 0)
		if i == 0 {
			a.pageTitle(c, "Artists", count(len(artists), "artist", "artists"), func() { a.sourceSelect(c) })
			return
		}
		start := (i - 1) * cols
		tileRow(c, min(cols, len(artists)-start), cols, func(j int) {
			a.artistTile(c, artists[start+j])
		})
	}).Grow(1).MinHeight(0).Padding(0, 0, 28)
}

var songSorts = []string{"Title", "Artist", "Album", "Recently Added", "Recently Played", "Most Played", "Never Played"}

// songsBy returns the library's songs in an order.
func (a *App) songsBy(order string) []*library.Song {
	key := fmt.Sprint(a.libGen, order)
	if order == "Most Played" || order == "Recently Played" || order == "Never Played" {
		key = fmt.Sprint(a.libGen, a.favGen, order) // what is played changes as songs play
	}
	s := &a.pages.songs
	if order == "Title" {
		s = &a.pages.titles // a list of its own, which Favorites reads too
	}
	if s.key == key {
		return s.list
	}
	list := make([]*library.Song, len(a.lib.Songs))
	for i := range a.lib.Songs {
		list[i] = &a.lib.Songs[i]
	}
	list = orderSongs(list, order)
	s.key, s.list = key, list
	return list
}

// orderSongs puts songs in an order of songSorts, in place, and returns
// them: fewer for the orders that leave some out.
func orderSongs(list []*library.Song, order string) []*library.Song {
	byTitle := func(x, y *library.Song) int { return cmp.Compare(x.SortKey, y.SortKey) }
	inAlbum := func(x, y *library.Song) int {
		return cmp.Or(cmp.Compare(x.AlbumKey, y.AlbumKey), cmp.Compare(x.Disc, y.Disc), cmp.Compare(x.Track, y.Track))
	}
	switch order {
	case "Artist":
		slices.SortStableFunc(list, func(x, y *library.Song) int {
			return cmp.Or(cmp.Compare(x.ArtistKey, y.ArtistKey), inAlbum(x, y))
		})
	case "Album":
		slices.SortStableFunc(list, inAlbum)
	case "Recently Added":
		slices.SortStableFunc(list, func(x, y *library.Song) int {
			return cmp.Or(cmp.Compare(y.Added, x.Added), inAlbum(x, y))
		})
	case "Most Played":
		slices.SortStableFunc(list, func(x, y *library.Song) int {
			return cmp.Or(cmp.Compare(y.Plays, x.Plays), byTitle(x, y))
		})
	case "Recently Played":
		list = slices.DeleteFunc(list, func(sg *library.Song) bool { return sg.LastPlayed == 0 })
		slices.SortStableFunc(list, func(x, y *library.Song) int {
			return cmp.Or(cmp.Compare(y.LastPlayed, x.LastPlayed), byTitle(x, y))
		})
	case "Never Played":
		list = slices.DeleteFunc(list, func(sg *library.Song) bool { return sg.Plays > 0 || sg.LastPlayed > 0 })
		slices.SortStableFunc(list, byTitle)
	default:
		slices.SortStableFunc(list, byTitle)
	}
	return list
}

// songsPage shows every song.
func (a *App) songsPage(c *ui.Context) {
	if len(a.lib.Songs) == 0 {
		if a.syncing {
			a.emptyState(c, "music", "Songs are on their way", "Aurelia is reading the library's songs. Albums and artists are ready meanwhile.")
		} else {
			a.emptyState(c, "music", "No songs", "This library has no songs yet.")
		}
		return
	}
	if !slices.Contains(songSorts, a.settings.SongSort) {
		a.settings.SongSort = songSorts[0]
	}
	songs := ofSource(a, &a.pages.srcSongs, a.songsBy(a.settings.SongSort), songOwners)
	ui.List(c.Key("songs"), &a.pages.songList, 2+len(songs), func(i int) {
		a.cursor.in(&a.pages.songList, i)
		defer a.cursor.in(nil, 0)
		switch i {
		case 0:
			a.pageTitle(c, "Songs", count(len(songs), "song", "songs"), func() {
				a.sourceSelect(c)
				if a.pillButton(c, "shuffle", "Shuffle", false).Clicked() {
					a.player.playShuffled(songs)
				}
				if a.sortSelect(c, "song-sort", &a.settings.SongSort, songSorts) {
					a.saveSettings()
				}
			})
		case 1:
			a.listHeader(c, "", true)
		default:
			a.songRow(c.Key(songs[i-2].ID), songRow{song: songs[i-2], showAlbum: true, play: func() { a.player.play(songs, i-2) }, list: songs, at: i - 2})
		}
	}).Grow(1).MinHeight(0).Padding(0, 0, 28)
}

// fetchAlbumSongs asks the server for the songs of an album the library
// does not hold yet, as during its first reading.
func (a *App) fetchAlbumSongs(id string, then func([]*library.Song)) {
	ac := a.accountFor(id)
	if ac == nil {
		return
	}
	if ac.sp != nil {
		a.spotifyAlbumSongs(id, then)
		return
	}
	cl, own := ac.jf, library.Of(ac.slot)
	a.fetch("album:"+id, func(ctx context.Context) ([]*library.Song, error) {
		items, err := cl.AlbumSongs(ctx, id)
		if err != nil {
			return nil, err
		}
		songs := make([]*library.Song, len(items))
		for i := range items {
			s := library.SongOf(&items[i])
			library.PrepareSong(&s)
			s.Owners = own
			songs[i] = &s
		}
		return songs, nil
	}, then)
}

// fetch asks the server for songs once, keeps them under key, and calls
// then with them.
func (a *App) fetch(key string, get func(ctx context.Context) ([]*library.Song, error), then func([]*library.Song)) {
	pg := &a.pages
	if pg.fetched == nil {
		pg.fetched, pg.fetching, pg.fetchErr = map[string][]*library.Song{}, map[string]bool{}, map[string]string{}
	}
	if songs, ok := pg.fetched[key]; ok {
		if then != nil {
			then(songs)
		}
		return
	}
	if pg.fetching[key] || !a.online() {
		return
	}
	pg.fetching[key] = true
	delete(pg.fetchErr, key)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		songs, err := get(ctx)
		a.update(func() {
			delete(pg.fetching, key)
			if err != nil {
				pg.fetchErr[key] = network.Friendly(err)
				return
			}
			pg.fetched[key] = songs
			a.favGen++ // the pages showing them build anew
			if then != nil {
				then(songs)
			}
		})
	}()
}

// hero is the head of the page of an album, an artist or a playlist: its
// picture, its name, a line about it, and its buttons.
type hero struct {
	kind, title    string
	id, tag, glyph string
	round          bool
	meta           func() // the line under the title
	play, shuffle  func()
	favorite       *bool
	favoriteID     string
	// download tells how far the download of the page's songs is, and
	// setDownload asks for it or removes it.
	download    func() (state int, part float64)
	setDownload func(on bool)
	menu        func(m *ui.Menu)
	// menuHas tells that menu has the favorite and the download already,
	// as an album's: a narrow page's "…" does not add them again.
	menuHas bool
	// noDownload hides the download, where songs cannot be kept.
	noDownload bool
}

// heroRowMin is the least width of the hero's row of buttons with all of
// them: under it the heart and the download go into "…", so that the row
// never wraps.
const heroRowMin = 380

func (a *App) hero(c *ui.Context, h hero) {
	p := a.pal
	// As large as a narrow page lets it be.
	size, gap := float32(heroArt), float32(26)
	if a.contentWidth(c) < 620 {
		size, gap = 132, 18
	}
	ui.Row(c).Padding(10, pagePad, 22).Gap(gap).AlignItems(ui.End).Children(func() {
		pic := a.art(c, h.id, h.tag, heroArt, h.glyph, nil).Size(size, size).Shrink(0).Shadow(0, 10, 30, 0, p.shadow)
		if h.round {
			pic.Radius(size / 2)
		} else {
			pic.Radius(p.radius + 2)
		}
		ui.Column(c).Grow(1).MinWidth(0).Gap(8).Children(func() {
			ui.Text(c, strings.ToUpper(h.kind)).FontSize(11).FontWeight(600).LetterSpacing(1).TextColor(p.muted)
			font := float32(40)
			if len(h.title) > 34 || size < heroArt {
				font = 28
			}
			ui.Text(c, h.title).FontSize(font).FontWeight(800).MaxLines(2).LineHeight(1.12)
			if h.meta != nil {
				ui.Row(c).Gap(6).Wrap().Children(h.meta)
			}
			compact := a.contentWidth(c)-2*pagePad-size-gap < heroRowMin
			ui.Row(c).Gap(10).Margin(10, 0, 0).Wrap().Children(func() {
				if h.play != nil && a.pillButton(c, "play-fill", "Play", true).Clicked() {
					h.play()
				}
				if h.shuffle != nil && a.pillButton(c, "shuffle", "Shuffle", false).Clicked() {
					h.shuffle()
				}
				if compact {
					if h.menu != nil || h.favorite != nil || h.download != nil {
						a.iconButton(c, "ellipsis", "More", 36, 18).Menu(func(m *ui.Menu) { a.heroMore(m, h) })
					}
					return
				}
				if h.favorite != nil {
					glyph, label := "heart", "Add to Favorites"
					if *h.favorite {
						glyph, label = "heart-fill", "Remove from Favorites"
					}
					if a.toggleIcon(c, glyph, label, *h.favorite, 36, 18).Clicked() {
						a.setFavorite(h.favoriteID, h.favorite, !*h.favorite)
					}
				}
				if h.download != nil && !h.noDownload {
					a.downloadButton(c, h)
				}
				if h.menu != nil {
					a.iconButton(c, "ellipsis", "More", 36, 18).Menu(h.menu)
				}
			})
		})
	})
}

// heroMore is the "…" of a narrow page's head: the heart and the
// download, which have no room of their own there, then the page's menu.
func (a *App) heroMore(m *ui.Menu, h hero) {
	added := false
	item := func(label string) *ui.MenuItem {
		added = true
		return m.Item(label)
	}
	if h.favorite != nil && !h.menuHas {
		label := "Add to Favorites"
		if *h.favorite {
			label = "Remove from Favorites"
		}
		if item(label).Chosen() {
			a.setFavorite(h.favoriteID, h.favorite, !*h.favorite)
		}
	}
	if h.download != nil {
		state, part := h.download()
		switch state {
		case dlQueued, dlActive:
			item(fmt.Sprintf("Downloading… %d%%", int(part*100))).Disabled(true)
			if !h.menuHas && item("Stop Download").Chosen() {
				h.setDownload(false)
			}
		case dlFailed:
			item("Some songs could not be downloaded").Disabled(true)
			if item("Try Download Again").Chosen() {
				h.setDownload(true)
			}
			if !h.menuHas && item("Remove Download").Chosen() {
				h.setDownload(false)
			}
		case dlDone:
			if !h.menuHas && item("Remove Download").Chosen() {
				h.setDownload(false)
			}
		default:
			if !h.menuHas && item("Download").Chosen() {
				h.setDownload(true)
			}
		}
	}
	if h.menu != nil {
		if added {
			m.Separator()
		}
		h.menu(m)
	}
}

// downloadButton downloads the songs of a page for offline, shows how
// far that is, and removes them. Done, it is a quiet check, as on the
// songs' rows; the accent is for a download on its way.
func (a *App) downloadButton(c *ui.Context, h hero) {
	p := a.pal
	state, part := h.download()
	label := "Download"
	switch state {
	case dlQueued, dlActive:
		label = "Downloading: click to stop"
	case dlDone:
		label = "Downloaded: click to remove"
	case dlFailed:
		label = "Some songs could not be downloaded: click to try again"
	}
	b := ui.ButtonBase(c.Key("download")).Size(36, 36).Radius(18).Shrink(0).Label(label).Tooltip(label).Cursor(ui.CursorPointer)
	hovered := b.Hovered()
	if hovered {
		b.Background(p.hover)
	}
	b.Transition(fade)
	b.Children(func() {
		fg := p.muted
		if hovered {
			fg = p.text
		}
		switch state {
		case dlNone:
			ui.Icon(c, assets.Icon("arrow-down-to-line")).Size(18, 18).TextColor(fg)
		case dlDone:
			ui.Icon(c, assets.Icon("check")).Size(18, 18).TextColor(fg)
		case dlFailed:
			ui.Icon(c, assets.Icon("circle-alert")).Size(18, 18).TextColor(p.danger)
		default:
			ui.Box(c).Size(19, 19).Draw(func(g *ui.Painter, r ui.Rect) {
				ring(g, r, part, p.text.Alpha(0.2), p.accent)
			})
		}
	})
	if b.Clicked() {
		h.setDownload(state == dlNone || state == dlFailed)
	}
}

// metaText is a part of the line under a hero's title.
func (a *App) metaText(c *ui.Context, s string) {
	ui.Text(c, s).TextColor(a.pal.muted).SingleLine()
}

func (a *App) metaDot(c *ui.Context) { ui.Text(c, "·").TextColor(a.pal.faint) }

// metaLink is a name in that line that leads to a page.
func (a *App) metaLink(c *ui.Context, label, path string) {
	t := ui.Text(c, label).FontWeight(600).SingleLine().Cursor(ui.CursorPointer)
	if t.Hovered() {
		t.Underline()
	}
	if t.Clicked() {
		a.goTo(path)
	}
}

// albumPage shows an album and its songs.
func (a *App) albumPage(c *ui.Context, r *ui.Route) {
	id := r.Param("id")
	al := a.lib.Album(id)
	if al == nil && a.spotifyItem(id) {
		// One the library does not know, as a link of a song: read whole.
		r.Title("Album")
		a.fetchAlbumSongs(id, nil)
		if err := a.pages.fetchErr["album:"+id]; err != "" {
			a.emptyState(c, "circle-alert", "Could not read this album", err)
		} else {
			a.emptyState(c, "disc-3", "Reading the album…", "")
		}
		return
	}
	if al == nil {
		r.Title("Album")
		a.loadingOr(c, "disc-3", "Album not found", "It may have been removed from the library.")
		return
	}
	r.Title(al.Name)
	songs := a.lib.AlbumSongs(id)
	if len(songs) == 0 || al.Partial {
		a.fetchAlbumSongs(id, nil)
		if got, ok := a.pages.fetched["album:"+id]; ok || len(songs) == 0 {
			songs = got
		}
	}
	rows := a.rows(c, "/album/"+id, fmt.Sprint(len(songs), a.pages.fetchErr["album:"+id]), func(add func(func(c *ui.Context))) {
		artistID := a.artistOf(al.ArtistIDs)
		add(func(c *ui.Context) {
			a.hero(c, hero{
				kind: "Album", title: al.Name, id: al.ID, tag: al.ImageTag, glyph: "disc-3",
				meta: func() {
					if artistID != "" {
						a.metaLink(c, al.Artist, "/artist/"+artistID)
					} else if al.Artist != "" {
						ui.Text(c, al.Artist).FontWeight(600).SingleLine()
					}
					if al.Year > 0 {
						a.metaDot(c)
						a.metaText(c, fmt.Sprint(al.Year))
					}
					if len(songs) > 0 {
						var secs float64
						for _, s := range songs {
							secs += s.Seconds
						}
						a.metaDot(c)
						a.metaText(c, count(len(songs), "song", "songs")+", "+long(secs))
					}
				},
				play:     func() { a.player.play(songs, 0) },
				shuffle:  func() { a.player.playShuffled(songs) },
				favorite: &al.Favorite, favoriteID: al.ID,
				download: func() (int, float64) { return a.downloads.group(songs) },
				setDownload: func(on bool) {
					if on {
						a.downloads.addAlbum(al, songs)
					} else {
						a.downloads.removeAlbum(al)
					}
				},
				menu:       func(m *ui.Menu) { a.albumMenu(m, al) },
				menuHas:    true,
				noDownload: a.spotifyItem(al.ID),
			})
		})
		switch {
		case len(songs) > 0:
			add(func(c *ui.Context) { a.listHeader(c, "#", false) })
		case a.pages.fetchErr["album:"+id] != "":
			add(func(c *ui.Context) {
				a.emptyState(c, "circle-alert", "Could not read this album's songs", a.pages.fetchErr["album:"+id])
			})
		default:
			add(func(c *ui.Context) {
				ui.Text(c, "Reading the songs…").TextColor(a.pal.muted).Padding(20, pagePad)
			})
		}
		discs := 0
		for _, s := range songs {
			discs = max(discs, s.Disc)
		}
		lastDisc := -1
		for i, s := range songs {
			if discs > 1 && s.Disc != lastDisc {
				lastDisc = s.Disc
				add(func(c *ui.Context) {
					ui.Row(c).Gap(8).Padding(16, pagePad, 6).Children(func() {
						ui.Icon(c, assets.Icon("disc")).Size(14, 14).TextColor(a.pal.muted)
						ui.Textf(c, "Disc %d", s.Disc).FontWeight(600).TextColor(a.pal.muted)
					})
				})
			}
			number := s.Track
			if number == 0 {
				number = i + 1
			}
			add(func(c *ui.Context) {
				// The album's artist is named once, above: a song names
				// its own only when they differ.
				a.songRow(c.Key(s.ID), songRow{song: s, number: number, hideArtist: s.Artist == al.Artist, play: func() { a.player.play(songs, i) }, list: songs, at: i})
			})
		}
		// More by the artist.
		if artistID != "" {
			var more []*library.Album
			for _, o := range a.lib.ArtistAlbums(artistID) {
				if o.ID != al.ID {
					more = append(more, o)
				}
			}
			cols := a.columns(c)
			if len(more) > 0 {
				a.section(add, "More by "+a.lib.Artist(artistID).Name, func(c *ui.Context) {
					if len(more) > cols && a.textButton(c, "Show all").Clicked() {
						a.goTo("/artist/" + artistID)
					}
				})
				more = more[:min(len(more), cols)]
				tileRows(add, len(more), cols, func(c *ui.Context, i int) {
					a.albumTile(c, more[i], yearOr(more[i]))
				})
			}
		}
	})
	a.list(c, rows)
}

// yearOr is the line under an album where its artist is known already.
func yearOr(al *library.Album) string {
	if al.Year > 0 {
		return fmt.Sprint(al.Year)
	}
	return al.Artist
}

// artistPage shows an artist: their most played songs, their albums, and
// the albums of others they are on.
func (a *App) artistPage(c *ui.Context, r *ui.Route) {
	id := r.Param("id")
	ar := a.lib.Artist(id)
	if ar == nil && a.spotifyItem(id) {
		r.Title("Artist")
		a.spotifyArtist(id)
		a.emptyState(c, "mic-vocal", "Reading the artist…", "")
		return
	}
	if ar == nil {
		r.Title("Artist")
		a.loadingOr(c, "mic-vocal", "Artist not found", "They may have been removed from the library.")
		return
	}
	r.Title(ar.Name)
	about := a.detail(id)
	similar := a.similarArtists(id)
	rows := a.rows(c, "/artist/"+id, fmt.Sprint(about, len(similar)), func(add func(func(c *ui.Context))) {
		albums := a.lib.ArtistAlbums(id)
		songs := a.artistSongs(id)
		cols := a.columns(c)
		add(func(c *ui.Context) {
			a.hero(c, hero{
				kind: "Artist", title: ar.Name, id: ar.ID, tag: ar.ImageTag, glyph: "mic-vocal", round: true,
				meta: func() {
					a.metaText(c, count(len(albums), "album", "albums"))
					a.metaDot(c)
					a.metaText(c, count(len(songs), "song", "songs"))
				},
				play:     func() { a.player.play(songs, 0) },
				shuffle:  func() { a.player.playShuffled(songs) },
				favorite: &ar.Favorite, favoriteID: ar.ID,
				menu: func(m *ui.Menu) { a.artistMenu(m, ar) },
			})
		})
		// What was played most, where anything was.
		top := slices.Clone(songs)
		slices.SortStableFunc(top, func(x, y *library.Song) int { return cmp.Compare(y.Plays, x.Plays) })
		for i, s := range top {
			if s.Plays == 0 || i == 5 {
				top = top[:i]
				break
			}
		}
		if len(top) > 0 {
			a.section(add, "Most played", nil)
			for i, s := range top {
				add(func(c *ui.Context) {
					a.songRow(c.Key("top-"+s.ID), songRow{song: s, showAlbum: true, hideArtist: true, play: func() { a.player.play(top, i) }, list: top, at: i})
				})
			}
		}
		if len(albums) > 0 {
			a.section(add, "Albums", nil)
			tileRows(add, len(albums), cols, func(c *ui.Context, i int) { a.albumTile(c, albums[i], yearOr(albums[i])) })
		}
		if on := a.lib.AppearsOn(id); len(on) > 0 {
			a.section(add, "Appears on", nil)
			tileRows(add, len(on), cols, func(c *ui.Context, i int) { a.albumTile(c, on[i], "") })
		}
		if len(similar) > 0 {
			a.section(add, "Fans also like", nil)
			tileRows(add, len(similar), cols, func(c *ui.Context, i int) { a.artistTile(c, similar[i]) })
		}
		if about != "" {
			a.section(add, "About", nil)
			add(func(c *ui.Context) {
				ui.Text(c, about).TextColor(a.pal.muted).LineHeight(1.5).MaxWidth(720).Padding(0, pagePad).Selectable()
			})
		}
	})
	a.list(c, rows)
}

// detail is what the server tells of an artist beyond the library.
type detail struct {
	overview string
	asked    bool
	// similar are the artists the server finds like this one, by ID.
	similar      []string
	askedSimilar bool
}

// similarArtists returns the artists of the library that the server finds
// like an artist, none until it has told.
func (a *App) similarArtists(id string) []*library.Artist {
	d := a.details[id]
	if d == nil {
		d = &detail{}
		a.details[id] = d
	}
	if cl := a.clientFor(id); cl != nil && !d.askedSimilar {
		d.askedSimilar = true
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			items, err := cl.SimilarArtists(ctx, id, 14)
			if err != nil {
				return
			}
			a.update(func() {
				for _, it := range items {
					d.similar = append(d.similar, it.ID)
				}
			})
		}()
	}
	var out []*library.Artist
	for _, sid := range d.similar {
		if ar := a.lib.Artist(sid); ar != nil && sid != id {
			out = append(out, ar)
		}
	}
	return out
}

// detail returns the overview of an artist, "" until the server gave it.
func (a *App) detail(id string) string {
	d := a.details[id]
	if d == nil {
		d = &detail{}
		a.details[id] = d
	}
	if a.spotifyItem(id) {
		a.spotifyArtist(id) // their albums, as Spotify has them
		return ""
	}
	if cl := a.clientFor(id); !d.asked && cl != nil {
		d.asked = true
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			it, err := cl.Item(ctx, id)
			if err != nil || it.Overview == "" {
				return
			}
			a.update(func() { d.overview = plain(it.Overview) })
		}()
	}
	return d.overview
}

// plain strips the tags of the HTML some overviews are written in.
func plain(s string) string {
	var b strings.Builder
	depth := 0
	for _, r := range strings.NewReplacer("<br>", "\n", "<br/>", "\n", "<br />", "\n", "</p>", "\n\n").Replace(s) {
		switch {
		case r == '<':
			depth++
		case r == '>' && depth > 0:
			depth--
		case depth == 0:
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

// fetchPlaylist asks the server for the songs of a playlist, in its
// order, unless it told already.
func (a *App) fetchPlaylist(id string, then func([]*library.Song)) {
	ac := a.accountFor(id)
	if ac == nil {
		return
	}
	if ac.sp != nil {
		a.spotifyPlaylistSongs(id, then)
		return
	}
	cl, own := ac.jf, library.Of(ac.slot)
	a.fetch("playlist:"+id, func(ctx context.Context) ([]*library.Song, error) {
		items, err := cl.PlaylistItems(ctx, id)
		if err != nil {
			return nil, err
		}
		var songs []*library.Song
		for i := range items {
			if items[i].Type != "Audio" {
				continue // playlists may hold videos too
			}
			s := library.SongOf(&items[i])
			s.Entry = items[i].PlaylistItemID
			library.PrepareSong(&s)
			s.Owners = own
			songs = append(songs, &s)
		}
		return songs, nil
	}, then)
}

// playlists returns the playlists to show: the user's own, and those
// others made public when the settings ask for them.
func (a *App) playlists() []*library.Playlist {
	key := fmt.Sprint(a.libGen, a.settings.OthersPlaylists)
	s := &a.pages.playlists
	if s.key != key {
		s.key, s.list = key, nil
		for i := range a.lib.Playlists {
			if pl := &a.lib.Playlists[i]; !pl.Others || a.settings.OthersPlaylists {
				s.list = append(s.list, pl)
			}
		}
		a.pages.playlistNotes = playlistNotes(s.list)
	}
	return s.list
}

// playlistsPage shows the user's playlists.
func (a *App) playlistsPage(c *ui.Context) {
	playlists := a.playlists()
	if len(playlists) == 0 {
		detail := "Make one here, or in Jellyfin: playlists show on every device."
		if len(a.lib.Playlists) > 0 {
			detail = "The server has playlists that others made public: Settings can show them."
		}
		if a.syncing && a.lib.IsEmpty() {
			a.loadingOr(c, "list-music", "No playlists", detail)
			return
		}
		ui.Column(c).Grow(1).Children(func() {
			a.pageTitle(c, "Playlists", "", func() {
				if a.pillButton(c, "plus", "New playlist", false).Clicked() {
					a.newPlaylist(nil, "")
				}
			})
			a.emptyState(c, "list-music", "No playlists", detail)
		})
		return
	}
	cols := a.columns(c)
	rows := a.rows(c, "/playlists", fmt.Sprint(a.settings.OthersPlaylists), func(add func(func(c *ui.Context))) {
		add(func(c *ui.Context) {
			a.pageTitle(c, "Playlists", count(len(playlists), "playlist", "playlists"), func() {
				if a.pillButton(c, "plus", "New playlist", false).Clicked() {
					a.newPlaylist(nil, "")
				}
			})
		})
		tileRows(add, len(playlists), cols, func(c *ui.Context, i int) { a.playlistTile(c, playlists[i]) })
	})
	a.list(c, rows)
}

// playlistPage shows a playlist and its songs, which the server lists
// when the page first shows.
func (a *App) playlistPage(c *ui.Context, r *ui.Route) {
	id := r.Param("id")
	pl := a.lib.Playlist(id)
	if pl == nil {
		r.Title("Playlist")
		a.loadingOr(c, "list-music", "Playlist not found", "It may have been removed.")
		return
	}
	r.Title(pl.Name)
	key := "playlist:" + id
	a.fetchPlaylist(id, nil)
	if pl.Followed && a.spotty.closed[id] {
		a.followedPlaylistPage(c, pl)
		return
	}
	fetched, done := a.pages.fetched[key]
	fromServer := done // the server's, whose songs move
	if saved := a.downloads.playlists[id]; saved != nil && !done && (a.offline || a.pages.fetchErr[key] != "") {
		// The server is away: the playlist as it was downloaded.
		for _, sid := range saved.Songs {
			if s := a.downloads.songs[sid]; s != nil {
				fetched = append(fetched, s)
			}
		}
		done = true
	}
	songs := a.librarySongs(fetched)
	rows := a.rows(c, "/playlist/"+id, fmt.Sprint(done, len(songs), a.pages.fetchErr[key], a.pages.reordered), func(add func(func(c *ui.Context))) {
		add(func(c *ui.Context) {
			h := hero{
				kind: "Playlist", title: pl.Name, id: pl.ID, tag: pl.ImageTag, glyph: "list-music",
				meta: func() {
					if done {
						var secs float64
						for _, s := range songs {
							secs += s.Seconds
						}
						a.metaText(c, count(len(songs), "song", "songs")+", "+long(secs))
					} else {
						a.metaText(c, count(pl.Songs, "song", "songs"))
					}
				},
			}
			h.menu = func(m *ui.Menu) {
				a.playlistEditMenu(m, pl)
				a.pinMenu(m, "playlist", pl.ID, pl.Name)
			}
			if len(songs) > 0 {
				h.play = func() { a.player.play(songs, 0) }
				h.shuffle = func() { a.player.playShuffled(songs) }
				h.noDownload = a.spotifyItem(pl.ID)
				h.download = func() (int, float64) { return a.downloads.group(songs) }
				h.setDownload = func(on bool) {
					if on {
						a.downloads.addPlaylist(pl, songs)
					} else {
						a.downloads.removePlaylist(pl.ID)
					}
				}
			}
			a.hero(c, h)
		})
		switch {
		case a.pages.fetchErr[key] != "" && !done:
			add(func(c *ui.Context) {
				a.emptyState(c, "circle-alert", "Could not read this playlist", a.pages.fetchErr[key])
			})
		case !done:
			add(func(c *ui.Context) {
				ui.Text(c, "Reading the songs…").TextColor(a.pal.muted).Padding(20, pagePad)
			})
		case len(songs) == 0:
			add(func(c *ui.Context) {
				detail := "Right-click a song, or an album, and choose Add to Playlist."
				if pl.Others {
					detail = "Nothing has been added to it yet."
				}
				a.emptyState(c, "list-music", "This playlist is empty", detail)
			})
		default:
			add(func(c *ui.Context) { a.listHeader(c, "", true) })
			for i, s := range songs {
				add(func(c *ui.Context) {
					row := songRow{song: s, showAlbum: true, play: func() { a.player.play(songs, i) }, list: songs, at: i}
					if !pl.Others && !pl.Followed && fromServer {
						// The songs drag to another place.
						row.move = func(from []int, to int) { a.movePlaylistSongs(pl, fetched, from, to) }
					}
					if !pl.Others && !pl.Followed && fetched[i].Entry != "" {
						entry := fetched[i]
						row.extra = func(m *ui.Menu) {
							if i > 0 && m.Item("Move Up").Chosen() {
								a.moveInPlaylist(pl, entry, i-1)
							}
							if i < len(fetched)-1 && m.Item("Move Down").Chosen() {
								a.moveInPlaylist(pl, entry, i+1)
							}
							if m.Item("Remove from This Playlist").Chosen() {
								a.removeFromPlaylist(pl, entry, i)
							}
							m.Separator()
						}
					}
					a.songRow(c.Key(fmt.Sprint(i, s.ID)), row)
				})
			}
		}
	})
	a.list(c, rows)
}

// favoriteSorts are the orders of the songs of Favorites. The server
// does not tell when a song was liked, so there is no order of that.
var favoriteSorts = []string{"Title", "Artist", "Album", "Recently Added"}

// favoritesPage shows what the user marked: artists, albums and songs.
func (a *App) favoritesPage(c *ui.Context) {
	var artists []*library.Artist
	var albums []*library.Album
	var songs []*library.Song
	if !slices.Contains(favoriteSorts, a.settings.FavoriteSort) {
		a.settings.FavoriteSort = favoriteSorts[0]
	}
	rows := a.rows(c, "/favorites", a.settings.FavoriteSort+a.sourceKey(), func(add func(func(c *ui.Context))) {
		for i := range a.lib.Artists {
			if ar := &a.lib.Artists[i]; ar.Favorite && a.fromSource(ar.Owners, ar.ID) {
				artists = append(artists, ar)
			}
		}
		for i := range a.lib.Albums {
			if al := &a.lib.Albums[i]; al.Favorite && a.fromSource(al.Owners, al.ID) {
				albums = append(albums, al)
			}
		}
		for _, s := range a.songsBy("Title") {
			if s.Favorite && a.fromSource(s.Owners, s.ID) {
				songs = append(songs, s)
			}
		}
		songs = orderSongs(songs, a.settings.FavoriteSort)
		if len(artists)+len(albums)+len(songs) == 0 {
			return
		}
		cols := a.columns(c)
		add(func(c *ui.Context) {
			a.pageTitle(c, "Favorites", "", func() {
				a.sourceSelect(c)
				if len(songs) > 0 && a.pillButton(c, "play-fill", "Play", true).Clicked() {
					a.player.play(songs, 0)
				}
				if len(songs) > 0 && a.pillButton(c, "shuffle", "Shuffle", false).Clicked() {
					a.player.playShuffled(songs)
				}
			})
		})
		if len(artists) > 0 {
			a.section(add, "Artists", nil)
			tileRows(add, len(artists), cols, func(c *ui.Context, i int) { a.artistTile(c, artists[i]) })
		}
		if len(albums) > 0 {
			a.section(add, "Albums", nil)
			tileRows(add, len(albums), cols, func(c *ui.Context, i int) { a.albumTile(c, albums[i], "") })
		}
		if len(songs) > 0 {
			a.section(add, "Songs", func(c *ui.Context) {
				if a.sortSelect(c, "favorite-sort", &a.settings.FavoriteSort, favoriteSorts) {
					a.saveSettings()
				}
			})
			add(func(c *ui.Context) { a.listHeader(c, "", true) })
			for i, s := range songs {
				add(func(c *ui.Context) {
					a.songRow(c.Key(s.ID), songRow{song: s, showAlbum: true, play: func() { a.player.play(songs, i) }, list: songs, at: i})
				})
			}
		}
	})
	if len(rows) == 0 {
		a.loadingOr(c, "heart", "No favorites yet", "The heart on a song, an album or an artist keeps it here.")
		return
	}
	a.list(c, rows)
}

// downloadsPage shows what is kept on this computer: albums, playlists
// and songs, with the room they take.
func (a *App) downloadsPage(c *ui.Context) {
	d := a.downloads
	if len(d.songs) == 0 {
		a.emptyState(c, "circle-arrow-down", "Nothing downloaded", "Download an album, a playlist or a song from its page or its menu, and it plays here without the server.")
		return
	}
	size := d.size()
	waiting := len(d.order) + len(d.active)
	rows := a.rows(c, "/downloads", fmt.Sprint(len(d.songs), len(d.done), waiting, len(d.failed), size, a.offline), func(add func(func(c *ui.Context))) {
		songs := d.list()
		var here []*library.Song
		for _, s := range songs {
			if d.done[s.ID] {
				here = append(here, s)
			}
		}
		sub := count(len(d.done), "song", "songs") + ", " + bytesText(size)
		switch {
		case waiting > 0:
			sub += " · " + count(waiting, "song", "songs") + " to go"
		case len(d.failed) > 0:
			sub += " · " + count(len(d.failed), "song", "songs") + " could not be downloaded"
		}
		add(func(c *ui.Context) {
			a.pageTitle(c, "Downloads", sub, func() {
				if len(d.failed) > 0 && a.pillButton(c, "refresh-cw", "Try again", false).Clicked() {
					d.retry()
				}
				if len(here) > 0 && a.pillButton(c, "shuffle", "Shuffle", false).Clicked() {
					a.player.playShuffled(here)
				}
				// Quieter than playing: it asks first, and is rarely meant.
				if a.textButton(c, "Remove all").Height(36).Radius(18).Padding(0, 14).Clicked() {
					a.ask(promptState{
						title: "Remove all downloads?", text: "Every downloaded song is deleted from this computer. They stay on the server, to stream or download again.",
						confirm: "Remove All", danger: true,
						run: func(string) { d.removeAll() },
					})
				}
			})
		})
		cols := a.columns(c)
		var albums []*library.Album
		for i := range a.lib.Albums {
			if d.albums[a.lib.Albums[i].ID] {
				albums = append(albums, &a.lib.Albums[i])
			}
		}
		if len(albums) > 0 {
			a.section(add, "Albums", nil)
			tileRows(add, len(albums), cols, func(c *ui.Context, i int) { a.albumTile(c, albums[i], "") })
		}
		var playlists []*library.Playlist
		for i := range a.lib.Playlists {
			if d.playlists[a.lib.Playlists[i].ID] != nil {
				playlists = append(playlists, &a.lib.Playlists[i])
			}
		}
		if len(playlists) > 0 {
			a.section(add, "Playlists", nil)
			tileRows(add, len(playlists), cols, func(c *ui.Context, i int) { a.playlistTile(c, playlists[i]) })
		}
		a.section(add, "Songs", nil)
		add(func(c *ui.Context) { a.listHeader(c, "", true) })
		for i, s := range songs {
			add(func(c *ui.Context) {
				a.songRow(c.Key(s.ID), songRow{song: s, showAlbum: true, hideDownloaded: true, play: func() { a.player.play(songs, i) }, list: songs, at: i})
			})
		}
	})
	a.list(c, rows)
}
