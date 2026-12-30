<script setup>
// The text of a file, with line numbers and colours. It draws only the lines
// that can be seen, so a long file stays quick.
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { Compartment, EditorState } from '@codemirror/state'
import {
  EditorView, drawSelection, highlightActiveLine, highlightActiveLineGutter, highlightSpecialChars, keymap, lineNumbers
} from '@codemirror/view'
import { defaultKeymap, history, historyKeymap, indentWithTab } from '@codemirror/commands'
import { gotoLine, highlightSelectionMatches, openSearchPanel, search, searchKeymap } from '@codemirror/search'
import { bracketMatching, indentOnInput, indentUnit, syntaxHighlighting } from '@codemirror/language'
import { colours, indentOf, languageOf, look, words } from './codeEditor.js'

const text = defineModel({ type: String, required: true })
const props = defineProps({ name: String, label: String, readonly: Boolean, wrap: Boolean })
const emit = defineEmits(['save', 'place'])
const box = ref(null)
const wraps = new Compartment(), locks = new Compartment()
let view, sent

const wrapping = () => (props.wrap ? EditorView.lineWrapping : [])
const locking = () => EditorState.readOnly.of(props.readonly)
function place(state) {
  const at = state.selection.main.head, line = state.doc.lineAt(at)
  emit('place', { line: line.number, column: at - line.from + 1 })
}
onMounted(() => {
  // The dashboard forbids style elements. In a shadow root the editor uses
  // style sheets instead, and the colours of the dashboard still reach it.
  const root = box.value.attachShadow({ mode: 'open' })
  sent = text.value
  view = new EditorView({
    root,
    parent: root,
    state: EditorState.create({
      doc: text.value,
      extensions: [
        // Only \n ends a line, so a file is saved with what it had.
        EditorState.lineSeparator.of('\n'),
        EditorView.clipboardInputFilter.of((pasted) => pasted.replace(/\r\n?/g, '\n')),
        EditorView.contentAttributes.of({ 'aria-label': props.label, 'aria-description': 'Press Escape, then Tab, to leave the text.' }),
        EditorView.domEventHandlers({
          // A dropped file is not text to insert here.
          drop: (e) => !!e.dataTransfer?.files.length && (e.preventDefault(), true)
        }),
        EditorView.updateListener.of((u) => {
          if (u.docChanged) text.value = sent = u.state.sliceDoc()
          if (u.docChanged || u.selectionSet) place(u.state)
        }),
        lineNumbers(), highlightActiveLine(), highlightActiveLineGutter(), highlightSpecialChars(), drawSelection(),
        history(), bracketMatching(), indentOnInput(), indentUnit.of(indentOf(text.value)),
        search({ top: true }), highlightSelectionMatches(), syntaxHighlighting(colours), look,
        EditorState.phrases.of(words), languageOf(props.name)?.support() ?? [],
        keymap.of([
          indentWithTab, ...searchKeymap, ...historyKeymap, ...defaultKeymap
        ]),
        wraps.of(wrapping()), locks.of(locking())
      ]
    })
  })
  view.focus()
  place(view.state)
})
watch(text, (now) => {
  if (now !== sent) view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: (sent = now) } })
})
watch(() => props.wrap, () => view.dispatch({ effects: wraps.reconfigure(wrapping()) }))
watch(() => props.readonly, () => view.dispatch({ effects: locks.reconfigure(locking()) }))
onBeforeUnmount(() => view?.destroy())
// Also in the fields of the search. The browser would save the page.
function keys(e) {
  if (!(e.ctrlKey || e.metaKey) || e.altKey || e.shiftKey || e.key.toLowerCase() !== 's') return
  e.preventDefault()
  emit('save')
}
defineExpose({ focus: () => view.focus(), find: () => openSearchPanel(view), goTo: () => gotoLine(view) })
</script>
<template>
  <div ref="box" class="codeEditor" @keydown="keys"></div>
</template>
