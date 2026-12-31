// A checked ZIP can contain several independent sites. Publish one of them.
export function publicFolder(form, result) {
  return result?.publicFolders?.find((folder) => folder.path === form.root)
}

export function choosePublicFolder(form, folder) {
  form.root = folder?.path || ''
  if (!form.customSpa) form.spa = !!folder?.spa
}

// The switch stays as somebody left it. If the files look like the other kind,
// the page says so.
export function spaHint(form, result) {
  const folder = publicFolder(form, result)
  if (!folder || !!form.spa === !!folder.spa) return ''
  return folder.spa ? 'These files look like a single-page application.' : 'These files do not look like a single-page application.'
}

export function staticVersion(form, result, current = {}) {
  const folder = publicFolder(form, result)
  if (!folder) return null
  const htmlFiles = folder.htmlFiles
  return {
    root: folder.path,
    digest: folder.digest,
    htmlFiles,
    spa: form.spa,
    indexFile: htmlFiles.includes(current.indexFile) ? current.indexFile : 'index.html',
    notFound: !form.spa && htmlFiles.includes('404.html') && current.notFound !== '' ? '404.html' : ''
  }
}

// The folder and files of the version online. Edited files are the content of
// the folder that was published before, so the next ZIP begins with that one.
export function staticNow(releases) {
  const now = releases.find((r) => r.live)
  const sent = now?.edited && releases.find((r) => r.staticConfig && !r.edited && !r.ci)
  return sent ? { ...now.staticConfig, root: sent.staticConfig.root } : now?.staticConfig
}

// Why a static site in the console takes no files now. Empty while its page
// still reads that, and for every other site.
export function staticClosed(site) {
  const source = site?.ops?.source
  if (site?.type !== 2 || site.project || !source || source.loading || source.unread) return ''
  return source.note || 'Not available for this site.'
}
export const staticShort = (site) => {
  const why = staticClosed(site)
  return why && ' · ' + (/upgrade/i.test(why) ? 'Upgrade needed' : 'Not available')
}

// Keep the two newest distinct sets of files, plus anything in use.
export function removingVersions(releases, nextDigest) {
  if (!nextDigest) return []
  const kept = new Set([nextDigest])
  for (const r of releases) {
    if (r.kept !== false && r.staticConfig?.digest && kept.size < 2) kept.add(r.staticConfig.digest)
  }
  const pinned = releases.filter((r) => r.pinned).map((r) => r.staticConfig?.digest)
  return releases.filter(
    (r) =>
      r.kept !== false &&
      r.staticConfig?.digest &&
      !kept.has(r.staticConfig.digest) &&
      !pinned.includes(r.staticConfig.digest)
  )
}
