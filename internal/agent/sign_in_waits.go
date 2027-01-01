// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

// waitTable holds who has to wait at the public address after wrong passwords: a
// network, a browser, or an account as strangers try it. The keys are digests.
const waitTable = `CREATE TABLE sign_in_waits(
 key BLOB PRIMARY KEY CHECK(length(key)=32), failures INTEGER NOT NULL,
 last INTEGER NOT NULL, retry INTEGER NOT NULL
) STRICT`
