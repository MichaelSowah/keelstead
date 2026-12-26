// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only
// The download of a prepared database copy. It comes in parts, one at a time.
import { Failure } from './api.ts'

export const partSize = 1 << 20
export interface Part { data: Blob; total: number }

// One part with its own time limit, which is longer than for other requests.
export async function readPart(job: string, number: number, proof: string, signal: AbortSignal): Promise<Part> {
  const response = await fetch('/api/v1/jobs/' + job + '/export/parts/' + number, {
    mode: 'same-origin', credentials: 'same-origin', redirect: 'error', cache: 'no-store', referrerPolicy: 'origin',
    signal: AbortSignal.any([signal, AbortSignal.timeout(55000)]), method: 'POST',
    headers: { 'X-CSRF-Token': proof, 'Content-Type': 'application/json' }, body: '{}'
  })
  if (!response.ok) {
    const answer = await response.json().catch(() => null)
    throw new Failure(response.status, answer?.code)
  }
  const total = Number(response.headers.get('X-Keelstead-Size'))
  const data = await response.blob()
  if (response.headers.get('Content-Type') !== 'application/octet-stream' || !Number.isSafeInteger(total) || total <= 0 ||
    data.size !== Math.min(partSize, total - number * partSize)) throw new Failure()
  return { data, total }
}

// So often a part is asked for again: for two minutes at least, because a new
// copy can take far longer than a short break of the connection.
const attempts = 26

// Collects the whole file. A part that did not arrive is asked for again. The
// parts are kept as Blobs, which a browser may move out of its memory.
export async function collect(read: (number: number, signal: AbortSignal) => Promise<Part>, signal: AbortSignal,
  progress: (received: number, total: number) => void, wait: (ms: number) => Promise<unknown>): Promise<Blob> {
  const parts: Blob[] = []
  let total = 0
  let received = 0
  let misses = 0
  while (!total || received < total) {
    signal.throwIfAborted()
    let part
    try {
      part = await read(parts.length, signal)
    } catch (e: any) {
      signal.throwIfAborted()
      if (e?.status >= 400 && e.status < 500 && e.status !== 429 || ++misses > attempts) throw e
      await wait(Math.min(1000 * misses, 5000))
      continue
    }
    if (total && part.total !== total) throw new Failure()
    misses = 0
    total = part.total
    parts.push(part.data)
    received += part.data.size
    progress(received, total)
  }
  return new Blob(parts, { type: 'application/gzip' })
}

export function save(file: Blob, name: string) {
  const link = document.createElement('a')
  const url = URL.createObjectURL(file)
  link.href = url
  link.download = name
  link.click()
  setTimeout(() => URL.revokeObjectURL(url), 60000)
}
