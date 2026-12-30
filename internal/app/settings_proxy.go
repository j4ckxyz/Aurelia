package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"aurelia/assets"
	"aurelia/internal/jellyfin"
	"aurelia/internal/network"
)

// proxyRisk says what the proxy could read of a server's traffic, "" when
// nothing: for a server without https.
func proxyRisk(server string) string {
	s := strings.ToLower(strings.TrimSpace(server))
	if strings.HasPrefix(s, "http://") {
		return "This server's address is http://, not https://: the proxy can read everything sent through it, your password included."
	}
	return ""
}

// connection is the part of Settings about reaching the server.
type connection struct {
	proxy   string // the field
	err     string // why the field's proxy is none
	testing bool
	status  string // what the last test found
	reached bool
}

// applyProxy makes the proxy of the field the app's, and tries it.
func (a *App) applyProxy() {
	cn := &a.connection
	cn.err, cn.status = "", ""
	if err := network.SetProxy(cn.proxy); err != nil {
		cn.err = err.Error()
		return
	}
	cn.proxy = strings.TrimSpace(cn.proxy)
	a.settings.Proxy, a.login.proxy = cn.proxy, cn.proxy
	a.login.proxyShown = cn.proxy != ""
	a.saveSettings()
	a.testConnection()
}

// testConnection asks the server who it is, the way the app now reaches
// it, and tells how that went.
func (a *App) testConnection() {
	cn := &a.connection
	sess := a.primary()
	if cn.testing || sess == nil {
		return
	}
	cn.testing, cn.status = true, ""
	server := sess.Server
	how := "directly"
	if network.Proxied(server) {
		how = "through the proxy"
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		start := time.Now()
		info, err := jellyfin.Probe(ctx, server)
		took := time.Since(start)
		a.update(func() {
			cn.testing = false
			if err != nil {
				cn.reached, cn.status = false, network.Friendly(err)
				return
			}
			cn.reached = true
			cn.status = fmt.Sprintf("Reached %s %s in %d ms.", info.ServerName, how, took.Milliseconds())
			if a.offline || a.syncErr != "" {
				a.sync() // it answers again
			}
		})
	}()
}

// connectionCard is the part of Settings about reaching the server.
func (a *App) connectionCard(c *ui.Context) {
	p := a.pal
	cn := &a.connection
	if cn.testing {
		c.After(200 * time.Millisecond)
	}
	a.card(c, func() {
		a.setting(c, "Proxy", "Reach your server through an HTTP or SOCKS5 proxy, for networks that block it. Empty is none.", func() {
			in := ui.TextInput(c.Key("proxy"), &cn.proxy).Width(250).Placeholder("socks5://host:1080").Label("Proxy")
			changed := strings.TrimSpace(cn.proxy) != a.settings.Proxy
			label := "Test"
			if changed {
				label = "Apply"
			}
			if (a.pillButton(c, "", label, changed).Disabled(cn.testing).Clicked() || in.Submitted()) && !cn.testing {
				a.applyProxy()
			}
		})
		note := func(glyph string, color ui.Color, text string) {
			ui.Row(c).Gap(10).AlignItems(ui.Start).Padding(10, 16).Children(func() {
				ui.Icon(c, assets.Icon(glyph)).Size(15, 15).TextColor(color).Margin(1, 0, 0)
				ui.Text(c, text).FontSize(12).TextColor(p.muted).Grow(1)
			})
		}
		switch {
		case cn.err != "":
			note("circle-alert", p.danger, cn.err)
		case cn.testing:
			note("loader-circle", p.muted, "Asking the server…")
		case cn.status != "" && cn.reached:
			note("circle-check", p.success, cn.status)
		case cn.status != "":
			note("circle-alert", p.warning, cn.status)
		}
		if s := a.primary(); s != nil && a.settings.Proxy != "" {
			if risk := proxyRisk(s.Server); risk != "" {
				note("circle-alert", p.warning, risk)
			} else {
				note("shield-check", p.muted, "Your server's address is https://, so the proxy cannot read what passes: it learns only which server you use.")
			}
		}
	})
}
