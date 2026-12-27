// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"time"

	"github.com/keelstead/keelstead/internal/database"
)

func timed(ctx context.Context, operation string, limit time.Duration, run func(context.Context) error) error {
	return database.Timed(ctx, "PostgreSQL", operation, limit, run)
}
