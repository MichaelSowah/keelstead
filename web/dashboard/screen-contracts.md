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
| 5 | RuntimeSettings takes rows keyed by port, healthPath, memory and grace with active, saved, editable and reason. Also php, workers, scheduler, free (MiB), extra, blocked, loading, busy, error and done. | edit clears prior feedback. save emits restart and changed values only. |
| 6 | ServingFields takes active, changes, proxy and disabled. DeployUpdate and DashboardDialogs supply these from the draft. | change emits only modified port and healthPath. The review groups these under serving. Spread these fields onto the real action. |
| 7 | Release details and existing confirmation facts use port, healthPath and ranWith (memory, grace). servingChanges builds the comparison rows. | Existing rollback and promote confirmations keep their actions. No new request. |

Review examples include code 123456, a used code 111111, clock error 222222,
a private image such as ghcr.io/acme/site:latest and the failed path /missing.
QR rendering, actual code verification and registry checks belong to the connected
console. The current live memory editor remains available until the replacement is connected.
