// Local walkthrough only. Do not contact a host or include any site data in a download.
export async function transfer({ site, db, job, progress, download }) {
  const task = job('Export ' + db.name, site.name, 'Running')
  const step = async (label, phase) => {
    progress(label, phase, 2)
    await new Promise((resolve) => setTimeout(resolve, 550))
  }
  await step('Preparing a private copy…', 1)
  await step('Checking the export…', 2)
  task.state = 'Succeeded'
  const fileName = db.name + '-sample.sql'
  download(fileName, '-- Keelstead design review. Example data only.\nSELECT 1 AS example;\n')
  return {
    message: 'Download started',
    detail: fileName + ' · Export again if you need another copy.'
  }
}
