// SPDX-License-Identifier: AGPL-3.0-only
import assert from 'node:assert/strict'
import { render } from './src/page.mjs'

assert.ok(render().includes('Hello, visitor!'))
assert.ok(render('  Ada  ').includes('Hello, Ada!'))
assert.ok(render('<A & B>').includes('Hello, &lt;A &amp; B&gt;!'))
assert.ok(render().includes('Node.js ' + process.version))
