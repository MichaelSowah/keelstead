// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/messages"
)

// A message lists this many alerts and counts the others.
const shownAlerts = 100

const alertTime = "2006-01-02 15:04"

// alertMessage puts everything that one person has not heard yet into one text:
// the server, what happened, when, and where to look.
func alertMessage(server string, o agent.Outgoing) messages.Message {
	zone, err := time.LoadLocation(cmp.Or(o.Zone, "UTC"))
	if err != nil {
		zone = time.UTC
	}
	at := func(t time.Time) string { return t.In(zone).Format(alertTime) + " " + zone.String() }
	first, _ := alertSentence(o.Notices[0], at)
	subject := server + ": " + strings.TrimSuffix(first, ".")
	if more := len(o.Notices) - 1; more > 0 {
		subject += fmt.Sprintf(", and %d more", more)
	}
	var b strings.Builder
	if o.Channel == agent.SlackChannel {
		b.WriteString(subject + "\n\n")
	}
	b.WriteString("Server: " + server + "\n")
	for i, n := range o.Notices {
		if i == shownAlerts {
			fmt.Fprintf(&b, "\nAnd %d more. Open the dashboard to see them.\n", len(o.Notices)-i)
			break
		}
		what, where := alertSentence(n, at)
		when := "At " + at(n.At)
		switch n.Phase {
		case "over":
			when = "From " + at(n.Began) + " to " + at(n.At)
		case "still":
			when = "Since " + at(n.Began)
		case "once":
			when = "At " + at(n.Began)
		}
		fmt.Fprintf(&b, "\n%s\n%s\nLook at: %s\n", what, when, where)
	}
	if o.Channel == agent.EmailChannel {
		b.WriteString("\nTo stop these emails, turn off “Email me about problems” in your account.\n")
	}
	return messages.Message{ID: o.ID, To: o.Email, Subject: subject, Text: b.String()}
}

var metricNames = map[string]string{"cpu": "The CPU", "memory": "The memory", "disk": "The disk", "load": "The load average"}

// alertSentence says what happened and where the dashboard shows it. It knows
// every code, so nothing that a program printed can get in.
func alertSentence(n agent.Notice, at func(time.Time) string) (what, where string) {
	over := n.Phase == "over"
	either := func(bad, good string) string {
		if over {
			return good
		}
		return bad
	}
	of := n.Name
	if n.Site == "" && n.Name == "" {
		of = "the whole server"
	}
	limit := strconv.FormatFloat(n.Value, 'f', -1, 64)
	switch n.Event {
	case agent.EventBackup:
		where = cmp.Or(n.Name, "Server") + " → Backups"
		if n.Name == "" {
			where = "Server → Storage & backups"
		}
		what = either("The backup of "+of+" failed.", "The backup of "+of+" works again.")
		if n.Code == "partial" && !over {
			what = "The backup of " + of + " is incomplete."
		}
	case agent.EventOverdue:
		where = "Server → Storage & backups → Schedules"
		what = either("The scheduled backup of "+of+" is overdue.", "There is a new backup of "+of+".")
	case agent.EventCopy:
		where = "Server → Storage & backups"
		what = either("The copy of the backup of "+of+" to the place outside this server failed.", "The copies of the backups of "+of+" arrive outside this server again.")
	case agent.EventSite:
		where = of + " → Logs"
		what = either(of+" is down. It did not answer three times.", of+" is up again.")
	case agent.EventDeployment:
		where = of + " → Deployments"
		what = "A deployment of " + of + " failed."
		if n.Code != agent.Failed {
			what = "A deployment of " + of + " stopped halfway. Check it in Activity."
		}
	case agent.EventCertificate:
		where = "Domains of the site"
		if n.Site == "" {
			where = "Security → Panel access"
		}
		what = either("The certificate of "+of+" ends on "+at(time.Unix(int64(n.Value), 0))+".", "The certificate of "+of+" is renewed.")
		if n.Code == "expired" && !over {
			what = "The certificate of " + of + " has expired."
		}
	case agent.EventService:
		where = "Server → Services"
		what = either(of+" stopped.", of+" runs again.")
		if n.Code == "failed" && !over {
			what = of + " stopped with an error."
		}
	case agent.EventMetric:
		where = "Server → Overview"
		unit, name := "%", metricNames[n.Name]
		if n.Name == "load" {
			unit = ""
		}
		during := " has been at " + limit + unit + " or more for five minutes."
		if n.Name == "disk" {
			name, during = "The disk is filling up. It", " is at "+limit+unit+" or more."
			if over {
				name = "The disk"
			}
		}
		what = either(name+during, name+" is below "+limit+unit+" again.")
	case agent.EventAccount:
		where = "Server → Users"
		who := "The account " + n.Name
		switch n.Code {
		case "account.add", "operator.create":
			what = who + " was added."
		case "account.remove":
			what = who + " was removed."
		case "account.password", "operator.reset":
			what = who + " has a new password."
		case "two_factor.on":
			what = who + " turned on two-factor login."
		case "two_factor.off", "two_factor.remove":
			what = who + " has no two-factor login any more."
		default:
			what = who + " was changed."
		}
	case agent.EventPasswords:
		where = "Server → Activity → Audit trail"
		what = either("Somebody entered many wrong passwords.", "For an hour there were no longer many wrong passwords.")
	}
	if n.Phase == "still" {
		what = "Still not over: " + what
	}
	return what, where
}
