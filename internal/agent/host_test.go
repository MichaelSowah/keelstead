// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent_test

import (
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/host"
)

// The agent finds these methods while it runs. A renamed one would only show
// as two-factor login that can be neither turned on nor off.
var (
	_ agent.InventoryHost  = host.SiteManager{}
	_ agent.CredentialHost = host.SiteManager{}
)
