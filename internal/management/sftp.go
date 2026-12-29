// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"
	"slices"
)

// The queued changes of SFTP accounts. All of them let somebody in, so all ask
// for the password.
const (
	AddSFTP    = "sftp-add"
	ChangeSFTP = "sftp-key"
	StartSFTP  = "sftp-on"
)

// The changes that the agent makes at once. They take a right away, or give
// none, so a deployment does not delay them.
const (
	EditSFTP   = "sftp_edit"
	StopSFTP   = "sftp_off"
	RemoveSFTP = "sftp_remove"
)

// SFTPRead reads the accounts of a site.
const SFTPRead = "sftp"

var sftpPaths = map[string]string{"sftp/edit": EditSFTP, "sftp/off": StopSFTP, "sftp/remove": RemoveSFTP}

// SFTPAction reports a queued change.
func SFTPAction(op string) bool { return op == AddSFTP || op == ChangeSFTP || op == StartSFTP }

// DirectSFTPAction reports one that the agent makes at once.
func DirectSFTPAction(action string) bool {
	return slices.Contains([]string{EditSFTP, StopSFTP, RemoveSFTP}, action)
}

// The fields that a refusal can name.
const (
	FieldUsername = "username"
	FieldLabel    = "label"
	FieldHome     = "home"
	FieldKey      = "publicKey"
)

// SFTPInput are the values of an account. PublicKey is only in a request that
// asks for the password.
type SFTPInput struct {
	Username  string `json:"username"`
	Label     string `json:"label,omitempty"`
	Home      string `json:"home,omitempty"`
	PublicKey string `json:"publicKey,omitempty"`
}

// parseSFTP reads the values that a change needs, and no others. The host checks
// them, so that it can name the wrong field.
func parseSFTP(action string, raw []byte) (in SFTPInput, ok bool) {
	want := []string{"username"}
	switch action {
	case AddSFTP, ChangeSFTP:
		want = append(want, "label", "home", "publicKey")
	case EditSFTP:
		want = append(want, "label", "home")
	}
	f := exactObject(raw, &in)
	ok = f != nil && len(f) == len(want) && !slices.ContainsFunc(want, func(n string) bool { return !f[n] })
	return in, ok && len(in.Username) <= 256 && len(in.Label) <= 256 && len(in.Home) <= 1024 && len(in.PublicKey) <= 8192
}

// ParseSFTP reads the body of a direct change.
func ParseSFTP(action string, raw []byte) (SFTPInput, bool) { return parseSFTP(action, raw) }

// selectedSFTP reads the object sftp of a queued change.
func selectedSFTP(op string, raw []byte) (*SFTPInput, bool) {
	var body struct {
		SFTP json.RawMessage `json:"sftp"`
	}
	if json.Unmarshal(raw, &body) != nil {
		return nil, false
	}
	in, ok := parseSFTP(op, body.SFTP)
	return &in, ok
}

// SFTPRefusals are the refusals of a change of accounts, besides upgrade_needed,
// stale_plan and invalid with a field.
var SFTPRefusals = []string{"username_taken", "too_many_accounts", "account_missing", "no_folder", "sftp_missing", "sftp_port_taken", "sftp_failed"}

// SFTPAccess is the panel SSH & SFTP of a site. Problem says why the service
// does not work for any account: sftp_missing, sftp_port_taken or sftp_failed.
// First is true while this server has no account at all, so the first one opens
// the port. LeftOut names accounts that a restored copy did not get.
type SFTPAccess struct {
	Host        string        `json:"host"`
	Port        int           `json:"port"`
	Fingerprint string        `json:"fingerprint"`
	Suggested   string        `json:"suggested"`
	First       bool          `json:"first"`
	Homes       []string      `json:"homes"`
	Rows        []SFTPAccount `json:"rows"`
	LeftOut     []string      `json:"leftOut,omitempty"`
	Problem     string        `json:"problem,omitempty"`
	// UpgradeCommand is there while the inventory is too old for accounts.
	UpgradeCommand string `json:"upgradeCommand,omitempty"`
}

// SFTPAccount is one row. LastUsed is empty until the first login. Problem says
// why this account does not work although it is on.
type SFTPAccount struct {
	Username    string `json:"username"`
	Label       string `json:"label"`
	Fingerprint string `json:"fingerprint"`
	Home        string `json:"home"`
	LastUsed    string `json:"lastUsed"`
	On          bool   `json:"on"`
	Problem     string `json:"problem,omitempty"`
}

// SFTPReview is the part of a review about an account. Before is the key that
// ends now. Opens says that this opens port 2222 on the server.
type SFTPReview struct {
	Username    string `json:"username"`
	Label       string `json:"label"`
	Home        string `json:"home"`
	Fingerprint string `json:"fingerprint"`
	Before      string `json:"before,omitempty"`
	Opens       bool   `json:"opens,omitempty"`
}
