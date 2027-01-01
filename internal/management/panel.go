// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

const (
	// VisitorHeader carries the address that connected to the public address of
	// the dashboard. Caddy sets it and replaces what a visitor sends.
	VisitorHeader = "X-Keelstead-Address"
	// PanelHeader marks every answer that the agent had a part in there.
	PanelHeader = "X-Keelstead-Panel"
)

// The steps of turning the public address on, as the page names them.
const (
	PanelPoints      = "points"
	PanelCertificate = "certificate"
	PanelAnswers     = "answers"
)

// Panel is the page Panel access. It never has the password or its hash.
type Panel struct {
	On     bool   `json:"on"`
	Domain string `json:"domain"`
	// ExpiresAt is the end of the certificate that Caddy shows now.
	ExpiresAt string `json:"expiresAt,omitempty"`
	// Previews says whether *.domain leads here too.
	Previews bool     `json:"previews"`
	Basic    bool     `json:"basic"`
	User     string   `json:"user"`
	Networks []string `json:"networks"`
	// MyAddress is from where this visitor comes. The tunnel does not say it.
	MyAddress string `json:"myAddress,omitempty"`
	// ShutOut says that the saved networks leave out MyAddress.
	ShutOut     bool `json:"shutOut,omitempty"`
	IdleMinutes int  `json:"idleMinutes"`
	// Work is the change that runs, or the last one of this session.
	Work           *PanelWork `json:"work,omitempty"`
	UpgradeCommand string     `json:"upgradeCommand,omitempty"`
}

// PanelWork is turning the address on or off. Problem is empty while it runs and
// after it worked.
type PanelWork struct {
	On      bool   `json:"on"`
	Domain  string `json:"domain"`
	Running bool   `json:"running"`
	Step    string `json:"step,omitempty"`
	Problem string `json:"problem,omitempty"`
}

// PanelGuard is what the agent needs to judge a visitor. Hash is empty without
// basic authentication.
type PanelGuard struct {
	Domain, User string
	Hash         []byte
	Networks     []string
	Cloudflare   []string
}
