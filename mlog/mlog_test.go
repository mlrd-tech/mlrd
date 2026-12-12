// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package mlog

import (
	"testing"
)

func TestSubsysNames(t *testing.T) {
	for i := range subsysCount {
		if i == 0 { // NONE
			continue
		}
		name := Subsys(i).String()
		if name == "" {
			t.Errorf("subsystem %s (%d) has no name", name, i)
		}
		n := Number(name)
		if n == 0 {
			t.Errorf("subsystem %s (%d) has no number in map", name, i)
		}
	}
}
