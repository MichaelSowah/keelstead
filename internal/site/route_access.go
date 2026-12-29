// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"
)

const (
	MaxAccessRules = 100
	MaxExceptions  = 50
	MaxOpenPaths   = 50
	// MaxVisitors is how many names for basic authentication a site has.
	MaxVisitors = 10
)

var visitorName = regexp.MustCompile(`^[A-Za-z0-9._@-]{1,64}$`)

// ValidVisitor reports whether a name can be one for basic authentication.
func ValidVisitor(name string) bool { return visitorName.MatchString(name) }

// AccessRule allows or refuses one address, network or bot. Type is "address",
// "network" or "bot", and Action is "allow" or "deny". The match of a bot is a
// part of the name that it sends, in any letters.
type AccessRule struct {
	Type   string `json:"type"`
	Match  string `json:"match"`
	Action string `json:"action"`
}

// Login asks visitors for a name and a password. Who may enter is not part of
// the settings, so an earlier version cannot bring back a name or a password.
// OpenPaths need none. One that ends in / stands for everything below it.
type Login struct {
	OpenPaths []string `json:"open_paths,omitempty"`
}

// ErrorLog keeps the requests that Caddy could not answer.
type ErrorLog struct {
	Days int `json:"days"`
}

// AssetCache says how long a browser keeps images, styles, scripts and fonts:
// an hour, day, week, month or year. Except has paths like OpenPaths.
type AssetCache struct {
	Lifetime string   `json:"lifetime"`
	Except   []string `json:"except,omitempty"`
}

// ClearCommand empties the cache of the application itself. Somebody approved its
// text with the password. After a restore of the site nobody has.
type ClearCommand struct {
	Command
	Approved bool `json:"approved,omitempty"`
}

// Current returns the settings in the oldest format that can hold them. So the
// same settings have one form, and those of v0.4.6 stay readable for it.
func (r Routing) Current() Routing {
	if r.Format < 1 || r.Format > RoutingFormat {
		return r // Refused by Validate.
	}
	r.Format = 1
	if len(r.Added()) > 0 {
		r.Format = 2
	}
	return r
}

// connected are the settings of format 2 that reach the Caddyfile. The part that
// writes a setting there adds its name.
var connected = map[string]bool{"accessRules": true, "ipExceptions": true, "cloudflareOnly": true, "botFilter": true, "basicAuth": true, "errors": true, "assetCache": true, "cache": true, "clearCommand": true}

// Unconnected names the settings in use that nothing puts into the Caddyfile
// yet. Whoever applies or writes settings must refuse them, or somebody would
// believe that their site is protected.
func (r Routing) Unconnected() []string {
	return slices.DeleteFunc(r.Added(), func(name string) bool { return connected[name] })
}

// Added names the settings in use that came with format 2, as the dashboard
// calls them.
func (r Routing) Added() (out []string) {
	for _, s := range []struct {
		name string
		used bool
	}{
		{"accessRules", len(r.Access) > 0}, {"ipExceptions", len(r.Exceptions) > 0}, {"cloudflareOnly", r.CloudflareOnly}, {"botFilter", r.BotFilter},
		{"basicAuth", r.Login != nil}, {"errors", r.Errors != nil}, {"assetCache", r.Assets != nil}, {"cache", r.CachePolicy != ""}, {"clearCommand", r.Clear != nil},
	} {
		if s.used {
			out = append(out, s.name)
		}
	}
	return out
}

var botMatch = regexp.MustCompile(`^[a-zA-Z0-9._/+-][a-zA-Z0-9 ._/+-]{1,62}[a-zA-Z0-9._/+-]$`)

// validateNew checks the settings of format 2.
func (r Routing) validateNew() error {
	if len(r.Added()) == 0 {
		return nil
	}
	if r.Format < 2 {
		return errors.New("these routing settings need another version of Keelstead")
	}
	if len(r.Access) > MaxAccessRules || len(r.Exceptions) > MaxExceptions {
		return fmt.Errorf("a site has at most %d IP and bot rules and %d exceptions", MaxAccessRules, MaxExceptions)
	}
	seen := map[string]bool{}
	for _, x := range r.Access {
		key, err := x.key()
		if err != nil {
			return err
		}
		if seen[key] {
			return errors.New("two rules are for the same address, network or bot")
		}
		seen[key] = true
	}
	clear(seen)
	for _, text := range r.Exceptions {
		network, ok := ParseNetwork(text)
		if !ok || NetworkText(network) != text && network.String() != text {
			return errors.New("an exception is an address or a network")
		}
		if seen[network.String()] {
			return errors.New("an exception is there twice")
		}
		seen[network.String()] = true
	}
	if r.Login != nil {
		if r.HTTP {
			return errors.New("basic authentication needs HTTPS for every visitor")
		}
		if err := checkOpenPaths(r.Login.OpenPaths); err != nil {
			return err
		}
	}
	if r.Errors != nil && (r.Errors.Days < 1 || r.Errors.Days > 365) {
		return errors.New("choose 1 to 365 days for the error log")
	}
	if a := r.Assets; a != nil {
		if !slices.Contains([]string{"hour", "day", "week", "month", "year"}, a.Lifetime) {
			return errors.New("choose a supported lifetime for the cache")
		}
		if err := checkOpenPaths(a.Except); err != nil {
			return err
		}
	}
	if !slices.Contains([]string{"", "no-store", "revalidate", "private"}, r.CachePolicy) {
		return errors.New("choose a supported cache policy")
	}
	if r.Clear != nil {
		return (CommandSet{Commands: []Command{r.Clear.Command}}).Valid()
	}
	return nil
}

// key is equal for two rules about the same visitors.
func (x AccessRule) key() (string, error) {
	if x.Action != "allow" && x.Action != "deny" {
		return "", errors.New("choose allow or deny for the rule")
	}
	if x.Type == "bot" {
		if !botMatch.MatchString(x.Match) {
			return "", errors.New("use a part of the name of a bot, from 3 to 64 plain characters")
		}
		return "bot " + strings.ToLower(x.Match), nil
	}
	network, ok := ParseNetwork(x.Match)
	if ok && (x.Type == "address" && network.IsSingleIP() && NetworkText(network) == x.Match || x.Type == "network" && network.String() == x.Match) {
		return network.String(), nil
	}
	return "", errors.New("use an IP address such as 203.0.113.7 or a network such as 203.0.113.0/24")
}

// ParseNetwork reads an address or a network, IPv4 or IPv6. A network must
// start at its first address, or a wrong length would go unseen.
func ParseNetwork(text string) (netip.Prefix, bool) {
	network, err := netip.ParsePrefix(text)
	if err != nil {
		address, err := netip.ParseAddr(text)
		if err != nil || address.Zone() != "" {
			return network, false
		}
		network = netip.PrefixFrom(address, address.BitLen())
	}
	return network, !network.Addr().Is4In6() && network.Masked() == network
}

// NetworkText writes a network of one address without its length.
func NetworkText(network netip.Prefix) string {
	if network.IsSingleIP() {
		return network.Addr().String()
	}
	return network.String()
}

func checkOpenPaths(list []string) error {
	if len(list) > MaxOpenPaths {
		return fmt.Errorf("use at most %d paths", MaxOpenPaths)
	}
	seen := map[string]bool{}
	for _, path := range list {
		lower := strings.ToLower(path) // As Caddy compares them.
		if !harmlessPath(path) || path == "/" || seen[lower] {
			return errors.New("use each path once, such as /webhooks/ or /ping, not the whole site")
		}
		seen[lower] = true
	}
	return nil
}
