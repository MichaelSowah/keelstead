// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"fmt"
	"strings"
	"testing"
)

func TestCatalogueSelection(t *testing.T) {
	for _, q := range []string{"five,b,c,d,e", ",", "one,", ",a", "a,b c", "-a", "b-", "A", "a;", "a=b", "a,,b", strings.Repeat("x", 33)} {
		if ResolveDefinition("worker", "laravel-queue-v1", "imports", q) != nil {
			t.Fatal(q)
		}
	}
	for _, id := range []string{"laravel-queue-v1", "app-worker-v1", "app-scheduler-v1", "laravel-scheduler-v1", "unknown"} {
		body := fmt.Sprintf(`{"definitionId":%q,"group":"abc","replicas":1,"drainSeconds":30,"queues":""}`, id)
		if _, ok := ParseDeployment("worker-enable_preview", []byte(body)); ok != (id == "laravel-queue-v1") {
			t.Fatal(body)
		}
	}
}
