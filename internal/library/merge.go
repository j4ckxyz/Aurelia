package library

import (
	"math/bits"
	"slices"
)

// Owners is a set of the accounts of a merged library, by their place in
// it: bit i is the account i.
type Owners uint32

// MaxAccounts is how many accounts a library can be merged of.
const MaxAccounts = 32

// Of is the set of the account i alone.
func Of(i int) Owners { return 1 << uint(i) }

// Has reports whether the account i is of the set.
func (o Owners) Has(i int) bool { return o&Of(i) != 0 }

// First is the first account of the set, -1 for none.
func (o Owners) First() int {
	if o == 0 {
		return -1
	}
	return bits.TrailingZeros32(uint32(o))
}

// Each calls fn with each account of the set, the first first.
func (o Owners) Each(fn func(i int)) {
	for o != 0 {
		i := bits.TrailingZeros32(uint32(o))
		fn(i)
		o &^= Of(i)
	}
}

// Merge makes one library of those of several accounts, the account i
// being parts[i]. A part that is nil is an account with nothing read yet.
//
// One item that two accounts have, as two users of one server do, is in
// it once: a favorite where either likes it, played as often as both
// played it, and when either played it last. Items of different services
// or servers have different IDs, and are each in it.
//
// A merge of one part read, the others nil, is that part itself, its
// items marked as its account's: nothing is copied.
func Merge(parts []*Library) *Library {
	only := -1
	for i, p := range parts {
		switch {
		case p == nil:
		case only == -1:
			only = i
		default:
			only = -2
		}
	}
	if only >= 0 && only < MaxAccounts {
		l := parts[only]
		l.own(Of(only))
		return l
	}
	var d Data
	d.Version = dataVersion
	songs := map[string]int{}
	albums := map[string]int{}
	artists := map[string]int{}
	playlists := map[string]int{}
	type more struct{ songs, albums, artists map[string]bool }
	seen := more{map[string]bool{}, map[string]bool{}, map[string]bool{}}
	topSongs, topArtists := map[string]bool{}, map[string]bool{}
	for i, p := range parts {
		if p == nil || i >= MaxAccounts {
			continue
		}
		me := Of(i)
		if p.SyncedAt.After(d.SyncedAt) {
			d.SyncedAt = p.SyncedAt
		}
		for _, s := range p.Songs {
			liked := Owners(0)
			if s.Favorite {
				liked = me
			}
			if at, ok := songs[s.ID]; ok {
				m := &d.Songs[at]
				m.Owners |= me
				m.Liked |= liked
				m.Favorite = m.Favorite || s.Favorite
				m.Plays += s.Plays
				m.LastPlayed = max(m.LastPlayed, s.LastPlayed)
				m.HasLyrics = m.HasLyrics || s.HasLyrics
				continue
			}
			s.Owners, s.Liked = me, liked
			songs[s.ID] = len(d.Songs)
			d.Songs = append(d.Songs, s)
		}
		for _, al := range p.Albums {
			liked := Owners(0)
			if al.Favorite {
				liked = me
			}
			if at, ok := albums[al.ID]; ok {
				m := &d.Albums[at]
				m.Owners |= me
				m.Liked |= liked
				m.Favorite = m.Favorite || al.Favorite
				continue
			}
			al.Owners, al.Liked = me, liked
			albums[al.ID] = len(d.Albums)
			d.Albums = append(d.Albums, al)
		}
		for _, ar := range p.Artists {
			liked := Owners(0)
			if ar.Favorite {
				liked = me
			}
			if at, ok := artists[ar.ID]; ok {
				m := &d.Artists[at]
				m.Owners |= me
				m.Liked |= liked
				m.Favorite = m.Favorite || ar.Favorite
				if m.ImageTag == "" {
					m.ImageTag = ar.ImageTag
				}
				continue
			}
			ar.Owners, ar.Liked = me, liked
			artists[ar.ID] = len(d.Artists)
			d.Artists = append(d.Artists, ar)
		}
		for _, pl := range p.Playlists {
			if at, ok := playlists[pl.ID]; ok {
				m := &d.Playlists[at]
				m.Owners |= me
				// Of one of the accounts, it is the user's own.
				if !pl.Others && !pl.Unsure {
					m.Others, m.Unsure = false, false
				}
				continue
			}
			pl.Owners = me
			playlists[pl.ID] = len(d.Playlists)
			d.Playlists = append(d.Playlists, pl)
		}
		// What is beyond the library: once, of the account that has it
		// first.
		for _, s := range p.MoreSongs {
			if _, own := songs[s.ID]; !own && !seen.songs[s.ID] {
				seen.songs[s.ID] = true
				s.Owners = me
				d.MoreSongs = append(d.MoreSongs, s)
			}
		}
		for _, al := range p.MoreAlbums {
			if _, own := albums[al.ID]; !own && !seen.albums[al.ID] {
				seen.albums[al.ID] = true
				al.Owners = me
				d.MoreAlbums = append(d.MoreAlbums, al)
			}
		}
		for _, ar := range p.MoreArtists {
			if _, own := artists[ar.ID]; !own && !seen.artists[ar.ID] {
				seen.artists[ar.ID] = true
				ar.Owners = me
				d.MoreArtists = append(d.MoreArtists, ar)
			}
		}
		for _, id := range p.TopSongs {
			if !topSongs[id] {
				topSongs[id] = true
				d.TopSongs = append(d.TopSongs, id)
			}
		}
		for _, id := range p.TopArtists {
			if !topArtists[id] {
				topArtists[id] = true
				d.TopArtists = append(d.TopArtists, id)
			}
		}
	}
	// One beyond an account's library may be in another's.
	d.MoreSongs = slices.DeleteFunc(d.MoreSongs, func(s Song) bool { _, own := songs[s.ID]; return own })
	d.MoreAlbums = slices.DeleteFunc(d.MoreAlbums, func(al Album) bool { _, own := albums[al.ID]; return own })
	d.MoreArtists = slices.DeleteFunc(d.MoreArtists, func(ar Artist) bool { _, own := artists[ar.ID]; return own })
	return Build(d)
}

// own marks every item of the library as of the accounts o.
func (l *Library) own(o Owners) {
	for i := range l.Songs {
		s := &l.Songs[i]
		s.Owners = o
		if s.Favorite {
			s.Liked = o
		}
	}
	for i := range l.MoreSongs {
		l.MoreSongs[i].Owners = o
	}
	for i := range l.Albums {
		al := &l.Albums[i]
		al.Owners = o
		if al.Favorite {
			al.Liked = o
		}
	}
	for i := range l.MoreAlbums {
		l.MoreAlbums[i].Owners = o
	}
	for i := range l.Artists {
		ar := &l.Artists[i]
		ar.Owners = o
		if ar.Favorite {
			ar.Liked = o
		}
	}
	for i := range l.MoreArtists {
		l.MoreArtists[i].Owners = o
	}
	for i := range l.Playlists {
		l.Playlists[i].Owners = o
	}
}
