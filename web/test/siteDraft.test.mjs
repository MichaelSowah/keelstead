import test from 'node:test'
import assert from 'node:assert/strict'
import {
  domainError,
  fillAgain,
  harmless,
  isLaravel,
  isWordPress,
  keyError,
  previewAddress,
  selectPreset,
  selectType,
  setupBytes,
  siteDraft,
  suppliedNames,
  validateDraft
} from '../dashboard/siteDraft.js'

function draft(type = 'Laravel') {
  const f = siteDraft(previewAddress())
  selectType(f, type === 'Laravel' ? 'PHP' : type)
  if (type === 'Laravel') selectPreset(f, type)
  Object.assign(f, { private: true, source: 'image', image: 'registry.example/shop:1' })
  return f
}
const validate = (f) => validateDraft(f, () => '')

test('PHP presets share one type and preserve the draft without carrying a Laravel key across presets', () => {
  const f = draft('PHP')
  assert.equal(selectType(f, 'WordPress'), false)
  assert.equal(selectType(f, 'Laravel'), false)
  selectPreset(f, 'Laravel')
  assert(isLaravel(f))
  f.keyMode = 'existing'
  f.keyValue = 'example'
  selectType(f, 'PHP')
  assert.deepEqual([f.choice, f.type, f.preset, f.health], ['PHP', 0, 'Laravel', '/up'])
  selectPreset(f, 'WordPress')
  assert(isWordPress(f))
  assert.deepEqual([f.choice, f.type, f.keyValue, f.health], ['PHP', 0, '', '/wp-login.php'])
  assert.deepEqual([f.source, f.image], ['image', 'registry.example/shop:1'])
  selectPreset(f, 'WooCommerce')
  assert(isWordPress(f))
  assert.equal(f.preset, 'WooCommerce')
  assert.equal(f.health, '/wp-login.php')
  f.multi=true
  selectType(f, 'Go')
  assert(!isWordPress(f))
  assert.equal(f.multi,false)
})

test('Laravel key accepts only canonical 16 or 32 byte base64 without reflecting input', () => {
  const f = draft()
  assert.equal(f.keyMode, 'generate')
  assert.equal(validate(f), '')
  f.keyMode = 'existing'
  for (const size of [16, 32]) {
    f.keyValue = 'base64:' + Buffer.alloc(size, 3).toString('base64')
    assert.equal(validate(f), '')
  }
  for (const key of [
    '',
    'bad-key',
    'base64:' + Buffer.alloc(24).toString('base64'),
    'base64:' + 'a'.repeat(43) + '='
  ]) {
    assert(keyError(key))
    if (key) assert(!keyError(key).includes(key))
  }
  f.vars = [{ name: 'APP_KEY', value: 'test' }]
  assert.match(validate(f), /Advanced settings/)
  selectPreset(f, 'Generic PHP')
  assert.equal(f.keyValue, '')
  assert.equal(validate(f), '')
  selectType(f, 'Go')
  f.source = 'image'
  f.vars.push({ name: 'APP_ENV', value: 'testing' })
  assert.equal(validate(f), '')
})

test('automatic variables reflect operator overrides without mixing connection details', () => {
  const f = draft()
  assert(isLaravel(f) && f.migrate)
  assert(suppliedNames(f).includes('DB_URL'))
  f.vars = [
    { name: 'APP_ENV', value: 'testing' },
    { name: 'DB_HOST', value: 'example.test' }
  ]
  assert.deepEqual(suppliedNames(f), ['APP_KEY', 'APP_URL', 'LOG_CHANNEL', 'VIEW_COMPILED_PATH'])
  assert.equal(validate(f), '')
  f.vars.push({ name: 'APP_ENV', value: 'duplicate' })
  assert.match(validate(f), /already set/)
})

test('setup limits count UTF-8 bytes and JSON escaping, including the boundary', () => {
  const f = draft()
  f.vars = Array.from({ length: 500 }, (_, i) => ({ name: 'KEY_' + i, value: 'v' }))
  assert.equal(validate(f), '')
  f.vars.push({ name: 'EXTRA', value: 'v' })
  assert.match(validate(f), /500 variables/)
  f.vars.pop()
  f.vars[0].value = 'é'.repeat(8192)
  assert.equal(validate(f), '')
  f.vars[0].value += 'x'
  assert.match(validate(f), /KEY_0 exceeds 16 KiB/)
  f.vars[0].value = 'secret\nvalue'
  assert.match(validate(f), /one line/)
  for (const v of f.vars) v.value = '"'.repeat(30)
  let extra = 65536 - setupBytes(f)
  assert(extra > 0 && extra < 16000)
  f.vars[0].value += 'x'.repeat(extra)
  assert.equal(validate(f), '')
  f.vars[0].value += 'x'
  assert.match(validate(f), /64 KiB/)
})

test('a form that was left comes back with its type and what was chosen by hand', () => {
  for (const name of ['PHP', 'Static', 'Node.js']) {
    const f = siteDraft(previewAddress())
    selectType(f, name)
    Object.assign(f, { source: 'files', spa: true, customSpa: true })
    const back = siteDraft(previewAddress())
    fillAgain(back, harmless(f))
    assert.deepEqual([back.type, back.choice, back.spa, back.customSpa], [f.type, name, true, true])
  }
})

test('the temporary preview address cannot be published with or without its port', () => {
  const address = previewAddress()
  assert.match(address, /^site-[a-f0-9]{8}\.localhost:9443$/)
  for (const domain of [address, address.split(':')[0], 'localhost', 'shop.localhost'])
    assert.match(
      domainError(
        domain,
        () => true,
        () => false
      ),
      /temporary preview/
    )
})

test('A domain is tidied for New WordPress too', () => {
  const f = Object.assign(siteDraft('site-0a1b2c3d.localhost:9443'), { type: 0, source: 'wordpress', private: false, domain: ' Shop.Example.com ' })
  validateDraft(f, () => '')
  assert.equal(f.domain, 'shop.example.com')
})
