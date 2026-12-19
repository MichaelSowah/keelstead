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

## Live integration plan

One design, one stylesheet, one component library, two data sources.

- `dashboard/` holds the only UI: components, `styles/` and the shared model (navigation, tabs, dialogs,
  editing, filters and panel layouts).
- `review/` supplies sample data and simulated actions. It is never imported by the installed console.
- `src/live/` supplies data and actions from the management API, through the existing session, CSRF and
  backup safety code.
- A data source declares which features it connects. In the installed console a feature without an API keeps
  its approved screen and controls, shows **Not connected yet**, disables its actions and shows no sample data.

Each step keeps both builds passing. The installed console keeps its current UI until step 3 switches it.

1. Move the shared model from `review/model.js` into `dashboard/`. Fixtures, setup codes and simulated actions
   move to `review/`. The review build must look and behave exactly as approved.
2. Add the connected-feature switch and the **Not connected yet** state to the approved components.
3. Live source for the session, sign in, sign out and the Sites list. The installed console then mounts the
   dashboard with the production router and `dashboard/styles` as its only stylesheet. The old console
   components and `src/style.css` are retired. Sign in keeps the approved Email field; the API checks only the
   password until accounts arrive in v0.4.
4. Site overview and backups, keeping the saved-request recovery and duplicate-submit protection.
5. Server Activity jobs and job details.
6. The browser lab (`scripts/dashboard-lab`) moves to the new screens and keeps its security checks.
