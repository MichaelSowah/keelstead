<script>
import {overLimit,limitMessage,size} from './server.js'
function amount(job) {
  const [scale, unit] = job.bytes >= 1000000 ? [1000000, 'MB'] : job.bytes >= 1000 ? [1000, 'KB'] : [1, 'B']
  const format = (n) => (scale === 1 ? Math.floor(n) : Math.round((n * 100) / scale) / 100)
  return format((job.bytes * job.progress) / 100) + ' of ' + format(job.bytes) + ' ' + unit
}
import { defineAsyncComponent, h } from 'vue'
import PickerFolders from './PickerFolders.vue'
import { useDashboard } from './context.js'
export default {
  components: {
    PickerFolders,
    // The editor is large, so it is read with the first file.
    FileText: defineAsyncComponent({
      loader: () => import('./FileText.vue'),
      loadingComponent: () => h('div', { class: 'pad', role: 'status' }, 'Opening the editor…'),
      errorComponent: () => h('div', { class: 'pad red', role: 'alert' }, 'The editor could not be read. Reload this page and open the file again.')
    })
  },
  setup: useDashboard,
  computed: {
    shownFile() {
      return !this.fsUI.picking && this.openFile?.site === this.curr?.id ? this.openFile : null
    },
    pickerRows() {
      return this.fm.list
        .filter((x) => x.kind === 'folder')
        .map((f) => ({ id: f.id, name: f.name, path: this.fm.full(f) }))
    }
  },
  methods: {
    overLimit,limitMessage,size,amount,
    close() {
      this.leaveFile(() => this.$nextTick(() => this.$refs.path?.querySelector('button:not(.treeToggle)')?.focus()))
    },
    visit(id) {
      this.leaveFile(() => this.fm.visit(id))
    },
    pick(e) {
      if(!overLimit(this.curr))this.fm.upload([...e.target.files])
      e.target.value = ''
    }
  }
}
</script>
<template>
  <template v-if="s.page === 'Files & SSH'">
    <p class="banner" v-if="overLimit(curr)">{{limitMessage(curr)}} {{size(curr.diskUsed)}}</p>
    <div v-if="curr.type===3"  class="card pad bottom">
      <h2>Kept folders</h2>
      <p v-if="!curr.ops?.docker">Not connected yet</p>
      <p v-else>{{curr.ops.docker.paths.join(', ') || '—'}}</p>
    </div>
    <div v-if="!fm"  class="card pad bottom">
      <UButton disabled class="btn" variant="link">Upload</UButton> Not connected yet
    </div>
    <div
      v-else
      class="card explorer bottom"
      @dragover.prevent
      @drop.prevent="!shownFile && !overLimit(curr) && fm.upload([...$event.dataTransfer.files])"
    >
      <div v-if="fm.loading" class="pad" role="status">Reading files…</div>
      <div v-if="fm.error" class="pad red" role="alert">{{ fm.error }}</div>
      <div class="pad" v-if="fm.image">
        The code is in your image. Only Uploads can be opened here.
        <UButton variant="link" class="link" v-if="fm.uploadsOff" @click="go('Settings', curr)"
          >Turn on uploads in Settings</UButton
        >
      </div>
      <div class="banner" role="status" v-if="fm.busy">{{ fm.busy }}</div>
      <div v-if="fm.editable && !fsUI.picking && !fm.loading" class="pad between wrap workingCopy">
        <template v-if="fm.working">
          <div class="grow" role="status">
            <strong>Working copy</strong>
            <div>{{ fm.working.text }}</div>
            <div v-if="fm.working.problem" class="red">{{ fm.working.problem }}</div>
          </div>
          <div v-if="fm.working.changed" class="row wrap">
            <UButton variant="link" color="neutral" class="btn" :disabled="!!fm.busy || !!shownFile?.sending" @click="leaveFile(() => fm.discardEdits())">Discard changes</UButton>
            <UButton variant="link" color="neutral" class="primary" :disabled="overLimit(curr) || !!fm.busy || !!fm.working.problem || !!shownFile?.sending" @click="leaveFile(() => fm.publishEdits())">Publish changes</UButton>
          </div>
        </template>
        <template v-else>
          <div class="grow">Visitors get these files. To change them, edit a working copy that visitors do not see.</div>
          <UButton variant="link" color="neutral" class="primary" :loading="fm.starting" :disabled="!!fm.busy || fm.starting" @click="leaveFile(() => fm.startEditing())">Edit files</UButton>
        </template>
      </div>
      <UButton
        v-if="fm.transfers.some((job) => job.state !== 'running')"
        class="link pad"
        variant="link"
        @click="fm.clearFinished()"
        >Clear finished</UButton
      >
      <div class="between wrap pad" v-for="job in fm.transfers" :key="job.id">
        <div class="grow" style="overflow-wrap: anywhere; min-width: 0">
          <strong>{{ job.name }}</strong> ·
          {{ job.state === 'running' ? (job.bytes ? amount(job) : job.progress + '%') : job.state }}
          <div
            v-if="job.state === 'running'"
            role="progressbar"
            :aria-label="job.name"
            :aria-valuenow="job.progress"
            style="height: 5px; background: var(--line)"
          >
            <div style="height: 100%; background: var(--blue)" :style="{ width: job.progress + '%' }"></div>
          </div>
        </div>
        <UButton v-if="job.state === 'running'" class="btn" variant="link" @click="fm.cancel(job.id)"
          >Cancel</UButton
        >
      </div>
      <div class="pickerBar between wrap" v-if="fsUI.picking">
        <div>
          <strong>Choose {{ directory.label.toLowerCase() }}</strong>
          <span class="directoryPath">{{ directory.selected }}</span>
        </div>
        <div class="row wrap">
          <UButton variant="link" color="neutral" class="btn" @click="directory.finish(false)"
            >Cancel</UButton
          >
          <UButton variant="link" color="neutral" class="primary" @click="directory.finish(true)">
            Use this directory
          </UButton>
        </div>
      </div>
      <div class="between bar wrap">
        <div ref="path" class="row path">
          <UButton
            variant="link"
            color="neutral"
            class="ic treeToggle"
            title="Folders"
            aria-label="Folders"
            @click="fsUI.tree = !fsUI.tree"
          >
            <Icon name="panel-left" />
          </UButton>
          <Icon name="hard-drive" />
          <strong>Files</strong>
          <template v-for="x in fm.path(fsUI.dir)">
            <Icon name="chevron-right" :size="14" />
            <UButton variant="link" color="neutral" @click="visit(x.id)">{{ x.name }}</UButton>
          </template>
          <template v-if="shownFile">
            <Icon name="chevron-right" :size="14" />
            <strong class="openName">{{ shownFile.title }}</strong>
            <i v-if="unsaved()" class="notSaved" title="Not saved" />
          </template>
          <span v-if="!shownFile && ['star', 'trash'].includes(fsUI.dir)"
            >/ {{ fsUI.dir === 'star' ? 'Starred' : 'Trash' }}</span
          >
        </div>
        <div v-if="shownFile" class="row wrap controls">
          <UButton variant="link" color="neutral" class="btn" @click="$refs.text?.find()">
            <Icon name="search" />
            Find
          </UButton>
          <UButton variant="link" color="neutral" class="btn" @click="fm.download(shownFile.file)">
            <Icon name="download" />
            Download
          </UButton>
          <UButton variant="link" color="neutral" class="btn" :disabled="!!shownFile.sending" @click="close">Close</UButton>
          <UButton
            v-if="shownFile.editing"
            variant="link"
            color="neutral"
            class="primary"
            :loading="!!shownFile.sending"
            :disabled="!!shownFile.sending"
            @click="saveFile(shownFile)"
            >Save</UButton
          >
        </div>
        <div v-else class="row wrap controls">
          <label class="find">
            <Icon name="search" :size="15" />
            <UInput
              variant="none"
              class="controlField"
              v-model="fsUI.query"
              type="search"
              @input="
                () => {
                  fsUI.checked = []
                  fsUI.limit = 200
                }
              "
              :placeholder="fsUI.picking ? 'Search folders' : 'Search files'"
              :aria-label="fsUI.picking ? 'Search folders' : 'Search files'"
            />
          </label>
          <template v-if="fm.write && !fsUI.picking">
            <input ref="upload" type="file" hidden multiple @change="pick" />
            <UButton variant="link" color="neutral" class="btn" @click="fm.create('folder')">
              <Icon name="folder-plus" />
              New folder
            </UButton>
            <UButton variant="link" color="neutral" class="btn" @click="fm.create('text')">
              <Icon name="file-plus" />
              New file
            </UButton>
            <UButton variant="link" color="neutral" class="primary" :disabled="overLimit(curr)" @click="$refs.upload.click()">
              <Icon name="upload" />
              Upload
            </UButton>
          </template>
        </div>
      </div>
      <div class="readonly" v-if="fm.write && !fsUI.picking && !shownFile">Drop files here or choose Upload.</div>
      <div v-if="fm.truncated && !shownFile" role="status" class="banner">Only the first 10,000 files were searched.</div>
      <div class="browsing">
        <div class="tree" :class="{ expanded: fsUI.tree }">
          <template v-if="!fsUI.picking">
            <h4>Locations</h4>
            <UButton
              variant="link"
              color="neutral"
              v-for="[id, name, icon] in [
                ['star', 'Starred', 'star'],
                ['trash', 'Trash', 'trash-2']
              ]"
              :class="{ treeActive: id === fsUI.dir }"
              @click="visit(id)"
            >
              <Icon :name="icon" :size="16" />
              {{ name }}
            </UButton>
          </template>
          <h4>Site folders</h4>
          <div
            class="node"
            v-for="{ f, depth, branch } in fm.tree"
            :class="[{ treeActive: fsUI.dir === f.id }, 'depth' + Math.min(depth, 3)]"
          >
            <UButton
              variant="link"
              color="neutral"
              v-if="branch"
              class="caret"
              :aria-label="'Toggle ' + f.name"
              @click="fm.toggle(f.id)"
            >
              <Icon :size="14" :name="fsUI.expanded.includes(f.id) ? 'chevron-down' : 'chevron-right'" />
            </UButton>
            <span class="caret" v-else></span>
            <UButton variant="link" color="neutral" class="grow" @click="visit(f.id)">
              <Icon :size="16" :name="fsUI.dir === f.id ? 'folder-open' : 'folder'" />
              <span>{{ f.name }}</span>
              <Icon v-if="fm.locked(f)" title="Belongs to this version." name="lock" :size="12" />
            </UButton>
          </div>
        </div>
        <div class="pane">
          <PickerFolders
            v-if="fsUI.picking"
            :location="fsUI.dir"
            :parent="fm.dir?.parent"
            :query="fsUI.query"
            :rows="pickerRows"
            @visit="fm.visit($event)"
          />
          <FileText v-else-if="shownFile" :key="shownFile.file.id" ref="text" />
          <template v-else>
            <div v-if="fsUI.dir === 'trash'" class="between wrap readonly">
              Files stay here for 30 days.<UButton
                variant="link"
                class="red"
                :disabled="!fm.list.length || !!fm.busy"
                @click="fm.erase()"
                >Empty trash</UButton
              >
            </div>
            <div v-if="fsUI.dir === 'star'" class="readonly">
              Starred files are remembered by this browser only.
            </div>
            <div v-if="fm.dir && fm.locked(fm.dir)" class="readonly row">
              <Icon name="lock" :size="15" />
              Belongs to this version. Read-only release r{{ curr.rev }}.
              {{ fm.working ? 'Change the files in Working copy.' : fm.editable ? 'Choose Edit files to change them.' : 'Deploy a new build to change these files.' }}
            </div>
            <div v-if="fm.picked.length" class="batch row wrap">
              <strong>{{ fm.picked.length }} selected</strong>
              <UButton variant="link" color="neutral" @click="fsUI.checked = []">Clear</UButton>
              <UButton
                variant="link"
                color="neutral"
                v-if="fsUI.dir === 'trash'"
                @click="fm.restore()"
                :disabled="!!fm.busy"
              >
                Restore
              </UButton>
              <template v-else>
                <UButton
                  variant="link"
                  color="neutral"
                  :disabled="!!fm.busy || !fm.places.length"
                  @click="fm.transfer(true)"
                  >Copy</UButton
                >
                <UButton
                  variant="link"
                  color="neutral"
                  :disabled="!!fm.busy || !fm.places.length"
                  @click="fm.compress()"
                  >Compress</UButton
                >
                <template v-if="fm.modifiable">
                  <UButton variant="link" color="neutral" @click="fm.transfer(false)">Move</UButton>
                  <UButton variant="link" color="neutral" @click="fm.changeMode()">Permissions</UButton>
                  <UButton variant="link" color="neutral" class="red" @click="fm.trash()"
                    >Move to trash</UButton
                  >
                </template>
              </template>
            </div>
            <div class="fileRow fileHead">
              <UCheckbox
                aria-label="Select all"
                :disabled="!fm.list.length"
                :model-value="fm.picked.length > 0 && fm.picked.length === fm.list.filter(x=>x.kind!=='special').length"
                @update:model-value="fm.all"
              />
              <UButton
                variant="link"
                color="neutral"
                v-for="[k, name] in [
                  ['name', 'Name'],
                  ['', 'Owner'],
                  ['', 'Permissions'],
                  ['size', 'Size'],
                  ['age', 'Modified']
                ]"
                :disabled="!k || fm.fixedOrder"
                @click="fm.sort(k)"
              >
                {{ name }}
                <Icon v-if="k === fsUI.sort && !fm.fixedOrder" :name="fsUI.desc ? 'arrow-down' : 'arrow-up'" :size="13" />
              </UButton>
              <span></span>
            </div>
            <div
              class="fileRow entry"
              :data-renaming="editing?.key === 'rename' + f.id"
              v-for="f in fm.list"
              :key="f.id"
              :class="{ picked: fsUI.checked.includes(f.id) }"
              @contextmenu.prevent="f.kind !== 'special' && fm.actions(f).length && fm.options(f)"
            >
              <UCheckbox
                :disabled="f.kind === 'special'"
                :aria-label="'Select ' + f.name"
                :model-value="fsUI.checked.includes(f.id)"
                @update:model-value="
                  fsUI.checked = $event ? [...fsUI.checked, f.id] : fsUI.checked.filter((x) => x !== f.id)
                "
              />
              <form
                v-if="editing?.key === 'rename' + f.id"
                class="row renamer"
                @submit.prevent="saveEdit"
                @keydown.esc.stop="editing = null"
              >
                <div class="grow">
                  <UInput
                    class="ksInput"
                    aria-label="File name"
                    v-model="editing.values.Name"
                    autofocus
                    required
                  />
                  <small class="red" v-if="editing.error">{{ editing.error }}</small>
                </div>
                <UButton type="submit" aria-label="Save name" title="Save name"
                  ><Icon name="check"
                /></UButton>
                <UButton
                  type="button"
                  aria-label="Cancel rename"
                  title="Cancel rename"
                  @click="editing = null"
                >
                  <Icon name="x" />
                </UButton>
              </form>
              <UButton
                variant="link"
                color="neutral"
                v-else
                class="filename"
                :disabled="f.kind === 'special'"
                @click="fm.view(f)"
              >
                <Icon :name="fm.icon(f)" :class="'fi ' + f.kind" :size="19" />
                <span>
                  {{ f.name }}
                  <small v-if="f.trash">{{ f.oldPath }} · Deletes {{ f.expiresAt }} UTC</small
                  ><small v-else-if="f.kind === 'special'">Special file · Cannot open</small
                  ><small v-else-if="!fm.dir || fsUI.query">{{ fm.where(f) }}</small>
                </span>
                <Icon v-if="f.star" class="fav" name="star" :size="14" />
              </UButton>
              <span>{{ f.trash ? '' : fm.owner(f) }}</span>
              <span class="mono">{{ fm.mode(f) }}</span>
              <span>{{ fm.size(f) }}</span>
              <span>{{ fm.age(f) }}</span>
              <UDropdownMenu
                v-if="f.kind !== 'special' && fm.actions(f).length"
                :items="fileActions(f)"
                :content="{ align: 'end', sideOffset: 4 }"
                :ui="{ content: 'ksMenu' }"
              >
                <UButton variant="link" color="neutral" class="ic" :aria-label="'Actions for ' + f.name">
                  <Icon name="ellipsis" />
                </UButton>
              </UDropdownMenu>
            </div>
            <div class="empty" v-if="!fm.list.length && !fm.loading">
              {{
                fsUI.query
                  ? 'No matching files or folders.'
                  : fsUI.dir === 'star'
                    ? 'Star a file from its actions menu.'
                    : fsUI.dir === 'trash'
                      ? 'Trash is empty.'
                      : 'This folder is empty.'
              }}
            </div>
            <div class="filefoot between">
              <span v-if="fm.more">Showing the first {{ fm.list.length }} items</span>
              <span v-else>{{ fm.list.length }} {{ fm.list.length === 1 ? 'item' : 'items' }}</span>
              <span v-if="!fm.loading">
                {{
                  fm.write && fm.working
                    ? 'Working copy · Not in backups'
                    : fm.write
                    ? 'Persistent storage · Kept across deployments'
                    : fm.dir
                      ? 'Read only'
                      : 'All site folders'
                }}
              </span>
            </div>
          </template>
          <UButton v-if="fm.more && !shownFile" variant="link" class="link" @click="fsUI.limit += 200">Show more</UButton>
        </div>
      </div>
    </div>
  </template>
</template>
