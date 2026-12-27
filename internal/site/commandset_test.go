// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"reflect"
	"strings"
	"testing"
)

func TestCommandSetOrder(t *testing.T) {
	set := CommandSet{Migration: &Command{"php glueful migrate:run --force", 15}, Commands: []Command{{"php glueful cache:clear", 5}, {`sh -c 'a | b'`, 30}}}
	list, err := set.List()
	if err != nil || len(list) != 3 {
		t.Fatal(list, err)
	}
	for i, want := range [][]string{{"php", "glueful", "migrate:run", "--force"}, {"php", "glueful", "cache:clear"}, {"sh", "-c", "a | b"}} {
		if list[i].Number != i || !reflect.DeepEqual(list[i].Words, want) {
			t.Error(list[i])
		}
	}
	// Without a migration the first deploy command keeps its number.
	set.Migration = nil
	if list, _ = set.List(); list[0].Number != 1 {
		t.Fatal(list)
	}
}

func TestCommandSetLimits(t *testing.T) {
	many := make([]Command, MaxDeployCommands+1)
	for i := range many {
		many[i] = Command{"true", 5}
	}
	if (CommandSet{Commands: many[1:]}).Valid() != nil || !(CommandSet{}).Empty() || (CommandSet{}).Valid() != nil {
		t.Fatal("a full or an empty set was refused")
	}
	for name, set := range map[string]CommandSet{
		"too many":        {Commands: many},
		"no time":         {Commands: []Command{{"true", 0}}},
		"long command":    {Commands: []Command{{"true", 31}}},
		"long migration":  {Migration: &Command{"true", 61}},
		"empty line":      {Migration: &Command{"", 15}},
		"open quote":      {Commands: []Command{{"echo 'a", 5}}},
		"second line":     {Commands: []Command{{"echo a\necho b", 5}}},
		"too much text":   {Commands: []Command{{strings.Repeat("a", MaxCommand+1), 5}}},
		"second is wrong": {Commands: []Command{{"true", 5}, {" ", 5}}},
	} {
		if set.Valid() == nil {
			t.Error(name)
		}
	}
}
