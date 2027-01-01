// Checked files or an image that a site tries in its staging copy first.
// Creating the copy takes several changes, so this tab remembers what is meant
// until the copy has it.
import { asText, programOf } from '../files'
import { versionKeys } from './languages.js'
import { keepCheck, leftCheck } from './leftChecks'

const slot = (id) => 'staging-' + id
export const chosenFiles = (id) => {
  const x = leftCheck(slot(id))
  return x && !('image' in x.form) ? { id: x.check, name: asText(x.form.name, 512), ...(typeof x.form.folder === 'string' && { folder: x.form.folder, spa: x.form.spa === true }) } : null
}
export function chosenImage(id) {
  const image = leftCheck(slot(id))?.form.image
  return /^sha256:[a-f0-9]{64}$/.test(image) ? image : ''
}
export const chooseFiles = (id, { prepared, commit, file, version, type, folder, spa }) =>
  keepCheck(slot(id), { check: prepared, form: { name: [commit?.shortId || file, programOf(type === 2 ? {} : { [versionKeys[type || 0]]: version })].filter(Boolean).join(' · '), ...(type === 2 && { folder, spa }) } })
const chooseImage = (id, image) => keepCheck(slot(id), { check: id, form: { image } })
export const forgetFiles = (id) => keepCheck(slot(id), null)

export function stagingFiles({ s, go, deployment }) {
  const copyOf = (site) => ({ id: site.stage.id, name: site.stage.name, rev: site.stage.revision, type: site.type, container: site.container, staging: true, stagingOf: { id: site.id, name: site.name } })
  // With a copy its review opens at once. Without one the Staging tab comes
  // first, and the new copy then gets these files. An image follows the first
  // staging release, which always repeats production.
  s.projects.tryInStaging = async (site, chosen, serving) => {
    if (chosen.image) chooseImage(site.id, chosen.image)
    else chooseFiles(site.id, chosen)
    if (site.stage) return deployment(copyOf(site), 'launch', null, '', serving)
    await go('Staging', site)
    if (!site.prepared) deployment(site, 'stage-prepare')
  }
  // Changes of WordPress wait until there is a copy with a version of its own.
  s.projects.stageWordPress = async (site) => {
    await go('Staging', site)
    if (!site.stage && !site.prepared) deployment(site, 'stage-prepare')
  }
}
