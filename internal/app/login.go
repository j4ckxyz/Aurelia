package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"aurelia/assets"
	"aurelia/internal/spotify"
)

// loginForm is what the sign-in page holds.
type loginForm struct {
	server, user, password string
	// proxy is the proxy to sign in through, and proxyShown whether its
	// field shows: most people need none.
	proxy      string
	proxyShown bool
	busy       bool
	err        string
	// spotify chooses signing in to Spotify, with the client ID of the
	// user's own app, set up in steps: step is the one showing.
	spotify  bool
	clientID string
	step     int
	// adding is set while the page adds an account to those signed in
	// to, opened from the settings.
	adding bool
}

// loginPage asks for a server and who to sign in as.
func (a *App) loginPage(c *ui.Context) {
	p := a.pal
	f := &a.login
	bar := c.TitleBar()
	ui.Column(c).Fill().Children(func() {
		ui.Row(c).Height(max(bar.Height, topBarH)).DragWindow()
		body := func(width float32, children func()) {
			ui.Column(c).Width(width).Gap(14).AlignItems(ui.Stretch).Children(children)
		}
		form := func() {
			ui.Column(c).AlignItems(ui.Center).Gap(8).Margin(0, 0, 10).Children(func() {
				ui.Box(c).Size(64, 64).Radius(18).Center().Background(p.accent).Children(func() {
					ui.Icon(c, assets.Icon("logo")).Size(38, 38).TextColor(p.onAcc)
				})
				ui.Text(c, "Aurelia").FontSize(26).FontWeight(800).Margin(10, 0, 0)
				switch {
				case f.adding && f.spotify:
					ui.Text(c, "Add your Spotify account (beta)").TextColor(p.muted)
				case f.adding:
					ui.Text(c, "Add an account of a Jellyfin server").TextColor(p.muted)
				case f.spotify:
					ui.Text(c, "Sign in to Spotify (beta)").TextColor(p.muted)
				default:
					ui.Text(c, "Sign in to your Jellyfin server").TextColor(p.muted)
				}
			})
			a.serviceChoice(c)
			if f.spotify {
				a.spotifyForm(c)
				return
			}
			field := func(label string, value *string, placeholder string) ui.Element {
				var in ui.Element
				ui.Column(c).Gap(6).Children(func() {
					ui.Text(c, label).FontSize(12).FontWeight(600).TextColor(p.muted)
					in = ui.TextInput(c.Key(label), value).Placeholder(placeholder).Label(label).Height(36).Disabled(f.busy)
				})
				return in
			}
			server := field("Server", &f.server, "https://jellyfin.example.com")
			if f.server == "" && f.user == "" {
				server.AutoFocus()
			}
			user := field("Username", &f.user, "")
			pw := field("Password", &f.password, "").Password()
			ready := f.server != "" && f.user != "" && !f.busy
			submit := server.Submitted() || user.Submitted() || pw.Submitted()
			if f.proxyShown {
				if field("Proxy", &f.proxy, "socks5://host:1080 or http://host:8080").Submitted() {
					submit = true
				}
				ui.Text(c, "For networks that block your server: Aurelia reaches it through this HTTP or SOCKS5 proxy instead. Leave empty for none.").
					FontSize(12).TextColor(p.muted)
				if risk := proxyRisk(f.server); risk != "" && strings.TrimSpace(f.proxy) != "" {
					ui.Row(c).Gap(8).AlignItems(ui.Start).Children(func() {
						ui.Icon(c, assets.Icon("circle-alert")).Size(14, 14).TextColor(p.warning).Margin(1, 0, 0)
						ui.Text(c, risk).FontSize(12).TextColor(p.muted).Grow(1)
					})
				}
			}
			b := ui.ButtonBase(c).Height(38).Radius(p.radius).Margin(6, 0, 0).Disabled(!ready).Label("Sign in")
			switch {
			case !ready:
				b.Background(p.surface)
			case b.Hovered():
				b.Background(p.accentHover)
			default:
				b.Background(p.accent)
			}
			b.Children(func() {
				fg := p.onAcc
				if !ready {
					fg = p.muted
				}
				if f.busy {
					spin := ui.Icon(c, assets.Icon("loader-circle")).Size(16, 16).TextColor(fg)
					spin.Rotate(spin.Loop("spin", time.Second, ui.Linear) * 360)
					ui.Text(c, "Signing in…").TextColor(fg).FontWeight(600).Margin(0, 0, 0, 8)
					return
				}
				ui.Text(c, "Sign in").TextColor(fg).FontWeight(600)
			})
			if ready && (b.Clicked() || submit) {
				a.signIn()
			}
			if f.err != "" {
				ui.Row(c).Gap(8).AlignItems(ui.Start).Padding(10, 12).Radius(p.radius).Background(p.danger.Alpha(0.12)).Children(func() {
					ui.Icon(c, assets.Icon("circle-alert")).Size(15, 15).TextColor(p.danger).Margin(1, 0, 0)
					ui.Text(c, f.err).TextColor(p.text).Grow(1)
				})
			}
			ui.Row(c).Justify(ui.Center).Gap(4).Wrap().Children(func() {
				if !f.proxyShown && a.textButton(c, "Connect through a proxy").Clicked() {
					f.proxyShown = true
				}
				// Someone without a server listens in another's Jam.
				if !f.adding && a.textButton(c, "Join a friend's Jam (beta)").Clicked() {
					a.openJam()
				}
				if f.adding && a.textButton(c, "Cancel").Clicked() {
					a.cancelSpotifySignIn()
					*f = loginForm{}
				}
			})
		}
		if !f.spotify {
			ui.Column(c).Grow(1).Center().Padding(24).Children(func() { body(360, form) })
			return
		}
		// The steps of setting up Spotify are longer than a form, so they
		// scroll.
		ui.Scroll(c.Key("spotify-setup")).Grow(1).MinHeight(0).Children(func() {
			ui.Column(c).AlignItems(ui.Center).Padding(8, 24, 32).Children(func() { body(460, form) })
		})
	})
}

// serviceChoice chooses what to sign in to: a Jellyfin server, or
// Spotify.
func (a *App) serviceChoice(c *ui.Context) {
	p := a.pal
	f := &a.login
	ui.Row(c).Height(34).Padding(3).Gap(3).Radius(p.radius).Background(p.surface).Children(func() {
		for _, choice := range []struct {
			name    string
			spotify bool
		}{{"Jellyfin", false}, {"Spotify", true}} {
			on := f.spotify == choice.spotify
			b := ui.ButtonBase(c.Key("service-" + choice.name)).Grow(1).Basis(0).Height(28).Radius(p.radius - 2).Label(choice.name).Disabled(f.busy).Cursor(ui.CursorPointer)
			switch {
			case on:
				b.Background(p.bg)
			case b.Hovered():
				b.Background(p.hover)
			}
			b.Children(func() {
				ui.Row(c).Gap(6).Children(func() {
					t := ui.Text(c, choice.name).FontWeight(600)
					if !on {
						t.TextColor(p.muted)
					}
					if choice.spotify {
						a.betaTag(c) // Jellyfin is what Aurelia is made for
					}
				})
			})
			if b.Clicked() && !on {
				f.spotify, f.err = choice.spotify, ""
				if f.adding && f.spotify && a.hasSpotify() {
					f.err = "Aurelia is signed in to Spotify already. To use another Spotify account, sign out of " + a.spotifySession().UserName + " in Settings first."
				}
			}
		}
	})
}

// The steps of setting up Spotify.
const (
	stepNeeds = iota
	stepDashboard
	stepCreate
	stepClientID
	stepSignIn
)

// spotifyForm sets Spotify up, a step at a time: an app of the user's
// own on Spotify's developer site, whose client ID Aurelia signs in with,
// as Spotify serves apps it has not approved to five people each.
func (a *App) spotifyForm(c *ui.Context) {
	p := a.pal
	f := &a.login
	st := &a.spotty
	if f.clientID == "" && a.settings.SpotifyClientID != "" {
		f.clientID = a.settings.SpotifyClientID
	}
	if f.busy {
		f.step = stepSignIn
	}
	// Where the steps are, as dots: the first is what is needed.
	if f.step > stepNeeds {
		ui.Row(c).Gap(6).Justify(ui.Center).Children(func() {
			for i := stepDashboard; i <= stepSignIn; i++ {
				dot := ui.Box(c).Height(6).Radius(3)
				switch {
				case i == f.step:
					dot.Width(22).Background(p.accent)
				case i < f.step:
					dot.Width(6).Background(p.accent.Alpha(0.5))
				default:
					dot.Width(6).Background(p.border)
				}
			}
		})
	}
	title := func(n int, text string) {
		label := text
		if n > 0 {
			label = fmt.Sprintf("Step %d of 4", n)
		}
		ui.Column(c).Gap(4).Children(func() {
			if n > 0 {
				ui.Text(c, label).FontSize(11).FontWeight(600).LetterSpacing(0.6).TextColor(p.accent)
			}
			ui.Text(c, text).FontSize(20).FontWeight(800)
		})
	}
	para := func(text string) { ui.Text(c, text).TextColor(p.muted).LineHeight(1.45) }
	// copyRow is a value to put in Spotify's form, with a button that
	// copies it.
	copyRow := func(label, value string) {
		ui.Column(c).Gap(4).Children(func() {
			ui.Text(c, label).FontSize(12).FontWeight(600).TextColor(p.muted)
			ui.Row(c).Gap(8).Children(func() {
				ui.Text(c, value).Font("monospace").FontSize(13).Selectable().SingleLine().Padding(7, 10).Radius(p.radius - 2).Background(p.surface).Grow(1).MinWidth(0)
				if a.pillButton(c.Key("copy-"+label), "copy", "Copy", false).Clicked() {
					st.services.WriteClipboard(value)
					a.toast("Copied " + strings.ToLower(label))
				}
			})
		})
	}
	nav := func(back bool, next string, ready bool, onNext func()) {
		ui.Row(c).Gap(10).Margin(6, 0, 0).Children(func() {
			if back && a.pillButton(c.Key("back"), "", "Back", false).Disabled(f.busy).Clicked() {
				f.step--
				f.err = ""
			}
			ui.Spacer(c)
			if next != "" && a.pillButton(c.Key("next"), "", next, true).Disabled(!ready).Clicked() && ready {
				f.err = ""
				onNext()
			}
		})
	}
	errBox := func() {
		if f.err == "" {
			return
		}
		ui.Row(c).Gap(8).AlignItems(ui.Start).Padding(10, 12).Radius(p.radius).Background(p.danger.Alpha(0.12)).Children(func() {
			ui.Icon(c, assets.Icon("circle-alert")).Size(15, 15).TextColor(p.danger).Margin(1, 0, 0)
			ui.Text(c, f.err).TextColor(p.text).Grow(1)
		})
	}

	switch f.step {
	case stepNeeds:
		title(0, "Set up Spotify")
		ui.Row(c).Gap(10).AlignItems(ui.Start).Padding(10, 12).Radius(p.radius).Background(p.accent.Alpha(0.10)).Children(func() {
			ui.Icon(c, assets.Icon("info")).Size(16, 16).TextColor(p.accent).Margin(2, 0, 0).Shrink(0)
			ui.Text(c, spotifyBeta).LineHeight(1.45).Grow(1).MinWidth(0)
		})
		para("Spotify lets players like Aurelia in through an app of your own, made on its developer site. It's free, takes about two minutes, and is done once.")
		for _, need := range []struct{ glyph, text string }{
			{"circle-check", "Spotify Premium: Spotify lets apps choose what plays for Premium accounts only."},
			{"monitor-speaker", "Spotify open somewhere when you play: in its app on this computer or a phone, or on a speaker. It makes the sound; Aurelia chooses what plays and shows it."},
		} {
			ui.Row(c).Gap(10).AlignItems(ui.Start).Children(func() {
				ui.Icon(c, assets.Icon(need.glyph)).Size(16, 16).TextColor(p.accent).Margin(2, 0, 0).Shrink(0)
				ui.Text(c, need.text).LineHeight(1.45).Grow(1)
			})
		}
		nav(false, "Start", true, func() { f.step = stepDashboard })
		if spotify.ValidClientID(f.clientID) {
			ui.Row(c).Justify(ui.Center).Children(func() {
				if a.textButton(c, "Set up already? Sign in").Clicked() {
					f.step = stepSignIn
				}
			})
		}
	case stepDashboard:
		title(1, "Open Spotify's developer dashboard")
		para("Log in there with your Spotify account. The first time, Spotify asks you to accept its developer terms and to verify your email address.")
		a.setupShot(c, 1)
		nav(true, "Open the dashboard", true, func() {
			st.services.OpenURL("https://developer.spotify.com/dashboard")
			f.step = stepCreate
		})
		ui.Row(c).Justify(ui.Center).Children(func() {
			if a.textButton(c, "It's open already").Clicked() {
				f.step = stepCreate
			}
		})
	case stepCreate:
		title(2, "Create an app")
		para("Click Create app, and fill it in with these. The redirect URI must be exactly this one: paste it, then click Add.")
		copyRow("App name", "Aurelia")
		copyRow("App description", "My music player")
		copyRow("Redirect URI", spotify.RedirectURI())
		para("Under “Which API/SDKs are you planning to use?”, tick Web API. Agree to the terms, and click Save.")
		a.setupShot(c, 2)
		nav(true, "Next", true, func() { f.step = stepClientID })
	case stepClientID:
		title(3, "Copy the Client ID")
		para("Spotify shows the app's page once it is saved; if not, click the app, then Settings. Copy its Client ID and paste it here. The Client secret is not needed: keep it to yourself.")
		a.setupShot(c, 3)
		var in ui.Element
		ui.Column(c).Gap(6).Children(func() {
			ui.Text(c, "Client ID").FontSize(12).FontWeight(600).TextColor(p.muted)
			ui.Row(c).Gap(8).Children(func() {
				in = ui.TextInput(c.Key("Client ID"), &f.clientID).Placeholder("32 letters and digits").Label("Client ID").Height(36).Font("monospace").Grow(1).MinWidth(0)
				if a.pillButton(c.Key("paste"), "clipboard-paste", "Paste", false).Clicked() {
					f.clientID = strings.TrimSpace(st.services.ReadClipboard())
				}
			})
		})
		id := strings.TrimSpace(f.clientID)
		valid := spotify.ValidClientID(id)
		if id != "" && !valid {
			ui.Text(c, "That is not a client ID yet: it is 32 letters and digits, under Client ID on the app's page.").FontSize(12).TextColor(p.warning)
		}
		next := func() {
			f.clientID = id
			f.step = stepSignIn
		}
		if valid && in.Submitted() {
			next()
		}
		nav(true, "Next", valid, next)
	case stepSignIn:
		title(4, "Sign in")
		para("Aurelia opens Spotify in your browser: check that it is your account, and click Agree. Then come back here.")
		ready := !f.busy
		b := ui.ButtonBase(c).Height(40).Radius(p.radius).Disabled(!ready).Label("Sign in with Spotify")
		switch {
		case !ready:
			b.Background(p.surface)
		case b.Hovered():
			b.Background(p.accentHover)
		default:
			b.Background(p.accent)
		}
		b.Children(func() {
			if f.busy {
				spin := ui.Icon(c, assets.Icon("loader-circle")).Size(16, 16).TextColor(p.muted)
				spin.Rotate(spin.Loop("spin", time.Second, ui.Linear) * 360)
				ui.Text(c, "Waiting for Spotify in your browser…").TextColor(p.muted).FontWeight(600).Margin(0, 0, 0, 8)
				return
			}
			ui.Text(c, "Sign in with Spotify").TextColor(p.onAcc).FontWeight(600)
		})
		if ready && b.Clicked() {
			a.signInSpotify()
		}
		if f.busy {
			para("Spotify showing “INVALID_CLIENT: Invalid redirect URI”? The redirect URI of step 2 was not saved exactly as given: cancel, go back, and check it.")
			ui.Row(c).Justify(ui.Center).Children(func() {
				if a.textButton(c, "Cancel").Clicked() {
					a.cancelSpotifySignIn()
				}
			})
		}
		errBox()
		nav(true, "", false, nil)
		ui.Text(c, "To let others use your app, add their Spotify email addresses under User Management on its page: up to five people.").FontSize(12).TextColor(p.faint).LineHeight(1.4)
	}
	if f.step != stepSignIn {
		errBox()
	}
	ui.Text(c, "Aurelia is not affiliated with Spotify.").FontSize(12).TextColor(p.faint)
}

// setupShot shows the picture of a step of setting up Spotify, where the
// app has one (assets/spotify-setup): none is shown otherwise.
func (a *App) setupShot(c *ui.Context, n int) {
	bmp, w, h := assets.SetupPicture(n)
	if bmp == nil {
		return
	}
	const width = 460
	ui.Image(c.Key(fmt.Sprint("shot-", n)), bmp).Width(width).Height(width*float32(h)/float32(w)).Fit(ui.Contain).Radius(a.pal.radius).Border(1, a.pal.border)
}

// spotifyBeta says what Spotify's beta means, where it is chosen.
const spotifyBeta = "Spotify support is in beta. Aurelia is made for Jellyfin, and Jellyfin is what it recommends. With Spotify, Spotify's own app or a speaker plays the music; Aurelia's sound settings, downloads and Jams don't apply, and some things may not work as they should yet."
