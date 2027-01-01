// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

// What a request can do with accounts. Those of the own account need no right,
// and those of the team need the one for the server.
const (
	// FirstAccount is the only action that needs neither an account nor a session.
	// It needs the code from the terminal.
	FirstAccount = "first_account"

	AccountRead     = "account"
	AccountComplete = "account_complete"
	AccountProfile  = "account_profile"
	AccountPassword = "account_password"
	AccountNotify   = "account_notify"
	SessionEnd      = "session_end"
	SessionsEnd     = "sessions_end"

	TeamRead      = "team"
	TeamResources = "team_resources"
	TeamAdd       = "team_add"
	TeamChange    = "team_change"
	TeamPassword  = "team_password"
	TeamDisable   = "team_disable"
	TeamEnable    = "team_enable"
	TeamFactorOff = "team_factor_off"
	TeamRemove    = "team_remove"
)

// SetupCodeLength is the length of the code for the first account, without dashes.
const SetupCodeLength = 12

// maxAccountBody has room for the IDs of about 250 sites. Somebody with more gets
// All sites.
const maxAccountBody = 11 << 10

// AccountInput is what a form about an account sends, without the password and the
// code of the person who sends it.
type AccountInput struct {
	ID        string   `json:"id,omitempty"`
	SetupCode string   `json:"setupCode,omitempty"`
	Name      string   `json:"name,omitempty"`
	Email     string   `json:"email,omitempty"`
	TimeZone  string   `json:"timezone,omitempty"`
	Role      string   `json:"role,omitempty"`
	AllSites  bool     `json:"allSites,omitempty"`
	Sites     []string `json:"sites,omitempty"`
	Notify    bool     `json:"notify,omitempty"`
	// NewPassword is for the account that the form is about.
	NewPassword []byte `json:"newPassword,omitempty"`
}

// accountForm says which fields a form has. The password and the code are those of
// the person who sends it.
type accountForm struct{ action, fields, optional string }

var accountForms = map[string]accountForm{
	"setup":                       {FirstAccount, "setupCode name email password", ""},
	"account/complete":            {AccountComplete, "name email", ""},
	"account/profile":             {AccountProfile, "name email timezone", "password"},
	"account/password":            {AccountPassword, "password newPassword", ""},
	"account/notifications":       {AccountNotify, "notify", ""},
	"account/sessions/end":        {SessionEnd, "id", ""},
	"account/sessions/end-others": {SessionsEnd, "", ""},
	"team/add":                    {TeamAdd, "name email newPassword role allSites sites password", "timezone code"},
	"team/change":                 {TeamChange, "id name email role allSites sites password", "timezone code"},
	"team/password":               {TeamPassword, "id newPassword password", "code"},
	"team/disable":                {TeamDisable, "id password", "code"},
	"team/enable":                 {TeamEnable, "id password", "code"},
	"team/two-factor-off":         {TeamFactorOff, "id password", "code"},
	"team/remove":                 {TeamRemove, "id password", "code"},
}

// AccountAction says that an action carries a form about an account.
func AccountAction(action string) bool {
	for _, form := range accountForms {
		if form.action == action {
			return true
		}
	}
	return false
}

// AccountAsksCode says that a change of an account needs a code while two-factor
// login is on. Your own email and password need your present password alone.
func AccountAsksCode(action string) bool {
	return AccountAction(action) && action != AccountProfile && action != AccountPassword
}

// ParseAccount reads the form that the HTTP side has checked.
func ParseAccount(body []byte) (in AccountInput, ok bool) {
	return in, json.Unmarshal(body, &in) == nil
}

// parseAccount reads a form about an account. It returns false for another path.
func parseAccount(r *http.Request, q *Request) bool {
	path, _ := strings.CutPrefix(r.URL.Path, "/api/v1/")
	form, ok := accountForms[path]
	if !ok || r.Method != "POST" {
		return false
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxAccountBody+1))
	defer clear(raw)
	if err != nil || r.Header.Get("Content-Type") != "application/json" || len(r.Header.Values("Content-Type")) != 1 || len(r.Header.Values("Idempotency-Key")) != 0 {
		return true
	}
	var in struct {
		AccountInput
		Fresh    string `json:"newPassword"`
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	given := exactFields(raw, maxAccountBody, &in)
	if given == nil {
		return true
	}
	for _, field := range strings.Fields(form.fields) {
		if !given[field] {
			return true
		}
		delete(given, field)
	}
	code := given["code"]
	for _, field := range strings.Fields(form.optional) {
		delete(given, field)
	}
	if len(given) > 0 || code && !SixDigits.MatchString(in.Code) || len(in.Password) > 1024 || len(in.Fresh) > 1024 {
		return true
	}
	in.SetupCode = strings.ToUpper(strings.ReplaceAll(in.SetupCode, "-", ""))
	in.NewPassword = []byte(in.Fresh)
	defer clear(in.NewPassword)
	body, err := json.Marshal(in.AccountInput)
	if err != nil {
		return true
	}
	q.Action, q.Body, q.Password, q.Code = form.action, body, []byte(in.Password), []byte(in.Code)
	return true
}

// OwnAccount is the page with the own settings. Person and Rights come with the
// session.
type OwnAccount struct {
	Notify bool `json:"notify"`
	// EmailReady says that an administrator has set up a service that sends email.
	EmailReady bool         `json:"emailReady"`
	Sites      []string     `json:"sites"`
	Sessions   []OwnSession `json:"sessions"`
}

// OwnSession is one browser that is signed in. ID names it and opens nothing.
type OwnSession struct {
	ID       string `json:"id"`
	Browser  string `json:"browser"`
	Address  string `json:"address"`
	LastUsed string `json:"lastUsedAt"`
	Current  bool   `json:"current"`
}

// Member is one account, as an administrator sees it. Sites are the IDs of
// production sites.
type Member struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Email     string   `json:"email"`
	TimeZone  string   `json:"timezone"`
	Role      string   `json:"role"`
	AllSites  bool     `json:"allSites"`
	Sites     []string `json:"sites"`
	Enabled   bool     `json:"enabled"`
	TwoFactor bool     `json:"twoFactor"`
}
type Team struct {
	Items []Member `json:"items"`
}

// KeptAccess is what still works after somebody has lost the account, because it
// belongs to a site and not to a person.
type KeptAccess struct {
	EnvironmentID string `json:"environmentId"`
	// SiteID is the production site, which a copy belongs to.
	SiteID        string   `json:"siteId"`
	CIKeys        []string `json:"ciKeys"`
	SFTP          []string `json:"sftpAccounts"`
	DatabaseUsers []string `json:"databaseUsers"`
}
type KeptAccessList struct {
	Items []KeptAccess `json:"items"`
}

// PersonRef names somebody who did something. Removed says that the account is gone.
type PersonRef struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Removed bool   `json:"removed,omitempty"`
}

// parseAudit reads "person=…&site=…". Each can be missing.
func parseAudit(raw string, q *Request) {
	view := ""
	if raw != "" {
		person, rest := "", raw
		if value, ok := strings.CutPrefix(rest, "person="); ok {
			person, rest, _ = strings.Cut(value, "&")
		}
		site, ok := strings.CutPrefix(rest, "site=")
		if rest != "" && !ok || len(person) > 36 || len(site) > 36 || strings.ContainsAny(person+site, "/&;=%+") || strings.HasSuffix(raw, "&") {
			return
		}
		view = person + "/" + site
	}
	q.Action, q.View = "audit", view
}

// browserName makes "Firefox on macOS" of what a browser says about itself. The
// order matters, because most of them also claim to be another one.
func browserName(agent string) string {
	find := func(names ...[2]string) string {
		for _, n := range names {
			if strings.Contains(agent, n[0]) {
				return n[1]
			}
		}
		return ""
	}
	browser := find([2]string{"Edg", "Edge"}, [2]string{"OPR/", "Opera"}, [2]string{"Firefox/", "Firefox"}, [2]string{"FxiOS/", "Firefox"},
		[2]string{"CriOS/", "Chrome"}, [2]string{"Chrome/", "Chrome"}, [2]string{"Safari/", "Safari"})
	system := find([2]string{"iPhone", "iPhone"}, [2]string{"iPad", "iPad"}, [2]string{"Android", "Android"}, [2]string{"Windows", "Windows"},
		[2]string{"CrOS", "ChromeOS"}, [2]string{"Mac OS X", "macOS"}, [2]string{"Linux", "Linux"})
	if browser == "" {
		browser = "Another browser"
	}
	if system == "" {
		return browser
	}
	return browser + " on " + system
}
