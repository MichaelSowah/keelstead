// The types of sites that start a program of their own, and how a request names
// the version of each language. Go has none: the program brings its version.
import { programFor } from '../../dashboard/programs.js'

export const startsItself = (type) => [1, 5, 6].includes(type)
export const languages = { 0: 'PHP', 1: 'Go', 5: 'Node.js', 6: 'Python' }
export const versionKeys = { 0: 'phpVersion', 1: 'goVersion', 5: 'nodeVersion', 6: 'pythonVersion' }
// The version for a request, if there is one to choose.
export const chosenVersion = (type, version) => type !== 1 && version ? { [versionKeys[type]]: version } : {}
// The form says itself what is wrong with another command.
export const goodStart = (type, text) => !programFor(type).validate(text)
