// SPDX-License-Identifier: AGPL-3.0-only
import { copyFile, mkdir } from 'node:fs/promises'

await mkdir('dist', { recursive: true })
for (const file of ['page.mjs', 'server.mjs']) {
  await copyFile('src/' + file, 'dist/' + file)
}
