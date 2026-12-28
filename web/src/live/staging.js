// Checked files that a site tries in its staging copy first. Creating the copy
// takes several changes, so this tab remembers which files are meant until the
// copy has them.
import { asText } from '../files'
import { keepCheck, leftCheck } from './leftChecks'

const slot = (id) => 'staging-' + id
export const chosenFiles = (id) => {
  const x = leftCheck(slot(id))
  return x && { id: x.check, name: asText(x.form.name, 512) }
}
export const chooseFiles = (id, { prepared, commit, file, version }) =>
  keepCheck(slot(id), { check: prepared, form: { name: [commit?.shortId || file, 'PHP ' + version].filter(Boolean).join(' · ') } })
export const forgetFiles = (id) => keepCheck(slot(id), null)

export function stagingFiles({ s, go, deployment }) {
  const copyOf = (site) => ({ id: site.stage.id, name: site.stage.name, rev: site.stage.revision, type: site.type, container: site.container, staging: true, stagingOf: { id: site.id, name: site.name } })
  // With a copy its review opens at once. Without one the Staging tab comes
  // first, and the new copy then gets these files.
  s.projects.tryInStaging = async (site, files, serving) => {
    chooseFiles(site.id, files)
    if (site.stage) return deployment(copyOf(site), 'launch', null, '', serving)
    await go('Staging', site)
    if (!site.prepared) deployment(site, 'stage-prepare')
  }
}
