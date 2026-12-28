# Dashboard design review

From `web`, run `npm run review` and open [Sites](http://localhost:9445/#/sites).
The HTTPS address [on port 9444](https://localhost:9444/#/sites) uses a temporary self-signed certificate.
To refresh a running preview, use `npm run build:review` and reload the browser.
The review server serves only the compiled assets in `bin/ui-review/public` on loopback. It has no API proxy.

- [Site overview](http://localhost:9445/#/site/101/overview) includes the site tabs. Try Settings, Routing and Staging.
- [Server overview](http://localhost:9445/#/server/overview) includes the collapsible sidebar and Admin area.
- [Activity](http://localhost:9445/#/server/activity) uses the dashboard Jobs list with sample records.
- [Sign in](http://localhost:9445/#/sign-in) accepts fictional details. First administrator setup uses the sample code `123456`.
  Reloading restores the sample records. Layout, theme, sidebar and the setup-complete flag stay in browser storage.
  Use a fresh browser profile to repeat first setup. Never enter real credentials in this build.

## The installed console

`index.html` starts the installed console at `src/live/main.js`: the approved dashboard with the production
router, `dashboard/styles` as its only stylesheet and `src/live/source.js` as its data source. That source reads
the management API through `src/console.ts` (session, CSRF, throttling and cross-tab sign-out) and the backup
safety code in `src/useBackup.ts`. Review mode swaps the entry for `review/main.js` at build time.
Never import the sample data, simulated permissions or setup code into the live console.

One design, one stylesheet, one component library, two data sources.

- `dashboard/` holds the only UI: components, `styles/` and the shared model (navigation, tabs, dialogs,
  editing, filters and panel layouts). `context.js` provides the model to every screen.
- `review/` supplies sample data and simulated actions.
- `src/live/` supplies data and actions from the management API.

`src/live/source.js` lists what it connects: today the Sites list, site Overview and Backups, the Deployments
release history with Set up CI, the Domains panel, the Database tab, worker groups and the scheduler, the Backups panels,
Settings (Domain settings, Runtime and Environment), the Staging tab, CI access in the server settings, the server Overview summary, and Activity jobs (with job details) and deployments. Every
other page, server tab and panel shows **Not connected yet** instead of its content, so the console never shows
sample data. A button whose action the source does not provide is dimmed, labelled **Not connected yet**, and
cannot be activated by pointer or keyboard. The review source lists nothing, so it shows every screen. Sign in keeps the
approved Email field; the API checks only the password until accounts arrive in v0.4.

To connect a feature, add its API contract, authorization, errors and progress handling, supply the fields its
view consumes in `src/live/source.js`, and add it to that list. Keep the SSH tunnel and CLI-only operations in place.

| View | Data and events |
| --- | --- |
| SitesView, SiteHeader | Site summaries, filters, layout, quick actions and selected site |
| SiteOverview, DomainSettings, SiteStaging, BackupStatus | Selected site, staging baseline, directory validation, capture state and action confirmations |
| SiteLogs, FileManager, Routing | Logs, directory browser and per-site routing draft. Routing emits change, domains and logs events |
| ServerRail, ServerView, SettingsPanels | Navigation, metrics, alerts and panels with typed fields or table rows. RecordTable emits action and row index |
| DashboardDialogs, AuthPage | Dialog state and form submission. AuthPage omits passwords from the review's emitted data |

Run `npm run build` to test, build and type-check the installed console. With the review running and Playwright
available, run `node review/check.cjs chromium` or `node review/check.cjs webkit`. Set `PLAYWRIGHT_CORE` to the
absolute path of an existing playwright-core package if it is outside the project. The browser lab in
`scripts/dashboard-lab` tests the installed console against the real API handlers.
