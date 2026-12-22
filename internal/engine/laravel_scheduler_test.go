// SPDX-License-Identifier: AGPL-3.0-only
package engine

import (
	"testing"

	"github.com/moby/moby/client"

	"github.com/keelstead/keelstead/internal/site"
)

func TestLaravelSchedulerInit(t *testing.T) {
	for _, tc := range []struct {
		role string
		argv []string
		init bool
	}{
		{"scheduler", []string{"php", "artisan", "schedule:work"}, true},
		{"worker", []string{"php", "artisan", "schedule:work"}, false},
		{"worker", []string{"php", "artisan", "queue:work"}, false},
		{"scheduler", []string{"php", "artisan", "schedule:work", "--whisper"}, false},
		{"scheduler", []string{"/app/bin/scheduler"}, false},
	} {
		p := site.Process{Role: tc.role, Args: tc.argv}
		opts := processOptions(site.Site{}, p, site.Environment{}, "bridge")
		init := opts.HostConfig.Init
		if (init != nil) != tc.init || init != nil && !*init {
			t.Fatal(tc)
		}
	}
}
func TestSchedulerTree(t *testing.T) {
	init, php := []string{"41", "3"}, []string{"42", "41"}
	for _, tc := range []struct {
		rows  [][]string
		child int
		bad   bool
	}{
		{[][]string{php, init}, 42, false},
		{[][]string{init, php, {"43", "42"}}, 0, false},
		{[][]string{init, {"47", "41"}, php}, 0, false},
		{[][]string{init, {"x", "41"}}, 0, true},
		{[][]string{init, {"42", "99"}}, 0, true},
		{[][]string{init}, 0, true},
		{[][]string{php, {"47", "41"}}, 0, true},
	} {
		child, e := schedulerChild(client.ContainerTopResult{Titles: []string{"PID", "PPID"}, Processes: tc.rows}, 41)
		if (e != nil) != tc.bad || child != tc.child {
			t.Fatal(tc, child, e)
		}
	}
}
