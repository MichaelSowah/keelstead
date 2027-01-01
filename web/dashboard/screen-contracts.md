# Dashboard screen handoff

Components live here. Only the review build installs the in-memory adapters in
`review/`. In a connected console, supply the same state and callbacks for each
feature. Keep secrets out of progress, errors and persisted state. The sample
actions never open a network connection.

## v0.4.3

| Screen | Component and data | Events or callbacks |
| --- | --- | --- |
| 1 | AuthPage takes twoFactor, failure, busy and retryAfter (remaining seconds). Dashboard reads access.warning. | submit sends password, email and optional code in the installed console. The sample omits the password. The warning opens password or dismisses. |
| 2 | SettingsPanels and DashboardHeader read access.enabled and since. AccessDialog uses dialog.kind, busy, error, done, key, otpauth, serverTime, seconds, names and command. | action opens a dialog. submit(kind, fields) sends enable with password, verify with code or disable with both. close discards the dialog. Dashboard forwards a qr slot for the SVG. |
| 3 | RegistryPanel takes enabled, loading, rows, busy and error. Each row has id, registry, owner, username, createdAt, lastCheck and sites (names). | action(kind, row) opens add, replace, remove or sites. AccessDialog submits registry, owner, username, token, password and code for writes, with id for replace or remove. |
| 4 | ImageAccess takes info with status, registry, owner and row. Null means public. | action opens registry, enable, add or replace without navigating away. |
| 5 | RuntimeSettings takes rows keyed by port, healthPath, memory and grace with active, saved, editable and reason. Also php, workers, scheduler, variables (some are saved and wait for a restart), free (MiB), extra, blocked, loading, busy, error and done. | edit clears prior feedback. save emits restart and changed values only. |
| 6 | ServingFields takes active, changes, proxy and disabled. DeployUpdate and DashboardDialogs supply these from the draft. | change emits only modified port and healthPath. The review groups these under serving. Spread these fields onto the real action. |
| 7 | Release details and existing confirmation facts use port, healthPath and ranWith (memory, grace). servingChanges builds the comparison rows. | Existing rollback and promote confirmations keep their actions. No new request. |

Review examples include code 123456, a used code 111111, clock error 222222,
a private image such as ghcr.io/acme/site:latest and the failed path /missing.
QR rendering, actual code verification and registry checks belong to the connected
console. There, Change memory on Deployments stays for servers before inventory 31.

## v0.4.4

The review supplies site operations through `site.ops`. Supply loading, busy,
error and done where applicable. Only the review adapter should set `sample`.
Times are UTC. Command limits are in minutes, worker drains in seconds.

| Screen | Component and data | Events or callbacks |
| --- | --- | --- |
| 8. Domains | Domains takes privateSite and a model with rows, DNS answers keyed by name in dns, and changesURL. Rows have name, main, mode, dns, source, issuer, expiresAt, status and fingerprint. | lookup(names), action(kind, fields) and close. Add, edit, remove, main and automatic use names, mode and password when required. |
| 9. Certificates | CertificateFields takes rows, the optional row to replace, busy and review with issuer, validFrom, expiresAt, fingerprint, covered, missing, trusted and planDigest. | check sends names, all, key, certificate and chain. The key clears on submission. install sends names, planDigest and password. Domains forwards both actions and handles reset and automatic HTTPS. |
| 10. Routing | Routing takes site and a model with draft, number, saving, refresh, lines(document), history (active first, then prior id, when, label and data) and error with code, area, row and field. | save(document, number) includes loading history as a draft. apply(number) publishes it. load requests the newer draft. Update refresh when replacing the draft. domains and logs navigate. |
| 11. Commands | Commands takes noDatabase and a model with set, approved, migration, commands and optional inspect(program). CommandFields and CommandInput use text, words, limit and missing. | edit and save with set, migration or null, commands and password. The nested fields emit update:modelValue. Saving does not run a command. |
| 12. Deployment | CreateSite reads draft.commandSet. DeployUpdate gives DeployCommands the commands, approved flag, backup choice, the name of the database that the commands get (empty for none) and whether the site has a listed database. CommandResults reads result.commands with state, position, migration, words, text, exitCode, duration and output, plus creating, backupID and ci_skipped_commands on the result. | DeployCommands emits include(index, checked), backup(checked) and review to open Deployments → Commands. The flow carries the choices and set into deploy. submit and deploy take a password when required. CommandResults emits backup to open the backup. |
| 13. Cron jobs | CronJobs takes scheduler, paused and model.rows with id, name, template, expression, command, on, next, running, paused and runs. Supply the last 50 runs and the cron source in SiteLogs. | action(kind, fields) for add, edit, remove, run, stop, pause or resume, plus close. Add and edit include the schedule, command, on switch and password. |
| 14. Workers | WorkerDialog takes model.row for edits with Group, Replicas, Timeout, Command, definitionId, queues and hidden. Omit the row to create a group. | close and save with group, replicas, drainSeconds and definitionId. Laravel adds queues. Own command adds command and password. |

### Review behaviour and connection notes

- DNS, certificate checks, program availability, command output and job histories
  are simulated. Use names starting with `missing.`, `proxy.` or `waiting.` to
  exercise domain states. Enter `origin` as the sample certificate for the trust
  warning, or a refusal code such as `key_mismatch` for an error.
- Routing drafts last only for the review session. Replace the illustrative
  Caddyfile lines with the server's rendering and supply draft numbers and history.
- Add site asks for the password when saving commands, as required by the plan.
  Deploy update reuses approval except after a failed or unknown migration.
  The review simulates execution. Supply masked output from the server.
- Schedule previews and word splitting are local feedback. The server still needs
  to validate the submitted values and supply actual runs and job states.

### In the live console

- `locked` is a sentence that closes a screen, such as the inventory upgrade.
  Everything stays visible. It names only the next step of the upgrade. `ownNote` closes only the own command of a worker.
- The server's review of a new main domain says `movesAddress`. It fills `changesURL`.
- Commands has one more state: `approved` is false after a restore, and saving
  again approves the set. DeployUpdate also takes
  `canSave` and `commandNote` for the link to the saved commands.
- CronJobs sends one more action, `runs`, when the runs of a job open. Rows also
  have `approved`, `failing` and `waiting` (the id of a run that has not started).
  `clockBackUntil` says when jobs start again after the server's clock went back.
- A run or a result has `outputCut` when only the last part was kept.
- Output is text. An unknown reason or refusal shows a general sentence.

## v0.4.5

The connected console supplies the project adapter in place of the review's
`review/projects.js`. The optional `s.projects` handles shared dialogs and
server lists. Pass busy, loading, done and error with each applicable model.

| Screen | Component and data | Events or callbacks |
| --- | --- | --- |
| 1 | CreateSite, RepositoryFields and ProjectFiles take form.source, repository, branch, projectFolder, file, version and model.upload with sent, size and state, plus privateMissing. | upload(File) starts and upload() resumes. cancelUpload, check, reset, addToken. The review uses only the file name and size. |
| 2 | FileCheck takes model.step, busy, stopped, error (code and context) and result with commit or file, bytes, count, vendor, packages, migrations, notices, starts and suggestions. | stop, addVariables(names), addToken(kind, name, only). Check again uses the same check callback. |
| 3 | WritableFolders takes root, modelValue rows (path, kind, leaveOut, bytes, used, public) and model.unused in Settings. | update:modelValue in Add site. save(rows), deleteData({path, password}) and close in Settings. |
| 4 | CommandFields, CommandList, Commands and CommandResults add fileCommands to the saved set. Execution rows are marked fileCommand and appear before migration and data commands. | update:modelValue and save on the existing form, with one password. File commands are required on deployment. |
| 5 | DeployUpdate uses plan.project, form.commit, commits, checked, refresh state, result and the existing command and backup plan. The history uses release.commit, file and kept. | refresh plus screen 1 and 2 events, flow.deploy and clone with prepared files. ProjectDialogs uses recovery.output and empty() for file_command_failed. |
| 6 | ReleaseSource takes project.source, repository, branch, projectFolder and model with edit(), done and error. | edit, save with source fields and password. |
| 7 | RuntimeSettings and Dashboard use project, version and newerImage (from, to). ProjectDialogs uses versionDialog.form and model with screen 2. | version opens the form. check, stop, apply(stage, {prepared}) for Deploy or Try in staging. |
| 8 | AccessSecrets takes enabled, github and composer rows, plus dialog with kind, action, row and error. | open, enable, close, submit(kind, action, fields). Fields contain id, owner or host, optional username and token, password and code. |
| 9 | PhpRuntimes takes rows with version, supportUntil, imageDate, sites and state plus the available site choices. | install(version), use(siteId, version). |

All project forms can receive locked (a sentence) and lockCommand (optional).
Keep the existing Runtimes table when the projects adapter is missing. Use
ISO 8601 UTC for commit.at, retryAt, lastCheck and checked. Limits and measured
sizes are bytes, durations are seconds. FileCheck uses result.notices keyed by
notice name. suggestions.folders and suggestions.fileCommands apply to any
preset. upload.error belongs to the transfer. The prepared field in submit,
deploy, apply and the final clone argument is result.id. For missing variables,
call project.addVariables(names) or projects.addVariables(site, names).

Keep versionDialog.model while checking. busy covers the check, applying
covers the switch and applyError explains a refused switch. A recovery job
can reopen RollbackRecovery with output, busy, error and done. Its empty
event is the confirmation. AccessSecrets supplies onlyHost: true for a
downloads-only Composer entry. Release history passes the old release as
deploy(site, release) to select a commit or ask for a replacement ZIP.

The plan uses 100 MiB for the ZIP cap and PHP 8.5 by default. File commands
rebuild missing or changed caches. A rollback can reuse existing folders.
File scenarios in Design review simulate refusals, loss of connection, changed
settings and rollback failure. Use a repository containing “private” for the
token path, code 123456 and test credentials only. No archive is read, no
command is run and no token is stored.

Since v0.4.6 `result.starts` has the folders with an index.php (`folders`,
`levels`) for a new site, or nothing if the server does not know. ProjectFiles
compares it with form.root and gives FileCheck the sentence in `warning`. The
page of a stopped setup reads `filesFrom` of the job for its list.

The connected console fills these models in `web/src/live/`: setup.js and
files.js (screens 1, 2, 4), siteFiles.js (3, 6), updates.js with updateFiles.js
(5), projects.js (8), php.js (7, 9), recovery.js (rollback), staging.js and
folderCopy.js (staging). These go beyond the table:

- A command row can have `finished`. The form then names a data command that
  already ended well with this version before it runs it again.
- `a.ops.folders.root` is the root folder that the server names.
- A backup row can have `kept`, lines of text with details, for files of
  writable folders that were not saved or changed while they were saved.
  A retired site has `kept` with the paths of its folders that still have data.

## v0.4.6

The review adapter lives in `review/ci.js` and `review/php.js`. Site 101
has files, a key installed by hand, a skipped command list and staging with
different PHP limits. Site 102 has a stopped key, a waiting key whose private
half is gone and a failed migration. Site 104 shows completed commands. Site
105 shows PHP settings controlled by the image.

| Screen | Component and data | Events or callbacks |
| --- | --- | --- |
| 10 | CiDeployment opens CiSetup with `curr.ci` keyed by `curr.id`. The page supplies kind (files or image), host, port, keys, values (name, kind, value), workflow, workflowPath, localCommand, upgradeCommand, runCommands, lastUse, reason, manual, loading, busy, error, done and created (the accepted key ID). Keys have id, name, fingerprint, state, reason, manual, endsAt, lastUse, install and remove. | makeKey and addKey emit {name, publicKey} and a failure callback. discard, stop and allow carry a key. setAddress sends {host, port} on blur or Enter. setRunCommands sends a boolean. close returns to Deployments. guard supplies the navigation check. |
| 11 | CiAccess takes sites for the site picker and a separate `keys` list from `s.ci.keys`. Each key includes siteId and siteName. The server model supplies loading, busy and error. The Integrations link opens Server → Settings → CI access. | open(site), stop(site, key), allow(site, key) and discard(site, key). Add opens the same setup for the selected site. |
| 12 | RuntimeSettings passes `curr.ops.php` as phpModel to PhpSettings. rows has threads, scriptMemory, executionTime, inputTime, inputVars, uploadLimit, postLimit, opcache and directives. Each row supplies active, editable, reason, kind and applicable unit, min and max. The model provides allowed (name, kind, min, max, unit and options), serverMemory, opcacheMemory, tmpMemory, siteMemory, routePath, routeLimitBytes (null for no limit), loading, busy, error and done. | edit, editing(boolean), save(values) and routing. RuntimeSettings forwards editPhp and savePhp to `curr.ops.php.edit()` and `save(values)`. routing opens the site's Routing page. Pass `phpReview: phpFacts(site, target.phpSettings)` to the confirmation for rollback and promotion. PhpReview renders changes and memory (text and over) using today's site limit. |
| 13 | Release history uses release.ci. CommandResults reads keyName, optional commit, ci_skipped_commands, commands, reason and backupID on the site, job or release. | switch opens CI at the command permission. migration opens Migrations. backup opens the site's backups. |

### Adapter for the connected console

- The site route `#/site/<id>/deployments/ci` sets `s.ci.page` to true. The optional
  suffix `/commands` sets `s.ci.focus` to true to focus the command switch.
  `s.ci.open(site, focus = false)` chooses this route. Clear page and focus on exit.
- `s.ci.generate()` returns {privateKey, publicKey} or a promise of that pair.
  A missing generator, a generation error or page `manual: true` offers the local
  command. Key `manual: true` means the operator already has the private half
  and can still see the install command on a later visit.
- `s.ci.create(site, {name, publicKey}, manual = false)` sets busy until it
  supplies created and the matching key in keys, or error on refusal. A rejected
  promise or false also restores the form. The private half stays in CiSetup.
  The model may be replaced on refresh. Use ISO 8601 UTC for lastUse and endsAt.
- `s.ci.setAddress(site, {host, port})` refreshes the host, numeric port and
  values together. Copy stays disabled while the edited address differs.
  `s.ci.discard(site, key)` removes a waiting key.
- `s.ci.confirm(site, action, key?)` opens `s.ci.dialog` using
  `ciDialog(action, key)` for title, submit, text and password. Add site
  (display name), busy, error, done and `send({password?})`. CiConfirm emits
  submit and close. On close set dialog to null. Allow and enable require a
  password. Stop and disable require confirmation only.
- CiSetup registers `s.ci.beforeLeave(next)` while mounted. Call it before
  leaving the route, including browser history navigation. When it returns
  true, keep the current view until the user confirms and it calls next.
  A tab close or reload uses the browser's own confirmation.
- Each model can supply locked (a sentence) and optional lockCommand. PHP
  directive entries are {name, value}. A switch takes a boolean, a number
  takes an integer in the specified unit, and a text or choice takes a string.
  POST limits are in MiB. Routing supplies the path and its byte limit.

The browser generator is an injected function. The review returns a **nonworking**
example pair. The private example lives only in CiSetup until hidden or the
view closes. For integration, supply a browser-side OpenSSH generator and
refresh key state from the server. The review simulates installation after
5.5 seconds. CI scenarios can keep a key waiting or show the manual fallback.
No SSH action runs. The example workflow downloads locally and contains no
credential. The install, remove and upgrade strings are illustrative. Supply
the definitive commands and workflow with the connected model.

The approved plan keeps file commands running even when CI data commands
are off. Only pushes that run data commands need the corresponding backup.
PHP size limits use MiB. The review uses the browser time zone list plus UTC.
The connected server should supply PHP's exact list. PHP settings have their
own save and restart form in Runtime so the general Save for later action
cannot defer them.

The connected console fills these models in `web/src/live/`: ci.js (screens 10
and 11, the route and the question before leaving), sshKey.ts (the browser
generator), phpSettings.js (12) and siteFiles.js (the reason of a failed file
check). source.js and commandResults.ts give jobs and releases of CI (13). The
sentences for every reason are in `web/src/ciMessages.ts`, in step with the
table in [CI-CD.md](../../docs/CI-CD.md#what-the-page-says). These go beyond
the table:

- `curr.ci.repository` has a second values, workflow and workflowPath, for
  **Repository secrets**. The first form is for **GitHub environment
  (recommended)**, with its name in `environment`. `branch` is the branch that
  deploys, or empty for the default branch. `settings` has the two pages at
  GitHub, if the repository of the site is known.
- `workflowReason` replaces a workflow that cannot be written. `files` are the
  files that an image needs beside the workflow. `ssh` is why the server takes
  no new key now. The keys that work stay.
- `last` is what CI sent last: state (running, done or failed), keyName (empty
  if the key has no name), commit, sentAt, message, code, why, command, noBackup and jobId. `check` is the refusal of the
  file check, for fileRefusal. CiPush shows them on the page of CI, in
  CommandResults, and in Deployments if the push never became a job.
- `noBackup` is the sentence of a staging copy, which gets no backup. It
  replaces the one about backups at the switch and in its confirmation.
- `addressError` is the refusal of a new address. What was typed stays.
- `makeKey` and `addKey` come with a callback for a key that was not added. It
  gets `'unknown'` if the server can have the key, `'known'` if it had it before
  and it waits no longer, or `false`. After `'unknown'` the component keeps the
  private key and sends the same key again.
- `stale` says that the page can be old, because several reads failed.
- A model of PHP settings can have `note`, why there are no values to edit: a
  finished image, no version online yet, or a failed read.
- DeploymentDialog and ApplicationDialog show PhpReview for every rollback and
  promotion. For other reviews they show it only if the settings change or the
  threads can use more than the limit.

## v0.4.7

For site forms the model is on `curr.ops` unless noted. `loading` and
`readError` describe the read. Suppress stale controls and empty messages
until the read succeeds. `busy`, `error` and `done` describe the write.
`locked` gives the reason for a version restriction and `lockCommand` is
optional. Clear previous feedback when a new operation starts. All times
are UTC. Send passwords only with the action that needs them.

| Screen | Component and data | Events or callbacks |
| --- | --- | --- |
| 1. Traffic restrictions | TrafficRestrictions reads `traffic.saved` with basic, names, paths, cloudflare, filter and exceptions. Also https, private, staging, domains (name, proxied) and bots. CloudflareReview reads `s.cloudflare` with changed, added and removed. | save sends settings, replace (names), passwords (name and password for each new or replaced login) and optional operator password. routing opens Routing. apply sends your password for added networks. Set changed to false after applying. |
| 2. IP and bot rules | TrafficRules reads `trafficRules.rows` with id, type, match and action. Also staging and private. | save and remove send the rule with an optional password. A new rule has no id. Check address families separately. |
| 3. Files | FileManager reads fm and fsUI. Items carry id, parent, name, kind, mode, size, age, star and any trash metadata (oldPath, expiresAt). The view uses tree, list, more, truncated, busy, write, image, uploadsOff and transfers (id, name, bytes, progress in percent, state). | visit, sort, create, rename, changeMode, transfer, compress, extract, trash, erase, restore, upload, download, cancel and clearFinished. See the file dialog contract below. |
| 4. Browse directory | DomainSettings uses directory.browseReason, browseAttrs and selected. CreateSite passes the current root and checked project result.directories to BrowseDirectory. PickerFolders displays immediate folders or search results and emits visit(id). | directory.browse() opens Release, finish(select) returns to Settings. BrowseDirectory emits select(path) for Add site. Neither saves a deployment. Use a dot for the root. |
| 5. SFTP | SftpAccounts reads sftp.rows (username, label, fingerprint, home, lastUsed, on), suggested, first, homes, host, port, server fingerprint and nameError. generate() returns a publicKey and a privateKey in the browser. | reset clears feedback. save sends action, username and, for account edits, home, label and publicKey. Password required for Add account, Turn on and key changes. Turn off and Remove end open connections. |
| 6. Logs | SiteLogs reads logs.sources (days by source, zero when off), progress, total, readError and export feedback. Routing uses errorLogs for availability, errors for the switch and errorKeep for retention. | read({source,day,search}) selects rows for display. day is a UTC day offset, zero today. start adds format (Text or JSON). cancel saves nothing. reset clears the previous result. Routing uses its existing save and apply events. |
| 7. Cache | CachePolicy reads cache.saved (engine, lifetime, excluded and command), container, staging and output. CommandInput takes text, words and limit. Routing uses cachePolicy for availability and cache for the rule on other responses. | reset clears feedback. save submits the policy. purge({scope:'all'}) runs the saved command. Return output independently of done or error. |
| 8. Backup schedules | BackupSchedules reads schedule on the site or s.schedule on the server. Supply scope, destinations, saved (null if absent), stats (lastBytes or null, freeBytes, count, scheduled, capacity), locked and lockCommand. | reset clears feedback. save sends frequency, minute, time, weekday, retention in days (0 for Manual), destination, status and password when required. Remove sends remove:true and password, even for an inactive schedule. |
| 9. Set up CI | CiSetup groups values by kind at the selected place. IMAGE_REPOSITORY_ names always belong to repository variables. | Existing copy, key and address actions are unchanged. |
| 10. Tokens | RegistryPanel, AccessDialog, AccessSecrets and ImageAccess use enabled to choose the code field or TokenWarning. savedTokens also covers GitHub and Composer. | Keep the existing open, action, enable, close and submit handlers. Include code only if enabled. Turning off two-factor login leaves saved tokens usable. |

### Files and secrets

- List 200 entries at a time. Closing a conflict dialog calls choose('Skip', false).
  An explicit Replace, Keep both or Skip can also set the flag for the rest of the batch.
- The editor calls save({content, original, asCopy}) and waits for a promise.
  Only {saved:true} closes the editor. A refusal returns {error} with optional
  conflict:true. reload keeps the draft while showing the newer file. Use
  the same save callback for a copy. The review compares the original text.
  The connected adapter can keep a revision token for this check.
- On SFTP submission discard the private key immediately. Keep the public key
  in the form until success or cancellation. The review generator produces
  unusable example keys. Never send a private key or return a saved password.
- A locked schedule still allows Daily and Manual. New times start empty.
  The space and count checks include the incoming backup before pruning.
  Only backups carrying that schedule's identifier count toward its retention.

## Node.js · v0.5.1

- Enable the Add site card with `flow.nodeReady`. Files use the existing project
  upload and check events. The draft has type 5, version and startCommand.
  A Docker image supplies its own version and command.
- A check can return suggestions.version, suggestions.startCommand, suggestions.folders,
  npmStart, pack and notices.styles_missing. If supplied, startFiles lists valid entry
  files. Refusals include packages_missing, start_missing, too_large and wrong_platform
  with packages of {name, platform}.
- Runtime settings use project.startCommand, ops.start and projects.nodeRuntimes.
  The start form calls reset and save({startCommand, password}). Version changes
  use the PHP dialog with a versions list. An update reads plan.version,
  plan.project.form.startCommand and the prepared ID. An edited start command
  requires the password for deploy or staging.
- For CI from files, pack is a list of paths. The environment and repository
  forms each supply previewWorkflow(paths) for the displayed and downloaded YAML.
  Editing this list never updates the site.


## Static sites · v0.5.2

- Enable the live card with flow.staticReady. Type 2 uses the shared repository,
  ZIP and access fields. Everyone is the default. A private request has an
  address instead of a domain.
- A successful check returns publicFolders of {path, htmlFiles, spa, digest}.
  Choose one explicitly if several exist. Notices include left_out, source_maps,
  missing_scripts, possible_secret and localhost. The review uses static_project
  and static_program refusals.
- Deploy uses the selected public folder and SPA choice. Show the versions that
  will lose their files before deploying. The sample calculates these from
  distinct digests and excludes pinned versions. The server must decide the
  actual list. Removed versions have kept=false.
- Runtime settings take ops.staticSettings.current (htmlFiles, indexFile, spa,
  notFound), loading, readError, error, busy and done. Edit resets the state.
  Save sends {indexFile, spa, notFound} once. An empty notFound means None.
- Static CI uses outputFolder and previewWorkflow([path]) for each GitHub
  destination. There is no command switch. The tab is called Files & SSH, as for
  the other types, with the SFTP panel. A staging copy has no panel.
- Files & SSH edits a working copy. fm.editable means that the site can have
  one, and fm.working (text, changed, problem) that it has one.
  fm.startEditing(), fm.publishEdits() and fm.discardEdits() act on it.
  Publishing opens Deploy update with source 'working', which has no ZIP field.

## Python · v0.6.1

1. **Add site** uses type 6 and the shared project, database, commands and
   access forms. Set flow.pythonReady when connected. Otherwise flow.pythonNote
   explains why the choice is disabled, with “Not connected yet” as the fallback.
   Sources are git, files or image. Files take version (default 3.14),
   startCommand and packageGroups (comma-separated in the draft, an array
   in the review). Setup passes
   pythonVersion, startCommand and packageGroups only for files. The check
   and create events use the existing check and prepared ID flow. PORT, HOST,
   UVICORN_HOST and UVICORN_PORT are managed only for files.
2. **Check files** uses the usual upload, cancel, stop and check events.
   Results add framework, version, modules, startFiles and suggestions.
   For installed packages return packageList and packages (count). When the
   packages came with the files, return vendor=true and omit packageList.
   Suggestions include version, startCommand, folders and pythonPath.
   `suggestions.migration` is a string and `suggestions.fileCommands` is
   a list of `{text, limit}`. If a check selects a version, return identity
   from fileIdentity for that version. Changing the groups or version
   requires a fresh check.
   Notices are unpinned, allowed_hosts, debug and sqlite. Errors include
   package_list_missing (optional command), wheel_missing and outside_pypi
   (packages with name and optional alternative), python_required (version)
   and module_missing. For wrong_platform return `packages: [{name, platform}]`.
   Other refusals are no_python_image, python_upgrade and program_setting.
   Pass type 6 to fileRefusal for Python start commands and writable_modules
   (python_packages). Node.js keeps its node_modules message.
3. **Settings, updates and Runtimes** use project.startCommand, ops.start
   (reset and save with startCommand and password), newerImage, versionDialog,
   ops.source and projects.pythonRuntimes (install and use) like Node.js or PHP.
   If projects.pythonRuntimes is absent the Python controls stay disabled.
   Keep project.modules (import names) and project.startFiles (relative script
   paths) with the selected release for start command checks, including after
   promotion or rollback. Build settings edits the repository under Settings.
   In Deploy update, set `form.type` to 6 on `plan.project.form` and pass
   `form.packageGroups` as a comma-separated string, as in Add site.
   The result includes changedPackages as a count. A changed start command
   needs confirmation.
4. **CI** takes kind=files and python=true, plus workflow and workflowPath
   for each key destination. The workflow packs python_packages. No pack
   fields are sent. Key, command approval and download actions are unchanged.

Review samples use the repository or ZIP name. Django is the default.
Try fastapi315, flask313, debug-sqlite, unpinned, pylock, poetry, pipenv,
compile, missing-start or outside-pypi. Upload vendor.zip for packages sent
with the files or wrong-platform.zip for incompatible packages. These are
simulated checks only.

## Go · v0.6.1

5. **Add site** uses type 1 and flow.goReady. While unavailable, show
   flow.goNote or “Not connected yet”. The checked ZIP uses the
   shared project and start command form. The server supplies flow.arch
   (amd64 or arm64) for the commands. There is no version input. Files
   submit preparedId and startCommand. PORT and HOST are managed for files
   only. GOMEMLIMIT can be overridden. Image sites keep their database names.
6. **Check files** receives programs with path, version, arch, mainPackage
   and optional unsupported (the unsupported version series). Empty version
   means the program was made with another language. Display — for its
   version. Return suggestions.startCommand for one program. With several,
   require a choice. ProgramStart emits
   update:modelValue with the command. All program paths are protected from
   writable folders. Errors include wrong_platform (program, platform, command),
   program_missing and libc_missing (program). Other refusals are
   no_go_image, go_upgrade and program_setting. Pass type 1 to fileRefusal
   for Go examples.
7. **Settings and updates** take project.programs, project.startCommand,
   version and ops.start. ProgramRuntime emits reset and save with startCommand
   and password. Version comes from the selected program. Deploy and staging
   use the shared prepared result and review. Deploy update uses
   `plan.project.form.type` (1) for files. Image sites always show the
   disabled Runtime version row with “Set by the image”. Set programRuntime on new
   image sites to show the two disabled rows. Existing image sites keep
   their settings and CI views.
8. **CI** for files takes mainPackage and previewWorkflow(paths, mainPackage)
   on both destinations. Paths are the optional extra files, one per line.
   Editing these fields changes only the displayed and downloadable workflow.
   CI key and command events are unchanged.

The review uses ARM64. A ZIP named multi.zip offers a choice. Try macos.zip,
windows.zip, other-cpu.zip, empty.zip, libc.zip, rust.zip, old.zip or update.zip
to exercise the other states. File contents stay on the computer.

### WordPress

- CreateSite uses source `wordpress`, wpTitle, wpAdmin, wpEmail, multi, wpMode and wpLanguage. Gate with wordpressReady. The language options in `flow.wpLanguages` are `{label, value}` pairs. Default to `{label: 'English', value: 'en_US'}` and keep only the code in `wpLanguage`. WordPress and WooCommerce projects use `wordpressFolders()` to keep `wp-content/uploads`. New WordPress omits commands and variables via `submissionDraft(form)` while preserving them for other sources.
- AdministratorPassword keeps the password in an unnamed input and exposes `value()` and `clear()` for creation, Continue and reset. CreateSite passes `adminPassword` to `flow.submit` alongside `password` and `prepared` when applicable. Resolve with `true` or `{accepted:true}` or advance to progress on acceptance. WordPressPanel emits `action` with `'password', {password, adminPassword}` and clears on `model.done`. Both forms keep the administrator password on refusal and clear it on acceptance or close. Never include it in a draft, site, result or history entry.
- FileCheck accepts wpConfig.reads (an array of variable names) and wpConfig.hasPassword (a boolean). Don't send source text or values to the browser.
- WordPressPanel consumes site.wp (project, mode, automatic, version, next, checked, changed, Title, Administrator, Email, Multisite, Plugins and Themes) and a model `site.ops.wordpress` with `loading`, `readError`, changes, busy, done and error. It emits action, queue, open, review, stage, reset, remove and activate. Project code stays read-only. Overview login remains disabled.
- WordPressPackages takes group, version, php, staging and model (results, busy, error, uploadError). It emits back, search, choose and upload. WordPressUpdate takes the queued changes and emits back, apply, stage, remove and activate. Each installed item, result and change has an `id` equal to its folder name. Use the group and ID for identity even when titles match. A change also carries item, action and an optional activate flag. A release can carry wpBackup for rollback.
- Results carry `name`, `version`, `author`, `testedHere` (false shows the warning) and `dependency` (an array of missing plugin names). Supply `php` only for an incompatible package, with the minimum PHP version it needs. The copy notice uses `staging` or `stagingOf` on the copy itself.
- For WordPress, SiteStaging offers Full copy for a prepared baseline. It calls `site.ops.wordpress.fullCopy({stageDomain, baselineId, password})` with the prepared domain, ID and panel password. The action stays disabled without that handler. Use `fullCopy`, `wordpressRollback`, `wordpressPromotion` and `addressChange` from wordpress.js for the copy, rollback, promotion and Put online messages.

### Docker

- CreateSite and DeployUpdate consume describeImage(source) with platform, port, folders, startCommand and administrator. While the answer is `{checking:true}`, show Checking… and block submission. Read again when the answer changes. dockerReady gates creation. Manual overrides are kept until the type changes. Creation passes kept and startCommand. Deployment passes kept separately from the image.
- DockerRuntime receives source, blocked and model (paths, image, startCommand, stopFirst, unused, busy, done, error). It emits reset and save with paths, startCommand, stopFirst or remove. Changing the command, disabling stopFirst or deleting unused data requires a password. `loading` and `locked` close the panel. Deploy update saves changed folders before the version that uses them. FileManager reads the same paths. Rollback keeps them. Use `dockerRollback` and `stopFirstNotice` from docker.js for rollback and stop-first changes.

### Reverse proxy

- CreateSite and DeployUpdate take checkUpstream(origin, health). It returns local, private, canFollow, host and address, or a refusal (code, error, or status and path). Creation uses upstream, health, preserve and follow. The form clears its password when submitted, and sends the address it showed: no other one is used. proxyReady gates the type.
- ProxyRuntime takes info (upstream, address, host, health, next, follow, canFollow, previous and changed) and model (check, busy, error and done). It emits reset and save with the edited field and a password except when switching off following. A next address also appears in Needs attention. Routing needs proxyHost to edit preserve. For `checkUpstream` and `site.ops.proxy.check(changes)`, a reactive `{checking:true}` answer means show Checking… and block submission. Read again when ready. Add site, Deploy update and Runtime settings send the displayed `address` as `approvedAddress` alongside `password` on approval. Turning off following sends only `{follow:false}`. In the console `keepHost` and `saveHost(on, password)` of the routing model change *Preserve original Host*, which belongs to the version and not to the draft. `locked` says why a panel cannot be edited, and `info.problem` what is wrong with a followed address. These are display contracts. Only the server can approve a destination.

## Accounts and team (v0.8.1)

- AuthPage accepts legacy, complete and register. Submit carries name and email, plus password unless completing a profile. Registration adds setupCode (uppercase without dashes). Failures setup_invalid and setup_expired have separate messages. Sign-in refusals use login.
- AccountSettings reads accounts.me (Name, Email, Role, Zone, Sites, notify), canNotify, emailReady and sessions (id, browser, address, lastUsed, current). TeamUsers reads roles (id, Name, Email, Zone, Role, Sites, Status, otp). Sites is an array of site names or All sites. The two pages use accounts.save(action, fields) returning true on success. Password fields are password, newPassword and code. Loading, readError, busy, error, section and done belong to the model. Two-factor login uses access as before.
- The session supplies rights (server, audit, add, deploy, manage, readOnly, sites, hiddenTabs and blockedPanels), accessChanged and expiresAt. Only the review fixture derives permissions from roles. Server results must already be scoped. Jobs, releases and activity carry actor and optional actorId and removed. The audit filters use person and site.
- Offline review examples include #/create-account with ABCD-EFGH-JKLM, #/sign-in/legacy, #/account and #/server/users. Use the sample email shown in Users and a test password. No passwords persist.

## Notifications and alerts

- NotificationSettings, SiteChecks and MetricAlerts use notifications.save(section, action, fields). Read loading, readError, section, busy, done and error. A test must return a reference in test for the exact settings accepted, never a secret. Email contains service and from, with server, port and user for SMTP. Slack is a connected flag. Failure has reason and time. Each site supplies checkInterval.
- Events are switches. Rules have id, Metric, Threshold, Destination, Status and an optional last timestamp. The now map supplies formatted current values. Notifications is the only place to set up delivery. A missing destination takes Add alert there.

## Panel access

- PanelDomainStep appears for administrators after first account creation while s.panelStep is true. It takes model (s.panelAccess) and code (s.access.enabled). Turn on calls model.save('Turn on', {domain, password, code}) with the code only when required. It reads busy, step, error, on and domain. Skip (even while busy) and Continue emit skip and continue. Both call s.endPanelStep(). The preview also supports #/panel-domain directly.
- ServerView shows the suggestion to administrators on Overview → Summary while s.panelAccess.suggest is true. Set panel domain opens Security → Panel access. Dismiss suggestion calls s.panelAccess.dismiss() for this browser.

- PanelAccess reads panelAccess.command, domain, on, step, wildcard, expires, basic, user, networks, myAddress and timeout. It shows the number of enabled two-factor logins from the team. The address action sends Turn on with domain, password and any required code, or Turn off with any required code. Save carries basic, user and basicPassword when selected, networks, timeout and confirmation fields. Never return basicPassword. The review simulates certificate issuance and never opens a listener.

## Firewall, destinations and server settings

- FirewallRules reads tools.firewall, ssh, transfer, listeners and rules, including terminal and readOnly. A risky change supplies pending and seconds to FirewallBar on every page. Keep and Undo now call settle(true or false). While awaiting an answer, settling disables both actions. A refusal leaves pending in place and sets settleError. The timer and restoration belong to the server. The preview simulates both.
- BackupDestinations uses destinations, tools.inUse(name), publicKey, fingerprint, step and save. Credentials are submitted separately from the display record. Reuse is limited to the saved type, endpoint or address, server, port and user. For a new SFTP host, lookupFingerprint({server,port}) supplies fingerprint with server, port and value. The second submission sends only the confirmed value as fingerprint alongside the destination and fresh credentials. Only saved names and the local choice are available to Back up and Schedules.
- SiteDiskUsage reads tools.storage.rows sorted by Total, with site, Versions, Files, Database, Backups, Images and Total in GB. Count only images exclusive to one site in that row. The server table counts each distinct image once. A site provides diskUsed and an optional diskLimit.
- SystemServices uses services and the running job name. ServerSettings uses the server facts and settings. Forms submit tools.save(section, action, fields) and read busy, error and done. In the preview, review/server.js supplies tools. The live dashboard has a model of its own for each of these pages in src/live/storage.js (storage.places, storage.disks and storage.server). A row with fixed is /etc/keelstead/offsite.json, and only root can edit or remove it. System services and Firewall wait for their own connection.
