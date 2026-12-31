// SPDX-License-Identifier: AGPL-3.0-only
// Prints the options of this Node.js for internal/site/testdata/node-options.txt:
//   docker run --rm -i IMAGE node --expose-internals - < packaging/node/options.js
const { internalBinding } = require('internal/test/binding');
const options = internalBinding('options');
const { options: all, aliases } = options.getCLIOptionsInfo();
const kind = Object.fromEntries(Object.entries(options.types).map(([name, id]) => [id, name]));
const takes = new Set(), flags = new Set();
for (const [name, { type }] of all)
  if (name.startsWith('-')) (['kString', 'kStringList', 'kInteger', 'kUInteger', 'kHostPort'].includes(kind[type]) ? takes : flags).add(name);
for (const [name, to] of aliases) {
  if (/[= ]/.test(name)) continue;
  // This one adds the file by itself.
  (to.length === 1 && takes.has(to[0]) && name !== '--experimental-default-config-file' ? takes : flags).add(name);
}
console.log(`# ${process.version}\nvalue ${[...takes].sort().join(' ')}\nflag ${[...flags].sort().join(' ')}`);
