// The working copy of a static site in the preview. It is one more folder
// beside the release, with ids of its own.
export const workingRoot = 20000

// from is the folder whose files are taken. into is the root that gets them.
function take(a, from, into, name) {
  const inside = (root) => {
    const ids = new Set([root])
    for (let size = 0; size !== ids.size; ) {
      size = ids.size
      for (const x of a.disk) if (ids.has(x.parent)) ids.add(x.id)
    }
    return ids
  }
  const source = inside(from), old = inside(into)
  const copies = a.disk.filter((x) => source.has(x.id) && !x.trash).map((x) => ({ ...x }))
  const ids = new Map([[from, into]])
  let next = Math.max(workingRoot, ...a.disk.map((x) => x.id)) + 1
  for (const x of copies) if (x.id !== from) ids.set(x.id, next++)
  const kept = a.disk.filter((x) => !old.has(x.id))
  a.disk = [...copies.map((x) => ({ ...x, id: ids.get(x.id), parent: ids.get(x.parent) ?? 0, ...(x.id === from && { name }) })), ...kept]
}
export const beginWorking = (a) => take(a, 2, workingRoot, 'Working copy')
export const publishWorking = (a) => take(a, workingRoot, 2, 'Release')
// A copy without changes gets the files of a newer version too.
export function followWorking(a, work) {
  const follows = a.disk?.some((x) => x.id === workingRoot) && !changedWorking(a)
  work()
  if (follows) beginWorking(a)
}

export function changedWorking(a) {
  const list = (root) => {
    const lines = []
    const walk = (parent, path) => {
      for (const x of a.disk) if (x.parent === parent && !x.trash) {
        lines.push(path + x.name + ' ' + x.kind + ' ' + (x.body || ''))
        walk(x.id, path + x.name + '/')
      }
    }
    walk(root, '')
    return lines.sort().join('\n')
  }
  return list(workingRoot) !== list(2)
}
