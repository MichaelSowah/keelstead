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


export function staticBuild(form,commit,warnings) {
  const file = commit ? '' : form.file
  const name = file || form.repository
  if (/unbuilt/i.test(name)) return {error:{code:'static_project'}}
  if (/program/i.test(name)) return {error:{code:'static_program'}}
  const paths = form.source==='working' ? ['.'] : /multi/i.test(name) ? ['dist','public','docs'] : [commit?'docs':'dist']
  const publicFolders = paths.map(path=>{
    const spa = /spa/i.test(name) || path==='public'
    return {path, spa, digest:[commit?.id || name,path].join('/'),
      htmlFiles:spa?['index.html']:['index.html','about.html','404.html']}
  })
  return {result:{
    id:crypto.randomUUID(),file,commit,publicFolders,count:142,bytes:4287130,
    notices:{left_out:['.git','.DS_Store','.env'],source_maps:warnings||/maps/i.test(name),
      ...(warnings?{missing_scripts:['app.js'],localhost:true,possible_secret:['private.txt']}:{})}
  }}
}

// Review only. A repository name or ZIP filename selects the sample result.
export function pythonBuild(form, commit, warnings, site, same) {
  const file = commit ? '' : same ? site.releases[0].file : form.file
  const name = file || form.repository || ''
  const refuse = (code, details) => ({ error: { code, ...details } })
  if (/poetry|pipenv|missing-list/i.test(name))
    return refuse('package_list_missing', {
      command: /poetry/i.test(name) ? 'poetry export -f requirements.txt -o requirements.txt'
        : /pipenv/i.test(name) ? 'pipenv requirements > requirements.txt' : ''
    })
  if (/compile/i.test(name)) return refuse('wheel_missing', {packages: [
    {name:'psycopg2', alternative:'psycopg2-binary'},
    {name:'mysqlclient', alternative:'PyMySQL'}
  ]})
  if (/outside-pypi/i.test(name)) return refuse('outside_pypi', {packages:[{name:'team-tools'}]})
  if (/missing-start/i.test(name)) return refuse('module_missing')
  const requested = /315/.test(name) ? '3.15' : /313/.test(name) ? '3.13' : ''
  const version = site || form.customVersion ? form.version : requested || '3.14'
  if (requested === '3.15' && version !== requested) return refuse('python_required',{version:requested})
  const framework = /fastapi/i.test(name) ? 'FastAPI' : /flask/i.test(name) ? 'Flask' : 'Django'
  const django = framework === 'Django'
  const startCommand = django ? 'gunicorn mysite.wsgi --workers 2'
    : framework === 'FastAPI' ? 'uvicorn main:app' : 'gunicorn app:app --workers 2'
  const unpinned = /unpinned/i.test(name)
  const packageList = unpinned || /requirements/i.test(name) ? 'requirements.txt'
    : /pylock/i.test(name) ? 'pylock.toml' : 'uv.lock'
  const folders = django ? [{path:'staticfiles', kind:'version'}, {path:'media', kind:'kept'}] : []
  return {result:{
    id:crypto.randomUUID(), file, commit, count:2610, bytes:30912000, framework, version,
    packages:django ? 48 : 15, packageList, changedPackages:site && !same ? 3 : 0,
    modules:django ? ['mysite.wsgi','mysite.asgi'] : [framework === 'FastAPI' ? 'main' : 'app'],
    startFiles:django ? ['manage.py'] : ['main.py','app.py'],
    directories:['.', 'python_packages', ...folders.map(r => r.path)],
    notices:{
      allowed_hosts:django, debug:django && (warnings || /debug/i.test(name)),
      sqlite:warnings || /sqlite/i.test(name), unpinned,
      left_out:['.git','.env','.venv','__pycache__']
    },
    suggestions:{version, startCommand, folders, pythonPath:/src/i.test(name) ? '/app/src' : '',
      fileCommands:django ? [{text:'python manage.py collectstatic --noinput',limit:5}] : [],
      migration:django ? 'python manage.py migrate --noinput' : ''}
  }}
}
