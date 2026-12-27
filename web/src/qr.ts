// A small QR encoder for the authenticator address. The console's content
// policy allows no image from data, and the address must not leave this page,
// so the code is drawn here. Bytes only, error correction level M, versions 1
// to 15 (412 bytes). See ISO/IEC 18004.

// Check bytes per block and number of blocks, by version.
const checks = [10, 16, 26, 18, 24, 16, 18, 22, 22, 26, 30, 22, 22, 24, 24]
const blocks = [1, 1, 1, 2, 2, 4, 4, 4, 5, 5, 5, 8, 9, 9, 10]

const alignment = (version: number) => {
  if (version === 1) return []
  const count = Math.floor(version / 7) + 2
  const step = Math.floor((version * 8 + count * 3 + 5) / (count * 4 - 4)) * 2
  return [6, ...Array.from({ length: count - 1 }, (_, i) => version * 4 + 10 - (count - 2 - i) * step)]
}
// All bytes a version holds, data and checks together.
const capacity = (version: number) => {
  const n = alignment(version).length
  let bits = (16 * version + 128) * version + 64
  if (n) bits -= (25 * n - 10) * n - 55
  return Math.floor((version >= 7 ? bits - 36 : bits) / 8)
}

// Multiplication in the field the check bytes use.
function times(a: number, b: number) {
  let z = 0
  for (let i = 7; i >= 0; i--) z = (z << 1) ^ ((z >>> 7) * 0x11d) ^ (((b >>> i) & 1) * a)
  return z
}
function divisor(degree: number) {
  const out: number[] = Array(degree - 1).fill(0).concat(1)
  for (let i = 0, root = 1; i < degree; i++, root = times(root, 2))
    for (let j = 0; j < degree; j++) out[j] = times(out[j], root) ^ (out[j + 1] ?? 0)
  return out
}
function remainder(data: number[], by: number[]) {
  const out: number[] = Array(by.length).fill(0)
  for (const byte of data) {
    const factor = byte ^ out.shift()!
    out.push(0)
    by.forEach((x, i) => { out[i] ^= times(x, factor) })
  }
  return out
}

function codewords(bytes: Uint8Array, version: number) {
  const total = capacity(version), check = checks[version - 1], count = blocks[version - 1]
  const room = total - check * count
  const bits: number[] = []
  const add = (value: number, length: number) => { for (let i = length - 1; i >= 0; i--) bits.push((value >>> i) & 1) }
  add(4, 4)
  add(bytes.length, version < 10 ? 8 : 16)
  for (const byte of bytes) add(byte, 8)
  add(0, Math.min(4, room * 8 - bits.length))
  add(0, -bits.length & 7)
  const data: number[] = []
  for (let i = 0; i < bits.length; i += 8) data.push(parseInt(bits.slice(i, i + 8).join(''), 2))
  for (let pad = 0xec; data.length < room; pad ^= 0xec ^ 0x11) data.push(pad)
  // The first blocks are one byte shorter. All bytes are then interleaved.
  const by = divisor(check), long = total % count, size = Math.floor(total / count) - check
  const parts: number[][] = [], ends: number[][] = []
  for (let i = 0, at = 0; i < count; i++) {
    const part = data.slice(at, at += size + (i >= count - long ? 1 : 0))
    parts.push(part)
    ends.push(remainder(part, by))
  }
  const out: number[] = []
  for (let i = 0; i <= size; i++) for (const part of parts) if (i < part.length) out.push(part[i])
  for (let i = 0; i < check; i++) for (const end of ends) out.push(end[i])
  return out
}

const masks: ((x: number, y: number) => boolean)[] = [
  (x, y) => (x + y) % 2 === 0, (_, y) => y % 2 === 0, x => x % 3 === 0, (x, y) => (x + y) % 3 === 0,
  (x, y) => (Math.floor(x / 3) + Math.floor(y / 2)) % 2 === 0, (x, y) => (x * y) % 2 + (x * y) % 3 === 0,
  (x, y) => ((x * y) % 2 + (x * y) % 3) % 2 === 0, (x, y) => ((x + y) % 2 + (x * y) % 3) % 2 === 0
]
// How hard a pattern is to read: the encoder keeps the mask with the least.
function penalty(cells: boolean[][]) {
  const size = cells.length
  let out = 0, dark = 0
  for (const line of [cells, cells.map((_, i) => cells.map(row => row[i]))]) for (const row of line) {
    for (let i = 0, run = 1; i < size; i++, run++) if (row[i] !== row[i + 1]) {
      if (run >= 5) out += run - 2
      run = 0
    }
    const text = row.map(Number).join('')
    for (let i = 0; i + 11 <= size; i++) if (['10111010000', '00001011101'].includes(text.slice(i, i + 11))) out += 40
  }
  for (let y = 0; y < size; y++) for (let x = 0; x < size; x++) {
    if (cells[y][x]) dark++
    if (x + 1 < size && y + 1 < size && cells[y][x] === cells[y][x + 1] && cells[y][x] === cells[y + 1][x] && cells[y][x] === cells[y + 1][x + 1]) out += 3
  }
  return out + Math.floor(Math.abs(dark * 20 - size * size * 10) / (size * size)) * 10
}

// Rows of cells, true for dark, without the quiet border.
export function qrCells(text: string, mask?: number): boolean[][] {
  const bytes = new TextEncoder().encode(text)
  let version = 1
  while (version <= checks.length && capacity(version) - checks[version - 1] * blocks[version - 1] < bytes.length + (version < 10 ? 2 : 3)) version++
  if (version > checks.length) throw new RangeError('too long for a QR code')
  const size = version * 4 + 17
  const cells = Array.from({ length: size }, () => Array<boolean>(size).fill(false))
  const fixed = Array.from({ length: size }, () => Array<boolean>(size).fill(false))
  const set = (x: number, y: number, dark: boolean) => {
    if (x < 0 || y < 0 || x >= size || y >= size) return
    cells[y][x] = dark
    fixed[y][x] = true
  }
  for (let i = 0; i < size; i++) { set(6, i, i % 2 === 0); set(i, 6, i % 2 === 0) }
  for (const [cx, cy] of [[3, 3], [size - 4, 3], [3, size - 4]])
    for (let dy = -4; dy <= 4; dy++) for (let dx = -4; dx <= 4; dx++) set(cx + dx, cy + dy, ![2, 4].includes(Math.max(Math.abs(dx), Math.abs(dy))))
  const places = alignment(version), last = places.length - 1
  places.forEach((cx, i) => places.forEach((cy, j) => {
    if (i === 0 && j === 0 || i === 0 && j === last || i === last && j === 0) return
    for (let dy = -2; dy <= 2; dy++) for (let dx = -2; dx <= 2; dx++) set(cx + dx, cy + dy, Math.max(Math.abs(dx), Math.abs(dy)) !== 1)
  }))
  if (version >= 7) {
    let rest = version
    for (let i = 0; i < 12; i++) rest = (rest << 1) ^ ((rest >>> 11) * 0x1f25)
    const bits = version << 12 | rest
    for (let i = 0; i < 18; i++) {
      const a = size - 11 + i % 3, b = Math.floor(i / 3), dark = (bits >>> i & 1) === 1
      set(a, b, dark)
      set(b, a, dark)
    }
  }
  // Which mask was used, written twice. Level M has the bits 00.
  const format = (n: number) => {
    let rest = n
    for (let i = 0; i < 10; i++) rest = (rest << 1) ^ ((rest >>> 9) * 0x537)
    const bits = (n << 10 | rest) ^ 0x5412
    const bit = (i: number) => (bits >>> i & 1) === 1
    for (let i = 0; i <= 5; i++) set(8, i, bit(i))
    set(8, 7, bit(6)); set(8, 8, bit(7)); set(7, 8, bit(8))
    for (let i = 9; i < 15; i++) set(14 - i, 8, bit(i))
    for (let i = 0; i < 8; i++) set(size - 1 - i, 8, bit(i))
    for (let i = 8; i < 15; i++) set(8, size - 15 + i, bit(i))
    set(8, size - 8, true)
  }
  format(0)
  const data = codewords(bytes, version)
  let at = 0
  for (let right = size - 1; right >= 1; right -= 2) {
    if (right === 6) right = 5
    for (let step = 0; step < size; step++) for (const x of [right, right - 1]) {
      const y = (right + 1 & 2) === 0 ? size - 1 - step : step
      if (fixed[y][x] || at >= data.length * 8) continue
      cells[y][x] = (data[at >>> 3] >>> (7 - (at & 7)) & 1) === 1
      at++
    }
  }
  const flip = (n: number) => {
    for (let y = 0; y < size; y++) for (let x = 0; x < size; x++) if (!fixed[y][x] && masks[n](x, y)) cells[y][x] = !cells[y][x]
  }
  let best = mask ?? 0, least = Infinity
  if (mask === undefined) for (let n = 0; n < 8; n++) {
    flip(n)
    format(n)
    const cost = penalty(cells)
    if (cost < least) { best = n; least = cost }
    flip(n)
  }
  flip(best)
  format(best)
  return cells
}

// One path for an inline SVG. Four empty cells around the code are part of it.
export function qrPath(text: string) {
  const cells = qrCells(text)
  return { size: cells.length + 8, path: cells.flatMap((row, y) => row.map((dark, x) => dark ? 'M' + (x + 4) + ' ' + (y + 4) + 'h1v1h-1z' : '')).join('') }
}
