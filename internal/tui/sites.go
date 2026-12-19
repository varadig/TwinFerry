package tui

import (
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/varadig/TwinFerry/internal/config"
)

func siteLine(s config.Site) string {
	name := s.Name
	if s.Group != "" {
		name = s.Group + "/" + name
	}
	return fmt.Sprintf("%-20s %s@%s", name, s.User, net.JoinHostPort(s.Host, strconv.Itoa(s.Port)))
}

// locationDialog picks what a pane shows: this machine, a saved site or an address.
func (u *UI) locationDialog(i int) {
	p := u.panes[i]
	sites := slices.Clone(u.opts.Sites)
	items := []string{"Local"}
	for _, s := range sites {
		items = append(items, siteLine(s))
	}
	list := &listBox{rows: min(8, max(3, len(items))), items: items}
	address := input("", "")
	title := []string{"Left", "Right"}[i] + " panel"
	d := &dialog{title: title, width: 64,
		items: []widget{list, text("Or an address, sftp://user@host[:port]/path :"), address}}

	connect := func() {
		u.active = i
		if typed := strings.TrimSpace(address.String()); typed != "" {
			if !strings.Contains(typed, "://") {
				typed = config.URLScheme + typed
			}
			site, dir, err := config.ParseURL(typed, u.opts.Sites)
			if err != nil {
				u.showError("Invalid address", err)
				return
			}
			u.openSite(p, site, dir)
			return
		}
		if list.sel == 0 {
			if p.sess.remote() {
				u.load(p, u.local, u.homeDir(), "")
			}
			return
		}
		u.openSite(p, sites[list.sel-1], "")
	}
	list.enter = func() { u.closeDialog(d); connect() }
	d.buttons = []dialogButton{
		{label: "C~o~nnect", action: connect},
		{label: "~S~ites", action: u.siteManager},
		{label: "~C~ancel"},
	}
	u.push(d)
}

func (u *UI) saveSites(sites []config.Site) error {
	if err := u.opts.Store.SaveSites(sites); err != nil {
		return err
	}
	u.opts.Sites = sites
	return nil
}

func (u *UI) siteManager() {
	list := &listBox{rows: 10}
	d := &dialog{title: "Site manager", width: 70, items: []widget{list}}
	d.refresh = func() {
		list.items = list.items[:0]
		for _, s := range u.opts.Sites {
			list.items = append(list.items, siteLine(s))
		}
		list.clamp()
	}
	selected := func() (config.Site, bool) {
		if list.sel < 0 || list.sel >= len(u.opts.Sites) {
			return config.Site{}, false
		}
		return u.opts.Sites[list.sel], true
	}
	connect := func() {
		if s, ok := selected(); ok {
			u.closeDialog(d)
			u.openSite(u.pane(), s, "")
		}
	}
	list.enter = connect
	d.buttons = []dialogButton{
		{label: "C~o~nnect", keep: true, action: connect},
		{label: "~N~ew", keep: true, action: func() {
			u.siteEditor(config.Site{ID: config.NewSiteID(), Port: config.DefaultSSHPort,
				Auth: []config.AuthMethod{config.AuthAgent, config.AuthKey, config.AuthPassword}})
		}},
		{label: "~E~dit", keep: true, action: func() {
			if s, ok := selected(); ok {
				u.siteEditor(s)
			}
		}},
		{label: "~D~elete", keep: true, action: func() {
			if s, ok := selected(); ok {
				u.deleteSite(s)
			}
		}},
		{label: "~C~lose"},
	}
	u.push(d)
}

func (u *UI) deleteSite(s config.Site) {
	u.pushFocused(&dialog{title: "Delete site", width: 50, error: true, def: 1,
		items: []widget{text("Delete the site " + fitName(s.Name, 30, u.ellipsis()) + "?")},
		buttons: []dialogButton{
			{label: "~D~elete", action: func() {
				rest := slices.DeleteFunc(slices.Clone(u.opts.Sites), func(o config.Site) bool { return o.ID == s.ID })
				if err := u.saveSites(rest); err != nil {
					u.showError("Cannot save sites", err)
					return
				}
				// Removing the secret may reach the OS keychain, which can block.
				secrets := u.opts.Store.Secrets()
				u.keychain.Go(func() {
					if err := secrets.Delete(s.ID); err != nil {
						u.opts.Log.Warn("delete secret", "site", s.ID, "error", err)
					}
				})
			}},
			{label: "~C~ancel"},
		}}, 1)
}

var authNames = []struct {
	method config.AuthMethod
	label  string
}{
	{config.AuthAgent, "agent"}, {config.AuthKey, "key"},
	{config.AuthPassword, "password"}, {config.AuthKeyboardInteractive, "kbd"},
}

func (u *UI) siteEditor(s config.Site) {
	field := func(label, value string) *inputField {
		f := input(label, value)
		f.labelW = 16
		return f
	}
	name := field("Name", s.Name)
	group := field("Group/folder", s.Group)
	host := field("Host", s.Host)
	port := field("Port", strconv.Itoa(s.Port))
	user := field("User", s.User)
	auth := checks("Auth", []string{"agent", "key", "password", "kbd"})
	for i, a := range authNames {
		auth.on[i] = slices.Contains(s.Auth, a.method)
	}
	key := field("Key file", s.KeyPath)
	dir := field("Initial dir", s.InitialDir)
	peers := field("Address for peers", s.AddressFromPeers)
	password := field("Password", "")
	password.masked = true
	remember := check("Remember password (OS keychain)", s.RememberPassword)
	ephemeral := check("Allow temporary key for Direct mode", s.AllowEphemeralKey)

	d := &dialog{title: "Site", width: 66,
		items: []widget{name, group, host, port, user, auth, key, dir, peers, password, remember, ephemeral}}
	save := func() {
		site := s
		site.Name, site.Group = strings.TrimSpace(name.String()), strings.TrimSpace(group.String())
		site.Host, site.User = strings.TrimSpace(host.String()), strings.TrimSpace(user.String())
		site.KeyPath, site.InitialDir = strings.TrimSpace(key.String()), dir.String()
		site.AddressFromPeers = strings.TrimSpace(peers.String())
		site.RememberPassword, site.AllowEphemeralKey = remember.on[0], ephemeral.on[0]
		if site.Name == "" {
			site.Name = site.Host
		}
		n, err := strconv.Atoi(strings.TrimSpace(port.String()))
		if err != nil {
			u.showError("Cannot save the site", errors.New("the port must be a number"))
			return
		}
		site.Port = n
		// Keeps the configured order and appends what was switched on.
		var chosen []config.AuthMethod
		on := map[config.AuthMethod]bool{}
		for i, a := range authNames {
			on[a.method] = auth.on[i]
		}
		for _, m := range s.Auth {
			if on[m] {
				chosen = append(chosen, m)
				on[m] = false
			}
		}
		for _, a := range authNames {
			if on[a.method] {
				chosen = append(chosen, a.method)
			}
		}
		site.Auth = chosen

		sites := slices.Clone(u.opts.Sites)
		if i := slices.IndexFunc(sites, func(o config.Site) bool { return o.ID == site.ID }); i >= 0 {
			sites[i] = site
		} else {
			sites = append(sites, site)
		}
		if err := u.saveSites(sites); err != nil {
			u.showError("Cannot save the site", err)
			return
		}
		u.closeDialog(d)
		u.storeSecret(site, password.String(), s.RememberPassword)
	}
	d.buttons = []dialogButton{{label: "~S~ave", keep: true, action: save}, {label: "~C~ancel"}}
	u.push(d)
}

func (u *UI) storeSecret(site config.Site, secret string, remembered bool) {
	forget := remembered && !site.RememberPassword
	if !forget && (!site.RememberPassword || secret == "") {
		return
	}
	secrets := u.opts.Store.Secrets()
	u.keychain.Go(func() {
		var err error
		if forget {
			err = secrets.Delete(site.ID)
		} else {
			err = secrets.Set(site.ID, secret)
		}
		if err != nil {
			u.post(func() { u.showError("Password not stored", err) })
		}
	})
}
