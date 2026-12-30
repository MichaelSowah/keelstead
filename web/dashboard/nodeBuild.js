import { words, lineError } from './commands.js'

export const nodeHint = 'Keelstead sets PORT, HOST and HOSTNAME. Change the port in Settings.'
export const newNodeHint = 'Keelstead sets PORT, HOST and HOSTNAME. Change the port with Container port in Advanced settings.'
export const reservedNodeName = name => ['PORT','HOST','HOSTNAME'].includes(name.trim())
export const directProgram = 'Write the program itself, for example node dist/main.js.'
// Nothing in quotes or after a backslash means anything to a shell.
const quoted = /\\.|'[^']*'|"(?:\\.|[^"\\])*"/g
export function nodeCommandError(text = '', result) {
  if (!text.trim()) return 'Enter a start command.'
  const error = lineError({ text })
  if (error) return error
  const [program] = words(text)
  if (/^(?:sh|bash|dash|ash|zsh|ksh|fish|csh|npm|npx|pnpm|yarn|corepack|bunx|env|cmd|powershell)(?:\.exe)?$/i.test(program.split('/').pop()) ||
      /[;&|<>$\x60]/.test(text.replace(quoted, ''))) return directProgram
  const file = startFile(text)
  if (result?.startFiles && file && !result.startFiles.includes(file))
    return 'The start command names a file that is not in the build.'
  return ''
}
export function startFile(text) {
  const [program, ...args] = words(text || '') || []
  if (!program) return ''
  const file = program.split('/').pop() === 'node' ? args.find(a => !a.startsWith('-')) : program
  return file?.replace(/^(?:\.\/|\/app\/)/, '') || ''
}
