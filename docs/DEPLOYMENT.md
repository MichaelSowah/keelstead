# Deploying and promoting releases with Keelstead

[Roadmap](ROADMAP.md) · [CLI](CLI.md) · [CI/CD](CI-CD.md) · [Runtime selection](RUNTIME-MANAGEMENT.md) · [Recovery](BACKUP-RECOVERY.md)

A release identifies the immutable artifact. A deployment records where, when and with what environment configuration the release ran. The same artifact can pass through staging and production without carrying staging values with it.

## Current development build

The [v0.1.6 CLI](CLI.md#static-and-proxy-candidates) serves static files and proxies approved origins through Caddy. The container engine registers PHP, Go and Docker Image sites and previews a digest-pinned deployment with `--dry-run`. A private container deployment requires a separate repository approval. Under the inventory writer lock, `--private` rechecks host readiness and the current active revision. It journals intent, pulls the digest, verifies the image and starts a container on a dedicated bridge. It checks Docker's actual image ID, labels and loopback mapping before and after the HTTP probe. The deployment has a five-minute deadline. Activation is a separate [explicit operation](CLI.md#routing-and-rollback).

The private readiness probe accepts an allocated loopback port and the registered HTTP path. It sends the site's Host header, expects HTTP 200, ignores proxy environment settings and refuses redirects. Each attempt has two seconds, with a 250 ms pause between attempts and a 30 second overall limit. A shorter caller deadline takes precedence. A failed initial launch triggers a separate 30-second cleanup attempt. A failed recheck of an existing ready candidate leaves that instance in place for inspection.

## Switching traffic

On a host with a current Caddyfile, routine releases keep Caddy running with the same configuration. A reload can drop **opening or idle connections to any site on the host**. Schedule the operations that need one for quieter periods, especially if the host receives webhooks or API requests.

| Operation | Caddy reloads |
|---|---|
| Preview a promotion | None, including on a recognized older configuration |
| Deploy, roll back or promote PHP, Go, Node.js, Docker, static or reverse proxy on an existing hostname | None on the current configuration |
| Add or remove a routed hostname, or switch a private recovery site to its public hostname | One per successful operation |
| [Upgrade an older managed Caddyfile](INSTALLATION.md#upgrading-managed-routes) | At most one, shared with the first route change |
| Recover an interrupted or failed switch | Recovery can reload once to reassert the committed routes |

Keelstead checks the current target under the host writer lock and atomically renames one file in `/etc/caddy/keelstead/DOMAIN/`. Caddy selects the target and `X-Keelstead-Revision` together for each request. An empty directory returns HTTP 503.

- **Containers** use `PORT-REVISION.live` to select a loopback port.
- **Static sites** use `DIGEST-REVISION.live` to select the release's `public/` directory. SPA navigation stays within that release. Once a site has a release with a chosen folder, an empty file under `/etc/caddy/keelstead/.roots/SITE_ID/REVISION/` names the folder of each release. Only that folder is public. A release without its file returns HTTP 503. The first release with a folder reloads Caddy once, before the new release goes live. Later folder changes and rollbacks reload nothing. From inventory 37 the name of a file under `.choices/SITE_ID/REVISION/` says in the same way how a release answers: its index file, single page, own `404.html` and addresses without `.html`. The first release with these choices reloads Caddy once. Releases from before keep answering as they did, also after a rollback.
- **Reverse proxies** use `DIGEST-REVISION.live` to select a site-specific binding under `/etc/caddy/keelstead/.pins/`. Keelstead checks the approved URL and pinned address. Caddy dials that address and sends the approved Host header. HTTPS verifies the approved hostname and sends it as the TLS server name. Upstream HTTPS connection reuse is disabled so two names on the same IP cannot share a TLS session. Keelstead retains previous bindings for in-flight requests and rollback. A rollback requires current approval. After a proxy's first release with files, the same kind of `.roots` file names the bundle and folder of each release. That first release reloads Caddy once. Later file changes, removals and rollbacks reload nothing.

Keep these directories under Keelstead's control. When the listener configuration changes, the CLI checks the startup file, saves it at `/var/lib/keelstead/Caddyfile.previous`, validates the new configuration as the Caddy user, prepares the targets, atomically replaces the file and reloads Caddy.

Before committing the revision in SQLite, Keelstead checks the certificate chain, hostname, HTTP 200 and response revision. Container deployments also check the Docker binding. Static sites verify the served index hash. When replacing a container, the old instance receives a graceful stop request before removal. It gets the [grace period](CLI.md#port-health-path-and-grace-period) of the site, 15 seconds unless you changed it.

After an interrupted switch, check for [running one-off commands](CLI.md#one-off-application-commands) before using `keelstead site reconcile`. [Recovery](milestones/v0.1.6.md) verifies the generated file and committed target independently of backend health. An unhealthy application still needs repair. An unverified target leaves the journal open.

The candidate port is written into Docker's saved configuration. Port conflicts during startup abort the candidate. A local activation uses the Caddy CA and loopback port 8443 for a `.test` name. Public activation uses the hostname and port 443. Caddy also listens for the registered public hostname on port 80 and returns a 308 redirect with the original path and query. The first route change after upgrading a public host can require a reload. DNS, public issuance and external reachability need separate verification. Public and local visibility cannot be interchanged during replacement.

Rollback creates a new revision for the preceding distinct release. It pulls the prior container image, verifies the retained static snapshot or checks that the proxy destination remains approved and healthy. The previous revision history stays intact.

## Build once

For container deployments, use CI to compile a Go executable or package a PHP app with its locked dependencies, runtime and extensions. Resolve a supplied Docker image by digest. For static sites, capture the built files and their manifest. For a reverse proxy, version the approved route and validate the destination. Never rebuild a tested release during promotion.

A PHP image release might look like this.

```yaml
release_id: "<unique release ID>"
image: registry.example.com/team/api
digest: "sha256:<full verified digest>"
platform: linux/amd64
git_commit: "<source revision>"
php_version: "8.5"
runtime: frankenphp
```

Inject environment settings at startup. Generate [Laravel's configuration cache](https://laravel.com/docs/13.x/configuration) only after loading the target environment. [Vite replaces build-time variables](https://vite.dev/guide/env-and-mode). Use relative URLs or a public runtime configuration file for environment-dependent browser values. Never put credentials in public configuration.

## Deploying with the CLI

Complete [installation and recovery](INSTALLATION.md) first. Set the image variables to registry references pinned by digest from your build. The container examples assume a new site, public DNS pointing at the server and an operator who intends to publish it. The static and proxy examples use loopback HTTPS. Inspect each candidate before running `activate`. For private testing, use a `.test` name and [local activation](../README.md#activate-local-https). The [restricted CI handoff](CI-CD.md#ssh-protocol-and-recovery) combines container preparation and activation under one inventory lock.

### Common container behavior

Specify the internal HTTP port and readiness path when creating any container site. The endpoint should return HTTP 200 only when the application can serve traffic. Keelstead tests the candidate privately, switches Caddy, verifies the public route and drains the previous instance. A failed candidate leaves the prior route serving. First-deploy failures leave the route inactive.

Changes to site settings stay pending until the next deployment or restart. For one-off commands, migration privileges, rollback and data retention, see the [CLI contract](CLI.md).

To serve or start from another folder of a release, such as `public`, see [release folders](CLI.md#release-folders). In the dashboard, open the staging site, then **Settings → Domain settings**. Saving prepares a private candidate. Choose **Test in staging**, then promote it. Production changes only by promotion.

### Import a .env file

**New in v0.4.8.** On the **Environment** page of a container site, or in **Add site**, choose **Import .env**. Paste the text or choose the file. The browser reads it the way PHP applications do, with quotes, comments and references such as `${APP_NAME}`, and shows a list of the names. Values stay hidden. Nothing is saved before you confirm the list.

- **Choose what to import.** Untick what the server does not need. Every value becomes a secret unless you change its type to a setting. A name that the site already has gets the new value and keeps its type, and the list says so. If the file has no value for it, the saved one stays unless you tick the name.
- **Values from your own computer,** such as `localhost`, are pointed out. Inside a site they mean its own container.
- **Connect to this site's database.** If Keelstead created the database and the file has names such as `DB_PGSQL_HOST` or `POSTGRES_PASSWORD`, Keelstead can fill them in. They then follow the database. The standard names, such as `DB_HOST`, are filled in without this and are not ticked.
- **Left out** are lines that are not variables and values with a line break.

One import takes about 90 KB of names and values, and a new site 64 KB for the whole form. [`site env import`](CLI.md#environment-settings-and-secrets) reads files the same way.

### PHP with FrankenPHP

```bash
keelstead site create orders.example.com --type=php --port=8080 --health=/health --database=postgresql
keelstead site env set orders.example.com APP_ENV=production
keelstead site authorize orders.example.com --repository="${ORDERS_IMAGE%@*}"
keelstead site deploy orders.example.com --image="$ORDERS_IMAGE" --private
keelstead site status orders.example.com
CANDIDATE=$(keelstead site status orders.example.com | awk '/^Candidate:/ {print $2}')
keelstead site activate orders.example.com --candidate="$CANDIDATE" --public --expected-revision=0
```

Build the selected PHP version into the image. Configure the app to read [PostgreSQL settings](CLI.md#database-commands). If readiness needs tables, run an approved [migration](CLI.md#one-off-application-commands) before private deployment. The example assumes a FrankenPHP image configured for HTTP on port 8080 with an application readiness handler at `/health`. These are example settings. Use the values the image actually serves.

#### PHP settings

**New in v0.4.6.** For a site from PHP files, open **Settings → Runtime** and choose **Edit PHP settings**. You can set the threads, the memory for each script, the time and upload limits, page optimization and [some directives](CLI.md#php-settings).

- **Save and restart** starts a new version of the same files at once. It is never kept for the next deployment. The page shows before what changes, and how much memory all threads can use together. More than the memory limit of the site is a warning, not an error.
- **If the new version does not start,** the site stays as it is and your entries stay in the form.
- **Rollback and promotion** can bring other settings, because they belong to the version. The review lists each one that changes.
- **A finished image** sets PHP itself, so the page only says **Set by the image**. A new site can change them after its first deployment. On a restored copy they cannot be changed.

#### Laravel behind Keelstead

**New in v0.4.1.** A Laravel site from **Add site** needs no edited configuration file. Keelstead supplies the names Laravel already reads, such as `APP_KEY`, `APP_URL`, `DB_CONNECTION` and `DB_HOST`. A value you enter yourself always wins. If you set any database name, Keelstead supplies none of them. `APP_URL` of a local `.test` site ends with its port, `:8443`, from v0.4.8.

**The first version and its health path.** Many applications answer every page with an error until their migrations have run. So the check before the first migration only needs an answer of the application, and an error 500 to 599 counts as one. After the migration the health path must answer HTTP 200, or nothing goes online. If the port or the health path was wrong, correct it on the page of the stopped setup and press **Continue**. **New in v0.4.8.** Later versions must answer HTTP 200 before their migration too.


- **Secure links.** Visitors use HTTPS, but Caddy forwards plain HTTP to the container. Without this line, Laravel writes `http://` links. Add it in `bootstrap/app.php`. Only Caddy can reach the container, so trusting every proxy is safe here:

  ```php
  ->withMiddleware(function (Middleware $middleware) {
      $middleware->trustProxies(at: '*');
  })
  ```

- **The image** needs the driver of its database, `pdo_pgsql` or `pdo_mysql`, and `pcntl` for workers. It runs without root and can write only to `/tmp`.
- **Migrations** from the dashboard need three things: an `artisan` file in the image, a site created from **Add site**, and no `DB_*`, `DB_URL` or `DATABASE_URL` value of your own. Otherwise the migration could change a database that Keelstead did not check or back up. In that case run it with [`site run`](CLI.md#one-off-application-commands).
- **Before a migration** Keelstead starts the new image and asks Laravel which database it would use. It refuses, with nothing migrated, if the configuration is cached, if a pending migration names a connection to another database, or if Laravel gives no clear answer. Write a connection name as plain text, `config('…')` or `$this->getConnection()`. A name from a variable or another expression is refused too. A connection that a migration only reaches while it runs, for example through a model, cannot be seen beforehand. Deployments without migrations skip this check.
- **A passing health check is not a working site.** Laravel's `/up` page answers even when tables are missing and every other page fails. After a deployment, open a page that uses the database.
- **If the first migration fails,** correct the image, deploy it privately and choose **Continue** on the site. The image goes online only after its migrations pass. Never cache the configuration in the image with `config:cache`. A cached file ignores the database that Keelstead supplies, so its migrations are refused.
- **Laravel 10** keeps sessions and cache in files, which a read-only container cannot write. Add `SESSION_DRIVER` and `CACHE_DRIVER`, such as `cookie` and `array`. Laravel 10 has no `/up` page, so enter another readiness path, such as `/`. Its queue runs jobs at once until you set `QUEUE_CONNECTION`. Composer reports known security problems in every Laravel 10 version, so plan its upgrade.

Tested with Laravel 10.50.5, 12.77.0 and 13.49.0 on PHP 8.4.

### WordPress

**New in v0.7.1, needs inventory schema 39 and MySQL.** WordPress is a preset of PHP. The dashboard asks for the domain, the title and the administrator. Keelstead fetches WordPress from wordpress.org, compares its files with the checksums there and installs it. `wp-config.php` holds no secret: it reads the database, keys and address from the variables of the site.

**A site has one of two modes.** WordPress itself is locked in both, and so is the editor for PHP files. Keelstead installs security releases of WordPress by itself, unless you switch that off.

| | Standard, the default | Managed |
| --- | --- | --- |
| Install plugins and themes in wp-admin | Yes | No |
| Install them in **Settings → WordPress** | Yes | Yes |
| Going back after a change | Restore the backup made before it | **Roll back** returns the code, not the database |

- **A change of the mode** needs your password and takes a backup first. If a step fails, the site stays as it was.
- **In Managed a plugin cannot write into its own folder.** If one tries, wp-admin names the folder. Change to Standard if it must.
- **A staging copy** can have a full copy of the database, with your password. It sends no mail, runs no cron and reaches no other server. Changes in staging never replace orders or customers of the live site.
- **A new address** is replaced in the whole database, after a backup.
- **A project with its own WordPress** from GitHub, CI or a ZIP has no modes and changes only in the project.

**Log in to WordPress** on the Overview page opens wp-admin without the password of WordPress. With several administrators it asks once which one, and your browser remembers it. [How it is protected](SECURITY.md#wordpress).

## Saved commands

**New in v0.4.4.** A PHP, Go, Node.js or Docker site can save one migration and up to ten deploy commands. Keelstead runs them with every new version, so nobody has to remember them. They need [inventory schema 32](CLI.md#inventory-schema-32).

- **Saving asks for your password and runs nothing.** The password approves the text of the commands. A later deployment does not ask again, except after a migration that failed or whose result is unknown.
- **One line is one program with its arguments.** Keelstead splits it into words and shows them. No shell reads the line, so `&&`, `|`, `$NAME` and `*` have no meaning. For a pipe write `sh -c '…'`, or put the work into a script in the image.
- **Never write a password or a key into a command.** The text is stored and shown as it is. Use a [variable](CLI.md#environment-settings-and-secrets) instead.
- **Use them for work in the database and with other services.** Each command runs in a container of its own, made from the image of the new version. A file that it writes is gone afterwards, except in `/uploads`. Commands that write files into the application, such as a cache, belong into the build of the image.
- **Limits.** A migration may take 1 to 60 minutes, at first 15. A deploy command may take 1 to 30 minutes, at first 5. At its limit a command gets a stop signal and ends 10 seconds later.

A deployment with commands does this:

1. It makes and checks a backup. With a migration you cannot leave the backup out.
2. It starts the new version privately and checks its health. The old version stays online.
3. It checks that the image has every program. If one is missing, nothing runs.
4. It runs the migration as the owner of the tables, with no network.
5. It runs the deploy commands in their order, as the user of the application and with its network.
6. It checks the health again and puts the new version online.

**If a command fails,** later commands do not run, the new version is removed and the old one stays online. The result shows the output and names the backup. A finished migration stays applied, so write migrations that the old version can live with. The next deployment starts again with the first command.

**If a private version cannot go online before its first command starts,** for example because a cron job still runs, nothing was changed and the private version stays. Try again. A missing program is the exception: that version is removed.

**If the agent stops,** a running command goes on. Keelstead waits for it after the restart and records its result. No later command runs. **If the server stops,** the result of a running command is unknown. Keelstead never repeats it by itself. Look at the database before you deploy again.

**Each command runs once for each version.** Restarting, changing variables, another port, health path or root folder for the same image, a rollback and **Put online** run no commands. A private site has run them before its preview opened. You can leave out single commands of one deployment.

**Private images and limits.** The commands use the same [credentials](SECURITY.md#private-images) as the deployment. From v0.4.7 a saved token works [with and without two-factor login](SECURITY.md#two-factor-login). Each command may use as much memory as the version it belongs to.

**Staging and production.** A staging copy starts with the commands of production. A promotion runs the commands of production after its safety backup. It refuses if staging did not finish the same migration with exactly this image. If the new version does not get online after its migration, the old version keeps serving with the changed database. The job says so and names the backup, and no other command of that version runs.

**CI runs the commands that can change data only if you allow it** for the site, from v0.4.6 and [with a password](CI-CD.md#commands-that-change-data). Otherwise it leaves them out, and the site and its CI history show that they did not run. A staging copy has its own switch. **Keelstead makes no backup of a staging copy,** neither for CI nor for the dashboard.

For Laravel the migration is `php artisan migrate --force`, and the checks above stay as they are. A Laravel site from before v0.4.4 keeps the choice **Run database migrations** until you save commands.

## Cron jobs and own workers

**New in v0.4.4.** A PHP, Go, Node.js or Docker site can have up to 20 cron jobs, and workers with a command of your own. Both need [inventory schema 32](CLI.md#inventory-schema-32). The lines follow the same rules as [saved commands](#saved-commands): one program with its arguments, no shell and no passwords.

- **Schedule.** Choose a template or write five fields. Times are in UTC. Lists, ranges, steps and names work, `@reboot` and seconds do not. If you set both day fields, a day counts when either one matches. The review shows the next three runs.
- **Never twice.** If the previous run goes on, the new one is skipped and recorded, also with **Run now**.
- **Missed runs are not caught up.** If Keelstead was not running, the history says so with one entry for the whole gap.
- **If the clock of the server goes back** by up to 3 hours, no job starts until the clock is where it was, so that no job runs twice for the same time. The site's list of jobs says until when, and each job that was due gets one entry in its history. After a larger jump the new time counts.
- **At most four jobs run at once** on a server. Another one, or one without enough free memory, waits up to 60 seconds and is then skipped.
- **Limit.** A job may take 1 minute to 24 hours, at first 60 minutes. Then it gets a stop signal and ends 10 seconds later.
- **History.** Keelstead keeps 50 runs for each job and the last 64 KiB of output for 30 days. After three failures in a row, the site needs attention.

**A new version and a running job.** A deployment, a promotion, a restart and a stop start no new jobs and wait up to 60 seconds for a running one. If it still runs, nothing changes and the old version stays online. Stop the job, or try again later. **A rollback does not wait:** it stops the job.

**Workers.** Choose one of the templates or **Own command**. A change first lets the old workers finish, then starts the new ones, in one job. If a worker does not finish in its time, the old command stays. A command that you saved in the terminal before stays hidden on the screen until you save it again.

**Off at first.** In a staging copy every cron job is off. After a restore it is off until you save it again with your password. If the scheduler of the application is on, a cron job with `schedule:run` would do the same work twice, and Keelstead warns you.

### Go HTTP service

```bash
keelstead site create api.example.com --type=go --port=8080 --health=/health --database=postgresql
keelstead site authorize api.example.com --repository="${API_IMAGE%@*}"
keelstead site deploy api.example.com --image="$API_IMAGE" --private
keelstead site status api.example.com
CANDIDATE=$(keelstead site status api.example.com | awk '/^Candidate:/ {print $2}')
keelstead site activate api.example.com --candidate="$CANDIDATE" --public --expected-revision=0
```

Run the HTTP server as the container entrypoint or forward SIGTERM to it. Docker allows 15 seconds for web shutdown, or the [grace period](CLI.md#port-health-path-and-grace-period) you set. The [example API](../templates/examples/go/cmd/api/main.go) stops accepting requests and waits up to 10 seconds for active handlers before exiting. Set a bounded drain time within the stop window. A route switch alone cannot finish a request if the old application exits immediately.

The Go CI template resolves the source revision, compiler and main package before publishing. Verify the image platform and service contract on the host. Failed tests stop publication. Failed readiness prevents activation.

### Node.js HTTP service

Node.js registration in v0.3.6 requires [inventory 26](CLI.md#inventory-schema-26). Build the service with the [CI template](CI-CD.md#nodejs-image-lab). Select `node26` (default) or `node24` in CI. The site type is always `node`. For a local rehearsal use a private `.test` hostname and set `NODE_IMAGE` to the approved image reference including its SHA-256 digest.

```bash
set -eo pipefail
: "${NODE_IMAGE:?set a digest-pinned image reference}"
keelstead site create render.test --type=node --port=8080 --health=/health
keelstead site authorize render.test --repository="${NODE_IMAGE%@*}"
candidate=$(keelstead site deploy render.test --image="$NODE_IMAGE" --private --expected-revision=0 | awk '/^Candidate:/ {print $2}')
test -n "$candidate"
keelstead site activate render.test --candidate="$candidate" --local --expected-revision=0
keelstead site status render.test
```

Add `--database=postgresql` at creation if needed. If provisioning fails after registration, retry with `keelstead database create render.test app`. Use [staging](CLI.md#preview-a-container-site) to try a second runtime. Verify its exact version, health and data isolation before promoting. Rollback restores the previous code and runtime while retaining newer database rows and uploads. Use backward-compatible migrations.

#### A Node.js site from a finished build

**New in v0.5.1.** Send a finished build as a ZIP, or let [CI](CI-CD.md#a-site-from-a-nodejs-build) build and send it. You need no Docker image. It needs [inventory schema 36](CLI.md#inventory-schema-36). Sites from images work as before, and none of them can change to files.

**Your server builds nothing and has no npm.** The ZIP must hold everything that the program needs:

| Project | What the ZIP holds | Start command |
| --- | --- | --- |
| Next.js with `output: 'standalone'` | What is in `.next/standalone`, with `.next/static` and `public` beside it | `node server.js` |
| Nuxt and others with Nitro | What is in `.output` | `node server/index.mjs` |
| An API, for example Express or NestJS | `dist`, `package.json` and `node_modules` without the packages for development | `node dist/main.js` |

- **Build on Linux with the processor of your server,** or let CI do it. A package with compiled parts for another system is refused by name.
- **The check reads the files and runs nothing.** It suggests the Node.js version, 24 or 26, the start command and the writable folders. What you changed yourself stays.
- **The start command is one program with its arguments, without a shell.** `npm start` is refused, and the page offers the command behind it. Another command needs your password.
- **Your program must listen on `PORT` and `HOST`.** Keelstead sets both, and `HOSTNAME` for Next.js, so you cannot set them yourself. `NODE_ENV` is `production` unless you choose another value.
- **Memory:** a site that you add in the dashboard gets 512 MiB. Keelstead tells Node.js how much of its limit it can use for data. With a `NODE_OPTIONS` of your own you decide that yourself.
- **The code is read-only.** Only `/tmp`, `/uploads` if you turn uploads on, and the writable folders can change. `node_modules` and a folder with the start file cannot be writable.
- **A database** gives the site `DATABASE_URL` and the `DB_` names, also with PostgreSQL, with an address that Node.js clients read. Sites that existed before keep their names and their address.
- **A version** is the files, the Node.js image, the start command, the folders, the port and the health path. A rollback brings all of them back together and does not ask for the password again.

#### A Go site from a finished program

**New in v0.6.1.** Send the finished program as a ZIP, or let [CI](CI-CD.md#a-site-from-a-go-program) build and send it. You need no Docker image. It needs [inventory schema 38](CLI.md#inventory-schema-38). Go sites from images work as before, and none of them can change to files.

**Your server builds nothing.** Build for Linux and the processor of your server. This works on any computer, also on a Mac. The page shows the command with the right processor:

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o api ./cmd/api
zip -r site.zip api templates
```

- **The check reads the program and does not run it.** It names the Go version, the system and the processor. A program for macOS, Windows or another processor is refused with the build command for your server.
- **There is no Go version to choose,** because it is inside the program. The page says if a version gets no more security fixes.
- **The start command** is filled in, for example `./api`. With several programs in the ZIP you choose one. Another command needs your password.
- **Your program must listen on `PORT` and `HOST`.** Keelstead sets both, so you cannot set them yourself.
- **Memory:** a site that you add in the dashboard gets 256 MiB. Keelstead sets `GOMEMLIMIT` to 90 % of the limit, so that Go cleans up in time. Your own value wins.
- **Certificates and time zones are there.** Set `CGO_ENABLED=0`. A program that uses C needs a C library that is not newer than that of Debian 13.
- **The code is read-only.** Only `/tmp`, `/uploads` if you turn uploads on, and the writable folders can change. A folder with a program cannot be writable.
- **A database** gives the site `DATABASE_URL` and the `DB_` names. `pgx`, `lib/pq` and `go-sql-driver/mysql` take `DATABASE_URL` as it is. For MySQL it is the line that this driver reads, not an address that begins with `mysql://`.
- **Workers, cron jobs and saved commands** start a program of the build, such as `./api migrate`.
- **A finished program that was not made with Go** runs too. The page then shows no version.

### Python HTTP service

**New in v0.6.1.** Django, FastAPI, Flask or another HTTP service, from GitHub, a ZIP or [CI](CI-CD.md#a-site-from-a-python-project). It needs [inventory schema 38](CLI.md#inventory-schema-38) and [uv from the release package](INSTALLATION.md#upgrading-to-v061).

**Keelstead installs the packages of your project,** in a locked container and only as finished files. Nothing is compiled, and no code of a package runs meanwhile.

| List of packages | What is installed |
| --- | --- |
| `uv.lock` | Exactly these versions |
| `pylock.toml` | Exactly these versions |
| `requirements.txt` | What fits. Without exact versions the page warns, because another day can bring others. A version of the site keeps the packages that it got. |

For Poetry and Pipenv the page shows the command that writes one of these.

- **A package without a finished file is refused by name,** with what usually helps: `psycopg2-binary` or `psycopg[binary]` for `psycopg2`, and `PyMySQL` for `mysqlclient`. CI can also compile it.
- **Packages come only from PyPI.** Send private ones from CI, or put the folder `python_packages` into the ZIP. Keelstead does not touch a folder that the project brings.
- **Packages for development stay out.** Name extras and groups under **Package groups** when you add the site.
- **Your project itself is not installed.** If its code is in `src`, the check suggests the variable `PYTHONPATH=/app/src`.
- **Choose Python 3.13, 3.14 or 3.15.** A new site gets what the project asks for, otherwise 3.14. Another version installs the packages again, as a new version of the site. After CI, whose packages came with the files, the check names those that do not fit.
- **The start command is one program with its arguments, without a shell,** such as `gunicorn mysite.wsgi` or `uvicorn main:app`. `uv run`, `poetry run` and `pip` are refused. Another command needs your password.
- **Your program must listen on `PORT` and `HOST`.** gunicorn and uvicorn do so by themselves. Keelstead sets these two, `UVICORN_HOST` and `UVICORN_PORT`, so you cannot set them yourself.
- **Memory:** a site that you add in the dashboard gets 512 MiB. Each worker of gunicorn is a process with your whole application.
- **The code is read-only.** Only `/tmp`, `/uploads` if you turn uploads on, and the writable folders can change. `python_packages` cannot be writable, and `PYTHONPATH` cannot name a writable folder.
- **A database** gives the site `DATABASE_URL` and the `DB_` names. psycopg and Django read them as they are. SQLAlchemy needs its driver in the address: `postgresql+psycopg://` or `mysql+pymysql://`.
- **A database file of SQLite in the project cannot change.** Put it into a kept folder.

**Django:**

- The check suggests the migration, `collectstatic` and the folders `staticfiles` and `media`, if your project has them. You can change everything.
- **Add your domain to `ALLOWED_HOSTS`.** Otherwise Django answers 400, and the site does not go online. The page warns.
- `DB_HOST` is the folder of the socket. Use it as `HOST` in `DATABASES`.
- Visitors do not get `media` by themselves. Your application or an object store sends these files.

### Static Website

Run on the server from a directory containing a finished `dist/` build. The example uses local HTTPS. Omit `--spa` for a conventional multi-page site.

```bash
SITE=app.keelstead.test
keelstead site create "$SITE" --type=static --spa
keelstead site deploy "$SITE" --dir=./dist --dry-run
keelstead site deploy "$SITE" --dir=./dist --private
keelstead site status "$SITE"
CANDIDATE=$(keelstead site status "$SITE" | awk '/^Candidate:/ {print $2}')
keelstead site activate "$SITE" --candidate="$CANDIDATE" --local --expected-revision=0
```

Supply a nonempty `index.html` and public files only. Keelstead accepts up to 1 GiB, 50,000 entries and 64 directory levels. It rejects links, special files, dotfiles and common private files. Empty directories are omitted. Review build contents for secrets before deployment. Keelstead hashes every file and verifies the copied tree against the original manifest. Replacing the source directory cannot change the live release.

SPA mode sends missing extensionless GET and HEAD routes to `index.html`. Paths containing a period and files under `/assets/`, `/static/`, `/_next/` and `/_nuxt/` skip fallback. Test a deep link and a missing asset before sharing the site.

**From inventory 37** the next release of a static site also finds `about.html` at `/about`, and a file `404.html` at the top is shown, with status 404, at an address without a file. A single-page site shows its start page there instead. Releases from before the upgrade do not change.

For replacement, pass the current `--expected-revision=N` to both private deployment and activation. [Rollback](CLI.md#routing-and-rollback) verifies the retained files before switching.

**Browsers ask before they show a file again, from inventory 37.** Every file is sent with `Cache-Control: no-cache`, so a new version shows at once. An unchanged file is not sent again. For a build that puts a new name on every changed file, set a longer time under **Settings, Cache policy**. It then applies to images, styles, scripts and fonts. Add folders with fixed names, such as `/images/`, to **Excluded paths**, or visitors can see an old file until that time is over.

#### A static site from finished files

**New in v0.5.2.** Send the finished files as a ZIP on **Add site**, take them from a GitHub repository, or let [CI](CI-CD.md#a-static-site) build and send them. It needs [inventory schema 37](CLI.md#inventory-schema-37). It works for sites with many pages and for single-page applications.

- **Your server builds nothing.** The check looks for folders with an `index.html` and asks which one to publish. Only the files in this folder go online. A project that still has to be built is refused with that reason.
- **Refused as a whole:** programs such as `.php` files, because visitors could read their text, and links. Hidden files are left out, except the folder `.well-known`.
- **It warns** about a file that looks like a secret, source maps, a script that is missing from the files, and links to `localhost` on the start page.
- **Serve index.html for unknown paths** is for single-page applications. The check switches it on when the folder has one page that loads a script. You can always change it.
- **Addresses and keys that the browser needs belong in the build.** A static site has no variables on the server. Set them in CI or on your computer, and nothing in them is secret.
- **Settings, Runtime settings** has the start page, the fallback for single-page applications and the page for missing addresses. Saving makes a new version of the same files.
- **Size:** up to 100 MiB sent, 500 MiB unpacked and 50,000 files.
- **A static site has no database, variables, workers, cron jobs or restart,** because nothing runs there.

**Edit files here or with SFTP, from inventory 37.** Open **Files & SSH** and choose **Edit files**. You change a working copy, and visitors still get the version online. An SFTP account opens the same copy as its folder `/site`. **Publish changes** checks the files and shows the page for a new version; **Deploy** puts it online. Rolling back works as before.

- **A newer version** from a ZIP, GitHub or CI, or a rollback, also renews the copy, as long as it has no unpublished changes. Hidden files and `node_modules` that somebody put there count as changes too, although publishing leaves them out. If it has some, they stay, and the page says so. Publishing them then replaces the files of the newer version.
- **No backup has unpublished changes.** Publish what you want to keep.
- **A program such as a `.php` file or a link** keeps the copy from being published. The page names the file.
- **A staging copy** shows its files and cannot change them. Edit on the production site and choose **Try in staging**.

**Old files, from inventory 37.** Once a version from the dashboard or CI is online, only the two newest different sets of files stay. The review names the versions that lose theirs. CI has no review and follows the same rule. They stay in the history, but going back to them needs their files again: deploy them once more. A site that only gets versions from `site deploy --dir` keeps all of them.

### Docker Image

```bash
keelstead site create service.example.com --type=docker --port=8080 --health=/ready
keelstead site authorize service.example.com --repository="${SERVICE_IMAGE%@*}"
keelstead site deploy service.example.com --image="$SERVICE_IMAGE" --private
keelstead site status service.example.com
CANDIDATE=$(keelstead site status service.example.com | awk '/^Candidate:/ {print $2}')
keelstead site activate service.example.com --candidate="$CANDIDATE" --public --expected-revision=0
```

**Its database.** A Docker site from **Add site** has all rights inside its own database, because many finished applications make their tables when they start. It reaches no other database. A site registered in the terminal keeps the usual login, which can change data but no tables.

### Reverse Proxy

Use an existing application with a read-only readiness endpoint. Here a local app listens on port 18141. Replace that example with a service you control.

```bash
SITE=proxy.keelstead.test
ORIGIN=http://127.0.0.1:18141
keelstead site create "$SITE" --type=proxy --health=/ready
keelstead site authorize "$SITE" --upstream="$ORIGIN"
keelstead site deploy "$SITE" --upstream="$ORIGIN" --private
keelstead site status "$SITE"
CANDIDATE=$(keelstead site status "$SITE" | awk '/^Candidate:/ {print $2}')
keelstead site activate "$SITE" --candidate="$CANDIDATE" --local --expected-revision=0
```

Approve an exact origin without credentials, a trailing slash, path, query or fragment. Keelstead accepts the following forms.

- `http://127.0.0.1:PORT` for a dedicated local application on ports 10000–19999. Keep administrative services outside this range and never approve them.
- `https://origin.example.com` for a lowercase DNS name on port 443. Approval requires public IPv4 resolution. Review the printed address. The health check and Caddy dial that address with the original hostname for Host and TLS verification.

For staging, `site authorize --test-upstream` checks the saved source and reserves a distinct URL and pinned address. The check includes approvals and previous route pins of all non-retired environments. Production cannot claim a reserved staging endpoint either. Use a separate test service with its own address if several HTTPS hostnames share one public IP. A managed site hostname cannot be a staging upstream.

For a different destination, authorize it separately and repeat deployment and activation with the current revision. DNS changes require fresh approval and deployment. A previous address that no longer matches the approval cannot be rolled back automatically. A failed health check leaves the active route intact. Rolling back or retiring the proxy leaves its upstream service running.

#### Files Before the Application

Caddy can answer for images, scripts and other built files of a proxied application. This needs [inventory schema 28](CLI.md#inventory-schema-28), and the upstream must be approved as above.

```bash
keelstead site deploy "$SITE" --upstream="$ORIGIN" --files=/srv/build --root=public --dry-run
keelstead site deploy "$SITE" --upstream="$ORIGIN" --files=/srv/build --root=public --private --expected-revision=1
```

**These files bypass the application, including its sign-in.** Anyone who knows an address can download the file. Publish only files that are safe for everyone. The dashboard repeats this warning in every review, with the number and total size of the files. The [static file rules](#static-website) apply, but `index.html` is optional.

Keelstead answers GET and HEAD requests whose path names a file exactly. The application receives everything else, including `/`, directories, missing files, other methods and every WebSocket connection, even at the path of a file. Keelstead never lists a directory. It refuses a file at the health path, because that file would hide a stopped application. If the application is down, the files still work and other requests return HTTP 502.

Later releases keep the files until you replace them or pass `--no-files`. Promoting a staging release without files removes them from production. The promotion review says how many files stop being served. Rollback restores the files of the earlier release. The first staging release starts with a separate copy of the production files. Keelstead verifies them against the recorded checksums first and refuses a damaged copy.

## Caddy version

**From v0.4.4** a site with routing settings needs the Caddy that the Keelstead installer provides. It is tested with 2.11.9. Ubuntu's own 2.6.2 refuses access logs, which every new site has. A site from before v0.4.4 without settings keeps working there. Check `caddy version` before the upgrade.

**From v0.5.2**, on [inventory schema 37](milestones/v0.5.2-plan.md), the next version of every static site needs it too, also with `site deploy --dir`.

## Private preview

**New in v0.4.1.** Choose **Only me for now** on **Add site** to try a site before it has a domain. Keelstead gives it a temporary address such as `site-3f9a1c20.localhost` and never adds it to the public web server configuration. It needs [inventory schema 29](CLI.md#inventory-schema-29) and the dashboard.

- **Opening it.** Choose **Open preview** on the site. It opens in a new tab, through the same SSH tunnel and certificate as the dashboard. Only that browser gets access. The address holds no secret, so typing or sharing `https://site-….localhost:9443` shows "This private preview is closed" to anyone without access.
- **Who can open it.** Only the browser that is signed in to the dashboard. Keelstead checks this for every request. Signing out, an expired session, an agent restart and `keelstead api disable` all end access. So does retiring the site, even if another site gets the same address later. Looking at a preview does not keep you signed in. If **Open preview** is refused, tabs of that site that were already open stay on screen but lose access. Open the preview again.
- **It is a real site.** It has its own database, workers and scheduler. It sends real mail and calls real services. Use test keys for payments and mail until you are ready.
- **Changes work as usual.** Deploy, restart, stop, start, roll back and back up a private site like any other.
- **Limits.** One response, download or upload can take up to 60 seconds, and live connections such as WebSockets end after 60 seconds. So signing out ends open preview connections within 60 seconds. It does not stop the site, its background jobs or work the application has already started. The dashboard has the same limits. Visitors of public sites are not affected. Applications see their address with the port, for example `APP_URL=https://site-3f9a1c20.localhost:9443`.
- **What stays in your browser.** Closing access cannot remove what the browser already saved from the application, such as a page in an open tab.
- **Copies open in the same way.** From v0.4.8 a staging copy and a restored `.test` copy have **Open preview** too. Their address is `https://copy-<ID>.localhost:9443`. They still answer on `127.0.0.1:8443` of the server under their own name. After an upgrade from an older version run `keelstead api enable` once, which adds these addresses. These addresses answer only while the dashboard is on. The rules of the site for redirects, rewrites, headers, protection and cache do not apply there, only on port 8443. A copy starts with its own address as `APP_URL`, so it does not send your browser to the live site:
  - A **restored copy** keeps the saved value. If it is a web address with another name, only the running copy gets its own in place of it. When the copy goes online, the saved value counts again.
  - A **staging copy** gets it only if the live site has `APP_URL` saved. A value that you save for the copy wins.
- **Service workers do not run.** Keelstead refuses to load them on a private address, because a service worker could answer in place of Keelstead's own page. Test offline and push features once the site is online. Keelstead also sets `Cross-Origin-Opener-Policy` on every page, so features that need cross-origin isolation, such as `SharedArrayBuffer`, do not work in a preview.
- **Caddy.** Previews are tested with Caddy 2.11.9, from the package source that the installer uses. Ubuntu's own Caddy 2.6.2 is too old and refuses the new configuration, so the site stays unavailable and other sites keep running. The first activation, the retirement and the first restore of a private site reload Caddy once, like those of a public site.

### Put a private site online

Choose **Put online** on the site and enter its domain. That is the only confirmation. The domain replaces the temporary address once and cannot be changed again this way. A `.test` domain stays local to this server. Visitors cannot reach it.

- **DNS first.** Point the domain to your server before you start. Keelstead refuses a domain without a DNS address. If it points somewhere else, Keelstead asks you to confirm, because a proxy such as Cloudflare looks the same. Right after you add a record, the server can remember the old answer for a few minutes. If the result changes between here, elsewhere and missing before the work starts, Keelstead refuses and you choose **Put online** again. It does not compare individual IP addresses.
- **What happens.** Keelstead starts the same release with the new address, checks it, adds the public route and waits up to 90 seconds for working HTTPS. You can keep using the private preview while it waits. Its workers and scheduler pause during the switch, as in any update. Once HTTPS works, the site takes its new name and the temporary address closes. Its data, `APP_KEY`, workers, scheduler, backups and history stay with it.
- **If HTTPS fails,** for example because no certificate is issued, the site stays private. Keelstead removes the public route again, the private preview keeps working and you can try again.
- **If only the cleanup fails,** the site is already online and stays online. The job says that it needs a check. The old private route can remain in Caddy, but it lets nobody in. Workers and the scheduler stay paused, and Keelstead refuses other changes to the site. Run `keelstead site reconcile` on the server to finish the cleanup and start them again.
- **`APP_URL`.** If it holds this site's own temporary address, Keelstead changes it to `https://` and your domain, with `:8443` for a `.test` domain. In a restored copy, that can also be the temporary address of the original site. Every other value stays, even the temporary address of a different site. No other deployment changes `APP_URL`.
- **Afterwards.** The temporary address stops working, and so does all access to it. Older jobs and audit entries keep the old name.
- **Rolling back.** You cannot roll back to a release from before the site went online if `APP_URL` changed, because its settings are different. Deploy its digest again instead.
- **Restored private sites** go online the same way. Their saved workers and scheduler stay off until you [resume them](BACKUP-RECOVERY.md#resume-suspended-workers), which needs a real domain. Under a local `.test` name they stay off.
- **CI deployment keys** belong to the old name. Create a new key for the domain. From v0.4.6, keys from the page [Set up CI](CI-CD.md#set-up-ci-in-the-dashboard) are stopped with the reason `went_online`, and you can allow them again.

## Names and certificates

**New in v0.4.4.** This needs [inventory schema 32](CLI.md#inventory-schema-32). A production site has one main name and up to 20 further names. A name belongs to one site. Wildcard names are not possible, but an imported wildcard certificate works for the names you add. A `.test` site can have `.test` names. Use **Domains & SSL** on the site or [the command line](CLI.md#names-and-certificates).

- **Add a name.** It redirects to the main name or shows the site. Create its DNS record first. A name without one is refused. If DNS points somewhere else you get a warning, because a proxy such as Cloudflare looks the same. A name that has no certificate after 90 seconds stays and shows `waiting`. If the main name stops answering, the change is undone.
- **Remove a name.** Its visitors lose the site at once, and another site can take it.
- **Change the main name.** The new one must already be a name of the site with a working certificate. Containers start again beside the old one, as in **Put online**, then one reload switches. The old name stays and redirects. `APP_URL` follows if it held the old address. If a step fails before the switch is saved, the old name continues. Staging copies become out of date. **CI deployment keys** made with `ci key` belong to the old name, so create new ones. Keys from the page [Set up CI](CI-CD.md#set-up-ci-in-the-dashboard) continue.
- **Import a certificate.** Give the private key, the certificate and, if you have it, the chain, as PEM and at most 64 KiB together. RSA with 2048 to 4096 bits and ECDSA P-256 or P-384 work, without a password on the key. The certificate must be valid now, for every name you choose. One with e-mail addresses or URIs is refused. You are warned if browsers do not trust it by themselves, which is normal for a Cloudflare origin certificate. The old certificate stays until the new one answers.
- **It takes every name that it lists.** If it lists `www.example.com` and that is a name of the site, it gets the certificate too, also if you chose only `example.com`. The review shows these names. The same happens when you add such a name later. A name that only its wildcard fits keeps its automatic certificate until you choose it.
- **Certificates that reach other sites.** Keelstead refuses one that lists the exact name of another site or of the dashboard. A wildcard is fine: every other site it fits keeps its own certificate. A name that stands in an imported certificate cannot be given to another site.
- **Renewal.** Automatic certificates renew by themselves. An imported one shows `renew_by_hand` from 30 days before its end. Import the new one in the same way.
- **Return to automatic HTTPS.** Caddy gets the automatic certificate first. **Visitors have the imported one until then,** and then a second reload switches. If Caddy still has a valid automatic one, one reload is enough. If one is missing after 90 seconds, nothing changes and the job fails with `https_failed`. Names in the same imported certificate must return together. The review names them.
- **Lost certificate or protection files.** If files in `/etc/caddy/keelstead/.certificates/` or `.protection/` are missing or damaged, for example after a restored disk snapshot, run `keelstead site reconcile`. It writes them again from the inventory. If Caddy could not start without them, start it afterwards.

Every change here reloads Caddy once, and a return to automatic HTTPS mostly twice, which can [end open connections of any site](#switching-traffic). Changing several names together needs one reload.

## v0.2 promotion workflow

The development CLI supports [private PHP, Go, Node.js and Docker previews](CLI.md#preview-a-container-site) and [private static previews](CLI.md#preview-a-static-site). Allocate on a `.test` hostname and launch the approved baseline digest. Build the next image in CI and test it on the existing staging hostname. Staging uses separate settings, starts with empty resources by default and blocks [outbound requests](SECURITY.md#staging-visibility). For a migration rehearsal with production records, use [masked PostgreSQL seeding](CLI.md#seed-staging-with-masked-postgresql-data) in place of ordinary allocation. Keep test dependencies inside the application. For [proxy previews](CLI.md#preview-a-reverse-proxy), approve a separate test service instead of launching an image.

[Promote a tested release](CLI.md#promote-a-tested-release) with `site promote STAGE PRODUCTION`. Review the candidate using `--check` and repeat with the returned `--confirm` token. The token detects changes to the reviewed deployment. It is neither a credential nor a substitute for application tests. The reviewed plan includes the [production worker and scheduler](CLI.md#production-processes) configuration. Changing either requires another preview.

Apply these steps to each application type. Skip database, migration, worker and scheduler steps when the site has none. For a proxy, require a separate approved test upstream before activating staging. Promote a tested routing policy with the production target explicitly validated for that environment.

1. **Clone.** Capture the source deployment revision, artifact digest and configuration revision. Provision a restricted route and isolate all assigned resources. Use fixtures or sanitized data. Disable live callbacks, payments, email and scheduled work. Verify isolation before admitting testers.
2. **Test.** Exercise the relevant checks, such as a Go API request, PHP migration, static asset and deep link, container probe or proxy response. Record the exact digest and result. A different candidate invalidates that result.
3. **Check production.** Acquire the production operation lock and compare the live deployment and configuration revisions with the recorded baseline. Hold the lock through activation. If a hotfix or configuration change landed, stop before backups or migrations. Preserve staging, reconcile the changes and retest against a fresh baseline.
4. **Protect data.** Verify that you have a usable off-host recovery point and coordinate writers for a [consistent capture](BACKUP-RECOVERY.md#encrypted-backups). After confirmation Keelstead takes an additional encrypted local production backup and checks its ciphertext. It prints the backup ID. The writer lock excludes other Keelstead changes, but cannot pause application writes. Keelstead runs outstanding approved commands against production with the migration role and the staged image. It records each result separately and rechecks the journal. Defer destructive changes until the rollback window closes.
5. **Check readiness.** Verify the candidate with production settings, using an HTTP probe, file manifest and path checks, or approved upstream check as appropriate. Keep candidate schedules disabled. A failed candidate leaves the previous route intact.
6. **Switch traffic.** Keelstead checks both routes again, drains the scheduler and then all worker groups, changes the production Caddy target and verifies HTTPS. After the revision commits, Keelstead starts the workers on that release and drains the old web container. A missing scheduler waits until all required workers are running. If draining times out, the existing route stays in place. If process startup fails after commit, the new web revision stays live. Check process status and run `keelstead site reconcile` before retrying.
7. **Verify.** Check the public route and active revision. Where applicable, verify workers, scheduler and a production record created after cloning. Commit the resulting deployment revision and retain the previous release and configuration for rollback.

### Recover an interrupted promotion

Inspect `site status` and `site migrations` for both environments. Run `keelstead site reconcile` to resolve an interrupted one-off, switch or drain. A live one-off must finish first. A recovered switch may leave a private promotion candidate. Run reconciliation again to retire that candidate. Ordinary activation of a promotion candidate is refused. From v0.4.5 the agent does this itself for a promotion from the dashboard.

If a compatible migration succeeded before a later step failed, it remains applied. Resolve uncertain results against the application's own ledger. Preview again and supply only the remaining commands. Reconcile a committed switch with pending cleanup before taking further action. A successful promotion makes the old staging baseline stale.

## Failure rules

| Event | Operator-visible outcome |
|---|---|
| Staging came from revision 10, production is now 12 | Block promotion even if both revisions use the same image. Show the conflicting revision and require a refreshed baseline. |
| Migration result is uncertain | Pause and reconcile migration history before retrying. Keep the old compatible app available. |
| Reload or health check fails | Keep or restore the last healthy routes and verify actual traffic. |
| Process stops mid-switch | Compare the job journal with Caddy's active backend or file root, the recorded revision and any running processes. Resume safely or pause with an explicit recovery action. |
| Rollback requested | Check schema compatibility where applicable. Restore the prior image, static root or route. Preserve current uploads and database contents. Record a new deployment revision. |

A database restore is a separate operation with a named recovery point and destination. See the [restore procedure](BACKUP-RECOVERY.md).
