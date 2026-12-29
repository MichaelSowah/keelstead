export const phpLabels = {
  threads: 'PHP threads',
  scriptMemory: 'Memory for each script',
  executionTime: 'Max execution time',
  inputTime: 'Max input time',
  inputVars: 'Max input vars',
  uploadLimit: 'Upload limit',
  postLimit: 'POST limit',
  opcache: 'Page optimization',
  directives: 'PHP directives'
}
export const phpValues = (rows) =>
  Object.fromEntries(
    Object.entries(rows).map(([k, row]) => [
      k,
      row.kind === 'list' ? row.active.map((item) => ({ ...item })) : row.active
    ])
  )
export function phpProblem(row, value) {
  if (
    row.kind === 'number' &&
    (value === '' || !Number.isInteger(+value) || +value < row.min || +value > row.max)
  )
    return row.max
      ? 'Use a whole number from ' + row.min + ' to ' + row.max + '.'
      : 'Use a whole number of at least ' + row.min + '.'
  if (row.kind === 'choice' && !row.options.includes(value)) return 'Choose one of the listed values.'
  if (row.name === 'session.name' && (!/^[a-zA-Z0-9]+$/.test(value) || !/[^0-9]/.test(value)))
    return 'Use letters and numbers, with at least one letter.'
  if (row.kind === 'switch' && typeof value !== 'boolean') return 'Choose on or off.'
  return ''
}
export function directiveProblem(item, values, allowed) {
  if (!item.name) return 'Choose a directive.'
  const row = allowed.find((d) => d.name === item.name)
  if (!row) return item.name + ' cannot be set here.'
  if (values.filter((d) => d.name === item.name).length > 1) return 'This directive is already listed.'
  return phpProblem(row, item.value)
}
export function memoryLine(model, v, limit = model.siteMemory) {
  const cache = v.opcache
    ? Number(v.directives.find((d) => d.name === 'opcache.memory_consumption')?.value ?? model.opcacheMemory)
    : 0
  const total = model.serverMemory + cache + v.threads * v.scriptMemory + model.tmpMemory
  return {
    over: total > limit,
    text:
      'About ' +
      total +
      ' of ' +
      limit +
      ' MiB if all threads use their limit: PHP server ' +
      model.serverMemory +
      ', page optimization ' +
      cache +
      ', ' +
      v.threads +
      (Number(v.threads) === 1 ? ' thread × ' : ' threads × ') +
      v.scriptMemory +
      ' MiB, temporary files ' +
      model.tmpMemory +
      '.'
  }
}
export const phpDisplay = (value, unit = '') =>
  typeof value === 'boolean' ? (value ? 'On' : 'Off') : String(value) + (unit ? ' ' + unit : '')
export function phpChanges(rows, before, after) {
  const changes = []
  for (const [k, label] of Object.entries(phpLabels)) {
    if (k === 'directives') {
      const map = (list) => Object.fromEntries(list.map((d) => [d.name, d.value]))
      const a = map(before[k]),
        b = map(after[k])
      for (const name of new Set([...Object.keys(a), ...Object.keys(b)])) {
        if (a[name] !== b[name])
          changes.push([name, phpDisplay(a[name] ?? 'Default') + ' → ' + phpDisplay(b[name] ?? 'Default')])
      }
    } else if (before[k] !== after[k])
      changes.push([label, phpDisplay(before[k], rows[k].unit) + ' → ' + phpDisplay(after[k], rows[k].unit)])
  }
  return changes
}

export function phpFacts(site, target) {
  const model = site.ops?.php
  if (!model?.rows || !target) return null
  return {
    changes: phpChanges(model.rows, phpValues(model.rows), target),
    memory: memoryLine(model, target)
  }
}

export function exceedsRoute(postLimit, routeLimitBytes) {
  return routeLimitBytes != null && postLimit * 1048576 > routeLimitBytes
}
