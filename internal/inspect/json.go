// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inspect

import "errors"

// FewValues refuses JSON whose lists have more than max values together. Two
// bytes in a list can become a kilobyte in memory, so a limit of the bytes is
// not enough before somebody else's JSON is decoded. It does not check the
// syntax: that is the first thing json.Unmarshal does, before it makes anything.
func FewValues(data []byte, max int) error {
	var lists []bool // For each open list or object, if it is a list.
	text := false
	for i := 0; i < len(data); i++ {
		c := data[i]
		switch {
		case text && c == '\\':
			i++
		case c == '"':
			text = !text
		case text:
		case c == '[' || c == '{':
			lists = append(lists, c == '[')
			if c == '[' {
				max--
			}
		case (c == ']' || c == '}') && len(lists) > 0:
			lists = lists[:len(lists)-1]
		case c == ',' && len(lists) > 0 && lists[len(lists)-1]:
			max--
		}
		if max < 0 {
			return errors.New("a list has too many entries")
		}
	}
	return nil
}
