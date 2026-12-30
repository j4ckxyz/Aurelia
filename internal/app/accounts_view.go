package app

import (
	"fmt"
	"strconv"

	"github.com/egoist/mygo/ui"

	"aurelia/assets"
	"aurelia/internal/library"
)

// The accounts as the user sees them: in the settings, a list of them to
// add to and sign out of; and on what they hold, a small mark of the
// service it is from, while there is more than one.

// accountsCard lists the accounts signed in to, in the settings.
func (a *App) accountsCard(c *ui.Context) {
	p := a.pal
	list := a.accounts()
	for _, ac := range list {
		ui.Row(c.Key("account-"+ac.key)).Padding(12, 16).Gap(12).MinHeight(56).Children(func() {
			ui.Box(c).Size(32, 32).Radius(8).Center().Background(p.surface).Shrink(0).Children(func() {
				ui.Icon(c, assets.Icon(ac.brand())).Size(16, 16).TextColor(p.text)
			})
			ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
				ui.Row(c).Gap(6).Children(func() {
					title := ac.name()
					if who := ac.who(); who != "" {
						title = who + " · " + title
					}
					ui.Text(c, title).FontWeight(500).SingleLine()
					if ac.sp != nil {
						a.betaTag(c)
					}
				})
				dot, status := a.accountStatus(ac)
				ui.Row(c).Gap(6).Children(func() {
					ui.Box(c).Size(7, 7).Radius(4).Background(dot).Shrink(0)
					ui.Text(c, status).FontSize(12).TextColor(p.muted).SingleLine()
				})
			})
			ui.Row(c).Gap(8).Shrink(0).Children(func() {
				if a.pillButton(c.Key("signout-"+ac.key), "log-out", "Sign out", false).Clicked() {
					a.askSignOut(ac)
				}
			})
		})
	}
	ui.Row(c).Padding(12, 16).Gap(12).Children(func() {
		ui.Text(c, "Add accounts of more Jellyfin servers, other users of one, or Spotify: their music shows as one library.").FontSize(12).TextColor(p.muted).Grow(1)
		if a.pillButton(c.Key("add-account"), "plus", "Add Account", false).Clicked() {
			a.addAccountPage()
		}
	})
}

// accountStatus is a color and a few words of how an account's library is.
func (a *App) accountStatus(ac *account) (ui.Color, string) {
	p := a.pal
	switch {
	case ac.syncing && ac.progress.Total > 0:
		return p.accent, "Updating, " + strconv.Itoa(100*ac.progress.Done/ac.progress.Total) + "%"
	case ac.syncing:
		return p.accent, "Updating"
	case ac.syncErr != "":
		return p.warning, "Not reached: " + ac.syncErr
	case ac.lib != nil && !ac.lib.SyncedAt.IsZero():
		return p.success, count(len(ac.lib.Songs), "song", "songs") + " · updated " + ago(ac.lib.SyncedAt)
	case ac.lib != nil:
		return p.success, count(len(ac.lib.Songs), "song", "songs")
	}
	return p.muted, "Not read yet"
}

// askSignOut asks before signing out of an account, and what of it goes.
func (a *App) askSignOut(ac *account) {
	text := "Its music leaves the library here. Nothing changes on the server."
	if ac.sp != nil {
		text = "Its music leaves the library here. Nothing changes on Spotify."
	}
	if len(a.accounts()) == 1 {
		text = "It is the only account: Aurelia goes back to signing in."
	}
	a.ask(promptState{
		title: "Sign out of " + ac.name() + "?", text: text,
		confirm: "Sign Out", danger: true,
		run: func(string) {
			if a.accountOf(ac.key) == ac {
				a.removeAccount(ac)
			}
		},
	})
}

// addAccountPage opens the page of signing in, to sign in to one more
// account.
func (a *App) addAccountPage() {
	f := &a.login
	*f = loginForm{adding: true, clientID: a.settings.SpotifyClientID, proxy: a.settings.Proxy, proxyShown: a.settings.Proxy != ""}
}

// brand is the name of the icon of the account's service.
func (ac *account) brand() string {
	if ac.sp != nil {
		return "brand-spotify"
	}
	return "brand-jellyfin"
}

// sourceMark draws the marks of the services an item is of, while more
// than one is signed in to: o are its accounts, and id names it when it
// has none.
func (a *App) sourceMark(c *ui.Context, o library.Owners, id string, size float32) {
	if !a.mixedServices() {
		return
	}
	spot, jf := false, false
	if o == 0 {
		if ac := a.ownerOf(0, id); ac != nil {
			spot, jf = ac.sp != nil, ac.sp == nil
		}
	}
	for _, ac := range a.accounts() {
		if o.Has(ac.slot) {
			spot = spot || ac.sp != nil
			jf = jf || ac.sp == nil
		}
	}
	mark := func(name, tip string) {
		ui.Icon(c, assets.Icon(name)).Size(size, size).TextColor(a.pal.muted).Shrink(0).Tooltip(tip)
	}
	if jf {
		mark("brand-jellyfin", "Jellyfin")
	}
	if spot {
		mark("brand-spotify", "Spotify")
	}
}

// mixedServices reports whether accounts of both Jellyfin and Spotify
// are signed in to: what is shown says which it is of.
func (a *App) mixedServices() bool { return a.hasSpotify() && a.hasJellyfin() }

// sourceSelect is the drop-down that shows the library's pages of one
// account, or of all; nothing with one account.
func (a *App) sourceSelect(c *ui.Context) {
	list := a.accounts()
	if len(list) < 2 {
		return
	}
	options := []string{"All accounts"}
	value := options[0]
	for _, ac := range list {
		name := ac.name()
		if who := ac.who(); who != "" && a.sameName(ac) {
			name = who + " · " + name
		}
		options = append(options, name)
		if ac == a.source {
			value = name
		}
	}
	if ui.Select(c.Key("source"), &value, options).Width(170).Changed() {
		a.source = nil
		for i, name := range options[1:] {
			if name == value {
				a.source = list[i]
			}
		}
	}
}

// sameName reports whether another account goes by the name of ac, as
// two users of one server do: the user tells them apart.
func (a *App) sameName(ac *account) bool {
	for _, o := range a.accounts() {
		if o != ac && o.name() == ac.name() {
			return true
		}
	}
	return false
}

// sourceKey names the account the pages show, for what is built of it.
func (a *App) sourceKey() string {
	if a.source == nil {
		return ""
	}
	return " of " + a.source.key
}

// fromSource reports whether an item is of the account the pages show:
// o are its accounts, and id names it when it has none.
func (a *App) fromSource(o library.Owners, id string) bool {
	switch {
	case a.source == nil:
		return true
	case o != 0:
		return o.Has(a.source.slot)
	}
	return a.ownerOf(0, id) == a.source
}

func songOwners(s *library.Song) (library.Owners, string) { return s.Owners, s.ID }

// ofSource returns those of list of the account the pages show, kept in
// s while list and the account stay.
func ofSource[T any](a *App, s *sorted[T], list []T, owners func(T) (library.Owners, string)) []T {
	if a.source == nil {
		return list
	}
	key := fmt.Sprintf("%p %d%s", list, len(list), a.sourceKey())
	if s.key == key {
		return s.list
	}
	out := make([]T, 0, len(list))
	for _, x := range list {
		if o, id := owners(x); a.fromSource(o, id) {
			out = append(out, x)
		}
	}
	s.key, s.list = key, out
	return out
}
