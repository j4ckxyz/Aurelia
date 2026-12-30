package app

import (
	"context"
	"errors"
	"log"
	"runtime/debug"
	"slices"
	"time"

	"aurelia/internal/jellyfin"
	"aurelia/internal/library"
	"aurelia/internal/network"
	"aurelia/internal/spotify"
)

// Aurelia is signed in to any number of accounts at once: users of
// Jellyfin servers, on one server or many, and one of Spotify. Their
// libraries are shown as one. Each account's library is read and kept on
// its own, and the one shown is merged of them (library.Merge): an item
// is of the accounts that have it, which are asked of it.

// Account is an account the user is signed in to, as the settings keep
// it: of a Jellyfin server or of Spotify.
type Account struct {
	Jellyfin *jellyfin.Session `json:"jellyfin,omitempty"`
	Spotify  *spotify.Session  `json:"spotify,omitempty"`
}

// Key names the account, for what is kept of it on disk; "" for none.
func (ac Account) Key() string {
	switch {
	case ac.Spotify != nil:
		return ac.Spotify.Key()
	case ac.Jellyfin != nil:
		return ac.Jellyfin.ServerID + "-" + ac.Jellyfin.UserID
	}
	return ""
}

// queueKey names the account in the saved queue, as it always did.
func (ac Account) queueKey() string {
	switch {
	case ac.Spotify != nil:
		return ac.Spotify.Key()
	case ac.Jellyfin != nil:
		return ac.Jellyfin.ServerID + "/" + ac.Jellyfin.UserID
	}
	return ""
}

// migrateAccounts moves the session of an older version's settings, one
// server's or Spotify's, into the accounts.
func (s *Settings) migrateAccounts() {
	add := func(ac Account) {
		if !slices.ContainsFunc(s.Accounts, func(o Account) bool { return o.Key() == ac.Key() }) {
			s.Accounts = append(s.Accounts, ac)
		}
	}
	if s.Session != nil {
		add(Account{Jellyfin: s.Session})
		s.Session = nil
	}
	if s.Spotify != nil {
		add(Account{Spotify: s.Spotify})
		s.Spotify = nil
	}
	s.Accounts = slices.DeleteFunc(s.Accounts, func(ac Account) bool { return ac.Key() == "" })
}

// account is an account signed in to, as the app has it while it runs.
type account struct {
	Account
	key string
	// slot is the account's place in the merged library (library.Owners),
	// which stays while it is signed in to, as others come and go.
	slot int
	jf   *jellyfin.Client // of a server's account
	sp   *spotify.Client  // of Spotify's
	// lib is the account's own library, nil until it is read.
	lib *library.Library
	// What reading the library does.
	syncing  bool
	progress library.Progress
	syncErr  string
	offline  bool
	// loaded is set once what was kept of the library on disk was read,
	// or found to be missing; synced once it was read from its service.
	loaded, synced bool
}

// name is how the account is named to the user.
func (ac *account) name() string {
	switch {
	case ac.Spotify != nil:
		return "Spotify"
	case ac.Jellyfin != nil:
		if n := ac.Jellyfin.ServerName; n != "" {
			return n
		}
		return network.HostOf(ac.Jellyfin.Server)
	}
	return ""
}

// who is the user of the account.
func (ac *account) who() string {
	switch {
	case ac.Spotify != nil:
		return ac.Spotify.UserName
	case ac.Jellyfin != nil:
		return ac.Jellyfin.UserName
	}
	return ""
}

// newAccount is an account to sign in to, in the first slot free of
// those signed in to, list.
func (a *App) newAccount(ac Account, list []*account) *account {
	n := &account{Account: ac, key: ac.Key()}
	for slices.ContainsFunc(list, func(o *account) bool { return o.slot == n.slot }) {
		n.slot++
	}
	switch {
	case ac.Spotify != nil:
		n.sp = spotify.New(*ac.Spotify, a.keepSpotify)
	case ac.Jellyfin != nil:
		n.jf = jellyfin.New(*ac.Jellyfin)
	}
	return n
}

// accounts returns the accounts signed in to, in their order, from any
// goroutine. The list is not changed: a new one takes its place.
func (a *App) accounts() []*account {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.accts
}

func (a *App) setAccounts(list []*account) {
	a.mu.Lock()
	a.accts = list
	a.mu.Unlock()
}

// accountOf returns the account of a key, or nil.
func (a *App) accountOf(key string) *account {
	for _, ac := range a.accounts() {
		if ac.key == key {
			return ac
		}
	}
	return nil
}

// signedIn reports whether an account is signed in to.
func (a *App) signedIn() bool { return len(a.accounts()) > 0 }

// hasJellyfin reports whether a server's account is signed in to, and
// hasSpotify whether Spotify is.
func (a *App) hasJellyfin() bool { return a.clientNow() != nil }
func (a *App) hasSpotify() bool  { return a.spotNow() != nil }

// isSpotify reports whether Spotify is all that is signed in to: what
// the whole app shows is Spotify's.
func (a *App) isSpotify() bool { return a.hasSpotify() && !a.hasJellyfin() }

// mixed reports whether the library is of more than one account, whose
// items then show where they are from.
func (a *App) mixed() bool { return len(a.accounts()) > 1 }

// clientNow returns the client of the first server signed in to, nil
// for none, from any goroutine: for what is not of one item, as the
// devices to play on.
func (a *App) clientNow() *jellyfin.Client {
	for _, ac := range a.accounts() {
		if ac.jf != nil {
			return ac.jf
		}
	}
	return nil
}

// spotNow returns Spotify's client, nil when not signed in to Spotify,
// from any goroutine.
func (a *App) spotNow() *spotify.Client {
	for _, ac := range a.accounts() {
		if ac.sp != nil {
			return ac.sp
		}
	}
	return nil
}

// primary is the session of the first server signed in to, nil for
// none.
func (a *App) primary() *jellyfin.Session {
	for _, ac := range a.accounts() {
		if ac.Jellyfin != nil {
			return ac.Jellyfin
		}
	}
	return nil
}

// spotifySession is Spotify's session, nil for none.
func (a *App) spotifySession() *spotify.Session {
	for _, ac := range a.accounts() {
		if ac.Spotify != nil {
			return ac.Spotify
		}
	}
	return nil
}

// serverID reports whether an ID is of a Jellyfin server's form: 32
// hexadecimal digits, where Spotify's are 22 letters and digits.
func serverItemID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F') {
			return false
		}
	}
	return true
}

// ownerOf is the account to ask of an item that the accounts o have:
// the first that answers, of those that have it. An item not of the
// library merged (o is 0), as one read since, is the first server's when
// its ID is of a server's form, and otherwise Spotify's.
func (a *App) ownerOf(o library.Owners, id string) *account {
	list := a.accounts()
	if len(list) == 1 {
		return list[0]
	}
	var first *account
	for _, ac := range list {
		if !o.Has(ac.slot) {
			continue
		}
		if !ac.offline {
			return ac
		}
		if first == nil {
			first = ac
		}
	}
	if first != nil {
		return first
	}
	spot := !serverItemID(id)
	for _, ac := range list {
		if (ac.sp != nil) == spot {
			return ac
		}
	}
	if len(list) > 0 {
		return list[0]
	}
	return nil
}

// owners returns the accounts that have the item of an ID, of any kind,
// 0 when the library does not know it.
func (a *App) owners(id string) library.Owners {
	l := a.lib
	switch {
	case l.Song(id) != nil:
		return l.Song(id).Owners
	case l.Album(id) != nil:
		return l.Album(id).Owners
	case l.Artist(id) != nil:
		return l.Artist(id).Owners
	case l.Playlist(id) != nil:
		return l.Playlist(id).Owners
	}
	return 0
}

// accountFor is the account to ask of the item of an ID; nil when signed
// in to none. It is for the interface's goroutine, which the library is
// of.
func (a *App) accountFor(id string) *account { return a.ownerOf(a.owners(id), id) }

// songAccount is the account a song is played from.
func (a *App) songAccount(s *library.Song) *account {
	if s == nil {
		return nil
	}
	return a.ownerOf(s.Owners, s.ID)
}

// clientFor is the client of the server to ask of the item of an ID,
// nil when it is not a server's.
func (a *App) clientFor(id string) *jellyfin.Client {
	if ac := a.accountFor(id); ac != nil {
		return ac.jf
	}
	return nil
}

// spotFor is Spotify's client when the item of an ID is Spotify's, and
// otherwise nil.
func (a *App) spotFor(id string) *spotify.Client {
	if ac := a.accountFor(id); ac != nil {
		return ac.sp
	}
	return nil
}

// songClient is the client of the server a song is of, nil for one of
// Spotify's.
func (a *App) songClient(s *library.Song) *jellyfin.Client {
	if ac := a.songAccount(s); ac != nil {
		return ac.jf
	}
	return nil
}

// clientOfKey returns, from any goroutine, the client of the server of
// an account, nil when it is signed out of: for what reaches the server
// later, as a song's stream.
func (a *App) clientOfKey(key string) *jellyfin.Client {
	if ac := a.accountOf(key); ac != nil {
		return ac.jf
	}
	return nil
}

// spotifySong reports whether a song is Spotify's, which Spotify plays.
// One of another's in a Jam is not, whatever its account would be here.
func (a *App) spotifySong(s *library.Song) bool {
	if a.foreign(s) {
		return false
	}
	ac := a.songAccount(s)
	return ac != nil && ac.sp != nil
}

// allSpotify reports whether songs are all Spotify's, which Spotify
// plays as a queue of its own.
func (a *App) allSpotify(songs []*library.Song) bool {
	if !a.hasSpotify() {
		return false
	}
	for _, s := range songs {
		if !a.spotifySong(s) {
			return false
		}
	}
	return len(songs) > 0
}

// spotifyItem reports whether the item of an ID is Spotify's.
func (a *App) spotifyItem(id string) bool { return a.spotFor(id) != nil }

// songOffline reports whether the server of a song does not answer.
func (a *App) songOffline(s *library.Song) bool {
	ac := a.songAccount(s)
	return ac != nil && ac.offline
}

// addAccount signs in to one more account, or again to one signed in to,
// and reads its library.
func (a *App) addAccount(ac Account) *account {
	key := ac.Key()
	list := slices.Clone(a.accounts())
	i := slices.IndexFunc(list, func(o *account) bool { return o.key == key })
	var n *account
	if i >= 0 {
		n = a.newAccount(ac, nil)
		n.slot = list[i].slot
		n.lib = list[i].lib // what was read of it stays until read again
		if a.source == list[i] {
			a.source = n
		}
		list[i] = n
		a.settings.Accounts[slices.IndexFunc(a.settings.Accounts, func(o Account) bool { return o.Key() == key })] = ac
	} else {
		if len(list) >= library.MaxAccounts {
			a.toast("Aurelia holds no more accounts")
			return nil
		}
		n = a.newAccount(ac, list)
		list = append(list, n)
		a.settings.Accounts = append(a.settings.Accounts, ac)
	}
	a.setAccounts(list)
	a.saveSettings()
	if n.jf != nil {
		a.listen()
	}
	a.openLibrary(n)
	return n
}

// removeAccount signs out of one account, here and on its server, and
// forgets what was kept of it.
func (a *App) removeAccount(ac *account) {
	list := slices.DeleteFunc(slices.Clone(a.accounts()), func(o *account) bool { return o == ac })
	if len(list) == 0 {
		a.signOut()
		return
	}
	// What plays of it stops, and what waits of it goes.
	p := a.player
	if cur := p.current(); cur != nil && a.songAccount(cur) == ac {
		p.stop()
	}
	a.settings.Accounts = slices.DeleteFunc(a.settings.Accounts, func(o Account) bool { return o.Key() == ac.key })
	a.setAccounts(list)
	a.saveSettings()
	if ac.sp != nil {
		a.spotHereStop()
		a.spotty = spotState{services: a.spotty.services}
		if a.player.far.isSpotify() {
			a.player.far = nil
		}
	}
	if ac.jf != nil {
		a.listen()
		c := ac.jf
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			c.Logout(ctx)
		}()
	}
	if a.source == ac {
		a.source = nil
	}
	a.merge()
	a.dropGone()
}

// dropGone takes out of the queue the songs of no account signed in to.
func (a *App) dropGone() {
	p := a.player
	if len(p.queue) == 0 {
		return
	}
	var live library.Owners
	for _, ac := range a.accounts() {
		live |= library.Of(ac.slot)
	}
	// A song of an account signed out of; one of no account known, by
	// the form of its ID, of a service signed out of. Not one a Jam
	// brought.
	gone := func(s *library.Song) bool {
		switch {
		case a.jam.keys[s] != "":
			return false
		case s.Owners != 0:
			return s.Owners&live == 0
		}
		spot := !serverItemID(s.ID)
		return !slices.ContainsFunc(a.accounts(), func(ac *account) bool { return (ac.sp != nil) == spot })
	}
	cur := p.current()
	if cur != nil && gone(cur) {
		p.stop()
		a.saveQueue()
		return
	}
	n := len(p.queue)
	p.queue = slices.DeleteFunc(p.queue, gone)
	p.unshuffled = slices.DeleteFunc(p.unshuffled, gone)
	if len(p.queue) != n {
		p.index = slices.Index(p.queue, cur)
		p.armNext()
		a.saveQueue()
	}
}

// openLibrary shows the library an account kept on disk, at once, and
// then reads it from its service in the background.
func (a *App) openLibrary(ac *account) {
	path := a.dirs.libraryFile(ac.key)
	go func() {
		l, err := library.Load(path)
		debug.FreeOSMemory() // what reading the file took
		a.update(func() {
			if a.accountOf(ac.key) != ac {
				return // signed out meanwhile
			}
			ac.loaded = true
			if err == nil && ac.lib == nil {
				ac.lib = l
				a.merge()
			}
			a.syncAccount(ac)
		})
	}()
}

// merge shows the libraries of the accounts as one.
func (a *App) merge() {
	list := a.accounts()
	var parts []*library.Library
	read := 0
	for _, ac := range list {
		for len(parts) <= ac.slot {
			parts = append(parts, nil)
		}
		parts[ac.slot] = ac.lib
		if ac.lib != nil {
			read++
		}
	}
	if read == 0 {
		a.setLibrary(library.Empty())
		return
	}
	if read == 1 {
		a.setLibrary(library.Merge(parts))
		return
	}
	// What was read of Spotify beyond the library is not in a merged one
	// made anew: it is asked for again as it is shown.
	a.spotty.artists = nil
	a.spotty.searches = nil
	a.setLibrary(library.Merge(parts))
}

// sync reads every account's library from its service.
func (a *App) sync() {
	for _, ac := range a.accounts() {
		a.syncAccount(ac)
	}
}

// syncAccount reads an account's library from its service, unless it is
// being read.
func (a *App) syncAccount(ac *account) {
	if ac.syncing {
		return
	}
	ac.syncing, ac.syncErr, ac.progress = true, "", library.Progress{}
	a.syncState()
	path := a.dirs.libraryFile(ac.key)
	prev := ac.lib
	go func() {
		var last time.Time
		progress := func(p library.Progress) {
			// The view need not hear of every page.
			if now := time.Now(); now.Sub(last) > 100*time.Millisecond || p.Done == p.Total {
				last = now
				a.update(func() { ac.progress = p; a.syncState() })
			}
		}
		partial := func(first *library.Data) {
			// A first run has nothing to show yet: the albums and the
			// artists, while the songs come.
			l := library.Build(*first)
			a.update(func() {
				if a.accountOf(ac.key) == ac && ac.lib == nil {
					ac.lib = l
					a.merge()
				}
			})
		}
		var data *library.Data
		var err error
		if ac.sp != nil {
			if prev == nil {
				prev = library.Empty()
			}
			data, err = library.SyncSpotify(context.Background(), ac.sp, prev, progress, partial)
		} else {
			data, err = library.Sync(context.Background(), ac.jf, progress, partial)
		}
		var l *library.Library
		if err == nil {
			l = library.Build(*data)
			if err := library.Save(path, data); err != nil {
				log.Print("saving the library: ", err)
			}
		}
		data = nil
		a.update(func() {
			ac.syncing = false
			defer a.syncState()
			// What reading the library took goes back to the system,
			// once the library before this one is let go.
			defer time.AfterFunc(2*time.Second, debug.FreeOSMemory)
			if a.accountOf(ac.key) != ac {
				return // signed out meanwhile
			}
			switch {
			case errors.Is(err, jellyfin.ErrUnauthorized), errors.Is(err, spotify.ErrUnauthorized):
				a.signedOut(ac)
			case err != nil:
				ac.syncErr = network.Friendly(err)
				ac.offline = true
			default:
				ac.offline, ac.synced = false, true
				ac.lib = l
				a.merge()
				a.warmImages()
				a.downloads.retry()
			}
		})
	}()
}

// signedOut is an account whose service no longer takes its sign-in: it
// is signed out of, and the user asked to sign in again.
func (a *App) signedOut(ac *account) {
	spot := ac.sp != nil
	msg := "The server no longer accepts this sign-in. Sign in again."
	if spot {
		msg = "Spotify no longer accepts this sign-in. Sign in again."
	}
	if len(a.accounts()) == 1 {
		a.signOut()
		a.login.spotify = spot
		a.login.err = msg
		return
	}
	a.removeAccount(ac)
	a.toastError(ac.name()+" signed out", errors.New(msg))
}

// syncState sums up the accounts' reading for the view: reading while
// any is, and what went wrong with the first that failed.
func (a *App) syncState() {
	list := a.accounts()
	a.syncing, a.syncErr, a.offline = false, "", len(list) > 0
	a.progress = library.Progress{}
	for _, ac := range list {
		if ac.syncing {
			a.syncing = true
			a.progress.Done += ac.progress.Done
			a.progress.Total += ac.progress.Total
		}
		if ac.syncErr != "" && a.syncErr == "" {
			a.syncErr = ac.syncErr
			if len(list) > 1 {
				a.syncErr = ac.name() + ": " + ac.syncErr
			}
		}
		if !ac.offline {
			a.offline = false
		}
	}
}

// likedBy returns the accounts an item is a favorite of, of the merged
// library, by which of its favorites fav is.
func (a *App) likedBy(id string, fav *bool) library.Owners {
	l := a.lib
	if s := l.Song(id); s != nil && fav == &s.Favorite {
		return s.Liked
	}
	if al := l.Album(id); al != nil && fav == &al.Favorite {
		return al.Liked
	}
	if ar := l.Artist(id); ar != nil && fav == &ar.Favorite {
		return ar.Liked
	}
	return 0
}

// favoriteInParts sets an item a favorite, or not, in the libraries of
// the accounts it changes in, so that it stays so when they are merged
// again: of the account ac when it becomes one, and of all when it stops.
func (a *App) favoriteInParts(id string, fav *bool, on bool, ac *account) {
	l := a.lib
	set := func(liked *library.Owners) {
		if on {
			*liked |= library.Of(ac.slot)
		} else {
			*liked = 0
		}
	}
	kind := 0
	switch {
	case l.Song(id) != nil && fav == &l.Song(id).Favorite:
		kind = 1
		set(&l.Song(id).Liked)
	case l.Album(id) != nil && fav == &l.Album(id).Favorite:
		kind = 2
		set(&l.Album(id).Liked)
	case l.Artist(id) != nil && fav == &l.Artist(id).Favorite:
		kind = 3
		set(&l.Artist(id).Liked)
	default:
		return
	}
	for _, o := range a.accounts() {
		if o.lib == nil || o.lib == l || on && o != ac {
			continue
		}
		switch kind {
		case 1:
			if s := o.lib.Song(id); s != nil {
				s.Favorite = on
			}
		case 2:
			if al := o.lib.Album(id); al != nil {
				al.Favorite = on
			}
		case 3:
			if ar := o.lib.Artist(id); ar != nil {
				ar.Favorite = on
			}
		}
	}
}
