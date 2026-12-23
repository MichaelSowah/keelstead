// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"strings"

	"github.com/keelstead/keelstead/internal/backup"
)

// Only these signed actions represent a whole server. In particular,
// registration has no environment and is not a server action.
const serverVerbs = "'host-backup','host-verify','host-push','host-schedule','host-unschedule'"

func serverAction(op string) bool {
	return verbPattern.MatchString(op) && strings.Contains(serverVerbs, "'"+op+"'")
}

func serverBinding(server, inventory string) Binding {
	return Binding{Server: server, Inventory: inventory, Environment: server}
}
func serverLabel(server string) string { return "ks-" + server + ".localhost" }

func (b Binding) validScope(op, domain string, revision int64) bool {
	if !serverAction(op) {
		return b.Environment == "" || b.Environment != b.Server
	}
	return backup.ValidID(b.Server) && backup.ValidID(b.Inventory) && b.Server == b.Environment &&
		domain == serverLabel(b.Server) && revision == 0 && b.Pair == nil && b.Source == nil && b.StageID == ""
}

// Verify on open. Keep Environment intact for
// attribution and only project the ordering scope in the dispatcher.
const serverSQL = `(operation IN (` + serverVerbs + `) AND actor<>'local-root'
 AND json_extract(binding,'$.Environment')=json_extract(binding,'$.Server')
 AND domain='ks-'||json_extract(binding,'$.Server')||'.localhost')`
const wholeSQL = `((operation='backup' AND json_extract(binding,'$.Environment')='') OR ` + serverSQL + `)`
