// SPDX-License-Identifier: AGPL-3.0-only
package engine

import (
	"errors"
	"syscall"
	"testing"
)

func TestContainerErrorNamesFullDisk(t *testing.T) {
	err := containerError(errors.New("Error response from daemon: mkdir /var/lib/docker/overlay2/x: no space left on device"), "cannot create candidate container")
	if !errors.Is(err, syscall.ENOSPC) {
		t.Fatal(err)
	}
	if err = containerError(errors.New("secret detail"), "cannot start candidate"); errors.Is(err, syscall.ENOSPC) || err.Error() != "cannot start candidate" {
		t.Fatal(err)
	}
}
