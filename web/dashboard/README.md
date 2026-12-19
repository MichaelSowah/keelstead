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

## Wiring one feature at a time

The installed console starts at `src/main.ts`. Its authentication, API checks, router and backup workflow remain in place.
Review mode selects `review/main.js` at build time. Both builds use `src/WorkspaceNav.vue`, `src/SitesToolbar.vue`
and `src/JobsList.vue`. The review build supplies the Jobs list through the dashboard's jobs slot.

`Dashboard.vue` hosts the screens. `context.js` resolves the injected `dashboardModel` factory once per dashboard
and provides its refs and actions to the child components. A screen can also be mounted under a provider for
just its feature. For each live screen, supply the fields that view consumes from the authenticated console.
Keep the production router for navigation. The hash routes and the callbacks in `review/model.js` demonstrate UI
behavior with `review/fixture.js` only. Never import the sample model, simulated permissions or setup code into the live console.

| View | Data and events |
| --- | --- |
| SitesView, SiteHeader | Site summaries, filters, layout, quick actions and selected site |
| SiteOverview, DomainSettings, SiteStaging, BackupStatus | Selected site, staging baseline, directory validation, capture state and action confirmations |
| SiteLogs, FileManager, Routing | Logs, directory browser and per-site routing draft. Routing emits change, domains and logs events |
| ServerRail, ServerView, SettingsPanels | Navigation, metrics, alerts and panels with typed fields or table rows. RecordTable emits action and row index |
| DashboardDialogs, AuthPage | Dialog state and form submission. AuthPage demonstrates the setup flow and deliberately omits passwords from its emitted data |

The sample actions update local state. Each live action still needs its approved API contract, authorization,
errors and progress handling. Keep the SSH tunnel and CLI-only operations in place.

Run `npm run build` to test and type-check the installed console. With the review running and Playwright available,
run `node review/check.cjs chromium` or `node review/check.cjs webkit`. Set `PLAYWRIGHT_CORE` to the absolute
path of an existing playwright-core package if it is outside the project.
