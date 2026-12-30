// Review only. File names choose a fixture. No ZIP contents leave the browser.
export function nodeBuild(file = '', warnings) {
  if (/missing-packages/i.test(file)) return {error:{code:'packages_missing'}}
  if (/wrong-platform/i.test(file)) return {error:{code:'wrong_platform',packages:[
    {name:'sharp',platform:'macOS'}, {name:'sqlite3',platform:'Windows'},
    {name:'bcrypt',platform:'Alpine'}, {name:'canvas',platform:'x86-64'}
  ]}}
  if (/missing-start/i.test(file)) return {error:{code:'start_missing'}}
  const api = /api|nest/i.test(file)
  const nuxt = /nuxt/i.test(file)
  const entry = api ? 'dist/main.js' : nuxt ? 'server/index.mjs' : 'server.js'
  const paths = api ? ['dist','node_modules','package.json'] : nuxt ? ['server','public'] : ['server.js','.next','public','node_modules']
  return {result:{
    id:crypto.randomUUID(),file,count:8230,bytes:45110000,
    directories: ['.',...paths.filter(p=>!p.endsWith('.js')&&!p.endsWith('.json'))],
    npmStart:'node '+entry, startFiles:[entry], pack:paths,
    notices:{left_out:['.git','.npmrc','.env'],styles_missing: !api&&!nuxt&&(warnings||/unstyled/i.test(file))},
    suggestions:{version:/24/.test(file)?'24':'26',startCommand:'node '+entry,
      folders:api||nuxt?[]:[{path:'.next/cache',kind:'version',leaveOut:[]}]}
  }}
}
