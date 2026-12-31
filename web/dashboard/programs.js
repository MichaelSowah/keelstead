import { words, lineError } from './commands.js'
import { nodeCommandError, nodeHint, newNodeHint, startFile } from './nodeBuild.js'

const pythonHint = 'Keelstead sets PORT, HOST, UVICORN_HOST and UVICORN_PORT. Change the port in Settings.'
const pythonExample = 'Write the program itself, for example uvicorn main:app.'
const pythonMissing = 'The start command names a module that is not in the project.'

function pythonCommand(text = '', result) {
  if (!text.trim()) return 'Enter a start command.'
  const problem = lineError({ text })
  if (problem) return problem
  const [path, ...args] = words(text)
  const name = path.split('/').pop()
  const python = /^python[\d.]*$/.test(name)
  if (/^(?:sh|bash|dash|ash|zsh|fish|ksh|csh|env|pip[\d.]*)$/i.test(name) ||
      (['uv', 'poetry'].includes(name) && args.includes('run')) ||
      (python && args[0] === '-m' && args[1] === 'pip') ||
      /[;&|<>$`]/.test(text.replace(/\\.|'[^']*'|"(?:\\.|[^"\\])*"/g, ''))) return pythonExample
  const module = args.find(arg => /^[\w.]+:[\w.]+$/.test(arg))?.split(':')[0] ||
    (['gunicorn','uvicorn'].includes(name) && !args[0]?.startsWith('-') ? args[0] : '')
  if (module && result?.modules && !result.modules.includes(module)) return pythonMissing
  if (python && args[0]?.endsWith('.py') && result?.startFiles &&
      !result.startFiles.includes(args[0].replace(/^\.\//, ''))) return pythonMissing
  return ''
}

export function goBuildCommand(arch) {
  if (!['amd64','arm64'].includes(arch)) return ''
  return 'CGO_ENABLED=0 GOOS=linux GOARCH=' + arch + ' go build -trimpath -o api ./cmd/api'
}

export function selectedProgram(text, result) {
  const path = words(text || '')?.[0]?.replace(/^(?:\.\/|\/app\/)/, '')
  return result?.programs?.find(p => p.path === path)
}

function goCommand(text = '', result) {
  const example = 'Write the program itself, for example ./api.'
  if (!text.trim()) return 'Enter a start command.'
  const problem = lineError({text})
  if (problem) return problem
  const [program] = words(text)
  if (!/^(?:\.\/|\/app\/)/.test(program) || program.split('/').includes('..') ||
      /[;&|<>$`]/.test(text.replace(/\\.|'[^']*'|"(?:\\.|[^"\\])*"/g, ''))) return example
  if (result?.programs && !selectedProgram(text,result)) return 'The start command names a file that is not in the build.'
  return ''
}

const programs = {
  1: {
    name: 'Go', placeholder: './api', example: './api migrate', built: true,
    help: 'One program and its arguments. No shell.',
    commandHint: 'Run the program directly, for example ./api migrate.',
    hint: 'Keelstead sets PORT and HOST. Change the port in Settings.',
    createHint: 'Keelstead sets PORT and HOST. Change the port with Container port in Advanced settings.',
    managed: ['PORT','HOST'], validate: goCommand, suggest: result => result?.suggestions?.startCommand,
    entry: (text, result) => result?.programs?.map(p => p.path) || []
  },
  5: {
    name: 'Node.js', placeholder: 'node server.js', example: 'node dist/migrate.js',
    help: 'One program and its arguments. No shell, npm or npx.',
    commandHint: 'Run the program directly, for example node dist/migrate.js. The Node.js image for files has no npm or npx.',
    hint: nodeHint, createHint: newNodeHint, managed: ['PORT','HOST','HOSTNAME'],
    validate: nodeCommandError, suggest: result => result?.npmStart, entry: startFile
  },
  6: {
    name: 'Python', placeholder: 'gunicorn app:app', example: 'python manage.py migrate --noinput',
    help: 'One program and its arguments. No shell.',
    commandHint: 'Run the program directly, for example python manage.py migrate --noinput.',
    hint: pythonHint, createHint: 'Keelstead sets PORT, HOST, UVICORN_HOST and UVICORN_PORT. Change the port with Container port in Advanced settings.', managed: ['PORT','HOST','UVICORN_HOST','UVICORN_PORT'],
    validate: pythonCommand, suggest: result => result?.suggestions?.startCommand
  }
}

export const programFor = type => programs[type]
export const reserved = (type, name) => programs[type]?.managed.includes(name.trim())
export const packageGroups = value => (value || '').split(',').map(v => v.trim()).filter(Boolean)
