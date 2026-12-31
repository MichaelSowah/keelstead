// Languages, colours and look of the file editor.
import { HighlightStyle } from '@codemirror/language'
import { EditorView } from '@codemirror/view'
import { tags as t } from '@lezer/highlight'
import { css } from '@codemirror/lang-css'
import { html } from '@codemirror/lang-html'
import { javascript } from '@codemirror/lang-javascript'
import { json } from '@codemirror/lang-json'
import { markdown } from '@codemirror/lang-markdown'
import { php } from '@codemirror/lang-php'
import { sql } from '@codemirror/lang-sql'
import { xml } from '@codemirror/lang-xml'
import { yaml } from '@codemirror/lang-yaml'

const languages = [
  ['PHP', /\.(php\d?|phtml|inc)$/i, php],
  ['JavaScript', /\.(js|mjs|cjs|jsx)$/i, () => javascript({ jsx: true })],
  ['TypeScript', /\.(ts|mts|cts)$/i, () => javascript({ typescript: true })],
  ['TypeScript', /\.tsx$/i, () => javascript({ jsx: true, typescript: true })],
  ['CSS', /\.(css|scss|less)$/i, css],
  ['HTML', /\.(html?|vue|twig)$/i, html],
  ['JSON', /\.(json|webmanifest)$|^composer\.lock$/i, json],
  ['YAML', /\.ya?ml$/i, yaml],
  ['Markdown', /\.(md|markdown)$/i, markdown],
  ['SQL', /\.sql$/i, sql],
  ['XML', /\.(xml|xhtml|svg|rss|atom)$/i, xml]
].map(([label, names, support]) => ({ label, names, support }))
export const languageOf = (name = '') => languages.find((x) => x.names.test(name))

// What one step of the Tab key adds: what the file uses already.
export const indentOf = (text) => /^(\t| {2,8})\S/m.exec(text.slice(0, 20000))?.[1] ?? '    '

export const colours = HighlightStyle.define([
  { tag: [t.keyword, t.modifier, t.operatorKeyword, t.controlKeyword, t.definitionKeyword, t.moduleKeyword], color: 'var(--code-key)' },
  { tag: [t.string, t.special(t.string), t.regexp, t.attributeValue], color: 'var(--code-text)' },
  { tag: [t.comment, t.meta, t.processingInstruction], color: 'var(--code-note)' },
  { tag: [t.variableName, t.propertyName, t.attributeName], color: 'var(--code-name)' },
  { tag: [t.function(t.variableName), t.function(t.propertyName), t.definition(t.function(t.variableName)), t.tagName, t.className, t.typeName, t.namespace], color: 'var(--code-call)' },
  { tag: [t.number, t.bool, t.null, t.atom, t.unit, t.color], color: 'var(--code-value)' },
  { tag: t.heading, color: 'var(--code-key)', fontWeight: '700' },
  { tag: t.strong, fontWeight: '700' },
  { tag: t.emphasis, fontStyle: 'italic' },
  { tag: t.link, color: 'var(--code-name)', textDecoration: 'underline' }
])

export const words = {
  next: 'Next', previous: 'Previous', all: 'All', 'match case': 'Match case', regexp: 'Regular expression', 'by word': 'Whole word',
  replace: 'Replace', 'replace all': 'Replace all', go: 'Go'
}

const mono = 'ui-monospace, SFMono-Regular, Menlo, Consolas, monospace'
export const look = EditorView.theme({
  '&': { height: '100%', color: 'var(--ink)', backgroundColor: 'var(--bg)' },
  '&.cm-focused': { outline: 'none' },
  '.cm-scroller': { fontFamily: mono, fontSize: '12.5px', lineHeight: '1.7' },
  '.cm-content': { padding: '10px 0', caretColor: 'var(--ink)' },
  '.cm-line': { padding: '0 16px 0 10px' },
  '.cm-gutters': { color: 'var(--sub)', backgroundColor: 'var(--bg)', border: 'none' },
  '.cm-lineNumbers .cm-gutterElement': { minWidth: '44px', padding: '0 6px 0 10px' },
  '.cm-activeLine, .cm-activeLineGutter': { backgroundColor: 'var(--code-line)' },
  '.cm-activeLineGutter': { color: 'var(--ink)' },
  '.cm-cursor, .cm-dropCursor': { borderLeftColor: 'var(--ink)' },
  '.cm-selectionBackground, &.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground': { backgroundColor: 'var(--code-pick)' },
  '.cm-selectionMatch, .cm-searchMatch': { backgroundColor: 'var(--amber)' },
  '.cm-searchMatch-selected': { backgroundColor: 'var(--amber)', outline: '2px solid var(--alert)' },
  '&.cm-focused .cm-matchingBracket, .cm-matchingBracket': { backgroundColor: 'var(--code-pick)' },
  '.cm-specialChar': { color: 'var(--red)' },
  '.cm-panels': { color: 'var(--ink)', backgroundColor: 'var(--paper)' },
  '.cm-panels.cm-panels-top': { borderBottom: '1px solid var(--border)' },
  '.cm-panel.cm-search, .cm-dialog': { padding: '9px 40px 9px 12px', fontFamily: 'inherit', fontSize: '12.5px' },
  '.cm-panel.cm-search label, .cm-dialog label': { display: 'inline-flex', alignItems: 'center', gap: '6px', margin: '2px 10px 2px 2px', fontSize: '12.5px', verticalAlign: 'middle' },
  '.cm-panel.cm-search input[type=checkbox]': { margin: '0' },
  '.cm-panel.cm-search :is(input, button)': { verticalAlign: 'middle' },
  '.cm-textfield': { color: 'var(--ink)', backgroundColor: 'var(--bg)', border: '1px solid var(--field, var(--border))', borderRadius: '7px', fontFamily: 'inherit', fontSize: '12.5px', padding: '5px 9px' },
  '.cm-button': { color: 'var(--ink)', background: 'var(--paper)', border: '1px solid var(--border)', borderRadius: '7px', fontFamily: 'inherit', fontSize: '12.5px', padding: '5px 10px' },
  '.cm-button:hover, .cm-button:active': { background: 'var(--hover)' },
  '.cm-textfield:focus-visible, .cm-button:focus-visible, .cm-dialog-close:focus-visible': { outline: '2px solid var(--blue)', outlineOffset: '1px' },
  '.cm-panel.cm-search [name=close], .cm-dialog-close': { color: 'var(--ink)', fontSize: '20px', top: '8px', right: '12px', cursor: 'pointer' }
})
