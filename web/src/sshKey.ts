// An ed25519 key pair in the format of OpenSSH, made with the crypto of the
// browser. The private half never leaves the page that asked for it.
const text = (s: string) => new TextEncoder().encode(s)
const join = (...parts: Uint8Array[]) => {
  const all = new Uint8Array(parts.reduce((n, p) => n + p.length, 0))
  let at = 0
  for (const p of parts) { all.set(p, at); at += p.length }
  return all
}
const number = (n: number) => new Uint8Array([n >>> 24, n >>> 16, n >>> 8, n])
const field = (v: Uint8Array) => join(number(v.length), v)
const base64 = (v: Uint8Array) => btoa(String.fromCharCode(...v))
const kind = text('ssh-ed25519')

// Null means that this browser cannot make one.
export async function makeKey(web: { subtle?: any; getRandomValues?: any } = globalThis.crypto): Promise<{ publicKey: string; privateKey: string } | null> {
  let point: Uint8Array, seed: Uint8Array
  try {
    const pair = await web.subtle.generateKey({ name: 'Ed25519' }, true, ['sign', 'verify'])
    point = new Uint8Array(await web.subtle.exportKey('raw', pair.publicKey))
    const pkcs8 = new Uint8Array(await web.subtle.exportKey('pkcs8', pair.privateKey))
    // In the known form of 48 bytes, the last 32 are the private key. A longer
    // one can end with something else.
    if (point.length !== 32 || pkcs8.length !== 48) return null
    seed = pkcs8.slice(-32)
  } catch { return null }
  const open = join(field(kind), field(point))
  const check = web.getRandomValues(new Uint8Array(4))
  const secret = join(check, check, field(kind), field(point), field(join(seed, point)), field(new Uint8Array()))
  const padding = Uint8Array.from({ length: (8 - secret.length % 8) % 8 }, (_, i) => i + 1)
  const file = join(text('openssh-key-v1\0'), field(text('none')), field(text('none')), field(new Uint8Array()), number(1), field(open), field(join(secret, padding)))
  return {
    publicKey: 'ssh-ed25519 ' + base64(open),
    privateKey: '-----BEGIN OPENSSH PRIVATE KEY-----\n' + base64(file).match(/.{1,70}/g)!.join('\n') + '\n-----END OPENSSH PRIVATE KEY-----\n'
  }
}
