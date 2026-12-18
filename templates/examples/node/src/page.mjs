// SPDX-License-Identifier: AGPL-3.0-only
export function render(name) {
  const visitor = (name?.trim() || 'visitor')
    .replaceAll('&', '&amp;').replaceAll('<', '&lt;').replaceAll('>', '&gt;')
  return `<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><title>Keelstead Node.js example</title></head>
<body>
  <h1>Hello, ${visitor}!</h1>
  <p>Rendered on the server by Node.js ${process.version}.</p>
  <form method="post">
    <label>Name <input name="name" maxlength="80"></label>
    <button>Say hello</button>
  </form>
</body>
</html>`
}
