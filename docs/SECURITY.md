# Keelstead security and trust boundaries

[Roadmap](ROADMAP.md) · [Architecture](ARCHITECTURE.md) · [Recovery](BACKUP-RECOVERY.md)

The first deployment assumes one trusted server owner. An unrelated tenant hosting service would require a separate review.

**Current scope.** The [v0.1.6 build](milestones/v0.1.6.md) checks host ownership, inventory, key proof and recovery completion for site commands. Container preview requires a digest-pinned reference. Static preview reads the build directory. Proxy preview checks site-specific approval. No preview publishes a route.

The [restricted deployment entry](CI-CD.md#prepare-the-host) uses an OpenSSH forced command with `restrict`. Protect the host binary, system SSH configuration and authorized keys as root-owned files. Use one dedicated key per site. CI requests use a strict grammar and never pass through a shell interpreter in Keelstead. Hostname, site UUID, visibility and key fingerprint come from the installed entry. The deployed image still receives application privileges and settings. Revoke access by removing the complete key entry. From v0.4.6, the entry of a new key names only the site and the key, and a [list in the inventory](CI-CD.md#set-up-ci-in-the-dashboard) decides whether it works. Stop takes effect at once and needs no change to the SSH file. A stopped or removed key stays blocked even if its entry is put back. A version that is being switched on goes back if its key is stopped before the switch is saved. To add a key, Keelstead only reads the settings of the SSH service with `sshd -T` and refuses if it accepts more variables from a client than those for language and color. If the service was not used since the server started, `sshd` names its empty folder `/run/sshd` as missing. Keelstead then makes this folder with the rights 0755, as the service does itself, and asks once more. It changes nothing else of the SSH service. Test revocation and rotate secrets if a publisher or deployment key is compromised.

Treat every static build file as public. Keep private data outside the build directory. Keelstead copies regular files into a release directory, rejects links and keeps the manifest outside Caddy's document root. From v0.5.2, files sent by ZIP, GitHub or CI follow a second rule: hidden files, private keys, database dumps and `.env` files are left out and named, and only the hidden folder `.well-known` is published. Any other file that looks like a secret, such as `secrets.json`, only gets a warning in the check, and it is published if you go on. Retained releases remain on disk after retirement.

**Files before a proxied application are public too.** Caddy answers for them, so they skip the sign-in and every other check of the application. Reviews show their number and total size before you confirm. A [release folder](CLI.md#release-folders) limits what visitors receive, but it does not protect a secret inside that folder. For PHP, serve `public` or its equivalent. The project folder (`.`) can expose files such as `composer.json`.

Approve only a dedicated application origin. The [proxy policy](DEPLOYMENT.md#reverse-proxy) pins a destination per site. A local port may be reused after its service stops. Retire or replace the proxy before reassigning that port. Never authorize an administrative endpoint. The [rules on addresses](#destinations-of-a-reverse-proxy) refuse the known ones.

The current operator has root access. SQLite stores encrypted setting values and database credentials. Docker receives plaintext at runtime and privileged users can read container metadata. CLI output filtering covers known secret values on a best-effort basis. Keep secrets out of logs, command arguments and images.

Only containers using a managed database receive a read-only mount of `/var/run/postgresql`. Keelstead prepends [PostgreSQL 16 authentication rules](https://www.postgresql.org/docs/16/auth-pg-hba-conf.html) for the generated roles. They require SCRAM over the socket for the assigned database and reject other databases and TCP. The migration role owns the database. [Default privileges](https://www.postgresql.org/docs/16/sql-alterdefaultprivileges.html) let the application use tables and sequences created by that role in `public`. Retirement disables both logins and ends their sessions.

## Private container settings

The root operator approves one repository for a site. Launch requires the approved repository, a pinned SHA-256 digest and the host Linux architecture. The adapter checks Docker's reported repository digest and image ID. Choose a trusted publisher and review the digest independently. Image signatures are outside this build. Private images need a [saved credential](#private-images).

Each candidate uses a dedicated bridge and one [loopback-only port mapping](https://docs.docker.com/engine/network/port-publishing/). Local processes can reach the endpoint. Production bridges permit ordinary outbound traffic. Keelstead assigns each new release a `/26` from `10.246.0.0/16`. The pool has at most 1,024 such networks. Docker networks, including existing `/29` releases, and host IPv4 routes exclude any overlapping block. During a switch the old and new releases need separate networks. Keelstead refuses a launch if no block is available.

A `/26` has 61 container addresses after reserving the network, broadcast and gateway. Web and scheduler leave [59 worker addresses](CLI.md#production-processes) across all groups. Existing `/29` bridges have five container addresses and keep their original size until release replacement. Keelstead checks the actual bridge before increasing demand and counts other attached endpoints, including unfinished drains. A separate Docker client can still consume an address between inspection and startup. Keelstead reports Docker address exhaustion explicitly.

The [bridge policy](INSTALLATION.md#upgrading-a-v015-test-host) drops new connections from `ks-app-*` interfaces to the host, including SSH. It blocks forwarding to `169.254.0.0/16` and `fd00:ec2::254`. Review additional provider-specific destinations separately. One-offs run with networking disabled. Legacy containers need a rolling replacement to adopt the new bridge policy. A private launch leaves routing unchanged. The explicit `--local` activation binds to loopback and uses the Caddy CA. Only use `--public` for an approved internet-facing hostname. Keelstead sets UID and GID 65532, drops all capabilities, enables no-new-privileges, uses a read-only root filesystem with 32 MiB of temporary storage at `/tmp` and rejects image-declared volumes, except those that are a [kept folder](#docker-images-with-data) of the site. Defaults are 256 MiB of memory, half a CPU and 128 processes. Only the optional [uploads directory](CLI.md#persistent-uploads-and-memory) and kept folders persist application file writes across releases. The restart policy is `unless-stopped`. The adapter checks ownership labels before cleanup. The remaining access and isolation controls describe the target design.

### Other network rules

The file of `nftables.service` on Ubuntu removes every rule of the server when it is loaded. The service is off unless you enable it.

- **After a restart or reload of that service,** the bridge policy is loaded again at once, from v0.4.5 on. No site stops for it.
- **After its first start, after a stop and after `nft flush ruleset`,** it is not. Run `keelstead network protect --apply`. `keelstead doctor` reports the missing rules.
- **Docker's own rules** are removed too. They keep sites apart from each other, and Keelstead cannot load them. Restart Docker after each of these, which interrupts the sites. So avoid this service on a server with sites, or enable it before a reboot: then it runs before Docker.

### The firewall of the server

**New in v0.8.1.** The dashboard shows and changes the firewall through UFW, the firewall that Ubuntu brings. It stays off until an administrator turns it on under **Security → Firewall**. Every change needs the password and, with two-factor login, a code.

- **Turning it on** refuses all incoming connections except the web (80 and 443, also UDP 443 for HTTP/3), the ports where SSH really listens, file transfer on 2222 while an account is on, and the programs you tick. If you already have a rule for one of these ports, Keelstead leaves that rule as it is. A rule that opens every port for one address or one network interface does not count, so these ports are opened beside it. What UFW already has for outgoing connections stays, which is to allow them unless you changed it.
- **Ports that Docker publishes stay open.** Docker has its own rules, which come before those of UFW. Keelstead publishes its containers only on the server itself, so this is only about containers you started yourself. Publish those on `127.0.0.1` to close them.
- **A change that could lock you out is undone after two minutes** unless somebody chooses **Keep**. That is every change that turns the firewall on, or closes or narrows SSH, 80 or 443. An open SSH connection goes on even if the new rules would refuse it, so it proves nothing. At least one address that was connected by SSH before the change must be let in by the rules, or connect once more. Otherwise **Keep** asks for that first. Strangers who try passwords over SSH at that moment do not matter. Keep and Undo need only a signed-in administrator.
- **The undo needs only the disk.** `keelstead-firewall-undo.timer` starts it, so it also works while the agent is stopped. After a restart of the server within the two minutes the change is undone at once. `keelstead doctor` warns if the two units are missing. Until they are there, such a change is refused.
- **Rules from the terminal stay.** They are in the list with the word Terminal. Keelstead can change simple ones, which makes them its own. Others, for example with a network interface or `limit`, are only shown. A rule that changed since you saw it is not touched.
- **Keelstead only uses single UFW commands.** It never uses `ufw reset`, never writes the files of UFW and never starts `nftables.service`, which would [remove the rules of Docker](#other-network-rules). The rules between sites and server stay beside it.
- **IPv6:** if UFW leaves it out while the server uses it, Keelstead does not turn the firewall on, because every port would stay open there. Set `IPV6=yes` in `/etc/default/ufw` first.
- **If you turn on file transfer later,** add a rule for port 2222 yourself.
- **If UFW is missing,** run `sudo apt install ufw`. If another firewall such as firewalld is active, Keelstead changes nothing.

If you are locked out after all, use the console of your provider and run `sudo ufw disable`.

### The public address of the dashboard

**New in v0.8.1.** The dashboard always answers through the SSH tunnel. Under **Security → Panel access** an administrator can also give it an address on the internet, such as `panel.example.com`. This is off at first. Turning it on needs the password and, with two-factor login, a code. It needs [inventory schema 40](CLI.md#inventory-schema-40).

**What the password alone costs:** then only the password of an account keeps strangers out, and the sign-in page is open to everybody. Everything below is your choice and off at first.

- **Basic authentication:** one name and password for the whole team, asked before the sign-in page. Private previews have names of their own, where a browser would not send it. There the session of the dashboard is asked for. Keelstead keeps only a hash, sealed, and never shows the password again.
- **Only these networks:** everybody else gets a refusal. If you leave out the address you are using, Keelstead saves it and says that you need the tunnel from now on.
- **Two-factor login** belongs to each person, in the account settings.
- **Session timeout:** 15, 30 or 60 minutes without activity, for the tunnel too. After 12 hours everybody signs in again.

**Turning it on** takes three steps: the domain leads to this server and nothing else here uses it, Caddy gets a certificate, and the address answers when this server tries it. If one fails, everything is as before and the page names the step and the reason. Caddy renews the certificate. The [alert](JOBS.md#alerts) for certificates covers it.

**The tunnel does not depend on it.** The address has its own state file and its own block in Caddy. Whatever is wrong with the domain, the certificate or the protection, the tunnel still works. `keelstead api public --off` also works without the agent and the dashboard. `keelstead api disable` stops the dashboard at both addresses. The public one then answers only with an error and keeps its name until you turn it off.

What holds at the public address:

- **Every path is guarded,** also static files: before anything answers, the agent checks host name, networks and basic authentication. If the agent does not answer, nothing does. Another host name gets an empty 421. HTTP only redirects.
- **A session belongs to the address where it began.** The cookies have different names, and the agent refuses one of the other address. Turning the address off ends its sessions.
- **The address of a visitor comes from Caddy.** What a visitor writes into that header is replaced. Only if the connection comes from a network of Cloudflare does Keelstead believe the address that Cloudflare reports. That list is the same as for sites.
- **No site can take the name,** also not as a further name, a redirect or a wildcard, as long as the address is on.
- **Browsers remember HTTPS** for 30 days and only for this one name (HSTS). Nothing is cached, and search engines are asked to stay away.
- **The page for the first account** never answers there.

**Wrong passwords at the public address** count for the address of the visitor. IPv6 counts by /64, and from 16 on also by /48. The wait doubles from one second to 15 minutes and is forgotten after an hour. They never touch the count of the tunnel, and a new address never waits for the mistakes of others. After 20 wrong passwords of strangers in an hour for one account, each address that was wrong waits longer. A browser that signed in before has a count of its own for 90 days. Its cookie opens nothing. With two-factor login the page sends the password first, which counts as wrong until the code comes. Then that is taken back.

**What remains:**

- The passwords are checked one at a time. The tunnel and people who are signed in come first, then known browsers, then strangers. Somebody with very many addresses can still keep a browser that never signed in from getting a turn. Use a known browser, the tunnel, or limit the networks.
- At most 64 requests are open at this address at once, and at most half of them from one visitor address. A flood from a few addresses can fill it. The private previews below it have 512 places of their own, as one page can load 250 files at once. The tunnel has places of its own too.
- Each password that a stranger tries costs the server 64 MiB of memory and some processor time for a moment, one after the other. `keelstead operator reset` waits up to 15 seconds for its turn. If it is still busy, run `keelstead api public --off` first.
- Sites and previews below the panel domain, such as `app.panel.example.com`, count as the same site for a browser. They cannot read or use your session, but a hostile one can sign you out by filling up your cookies. Give sites of other people another domain.
- People behind the same router or VPN share one count.
- A long answer of a private preview that began before you signed out may run to its end.
- Basic authentication is checked with every request, and a wrong one waits like a wrong password.

**Private previews** open there too if `*.panel.example.com` also leads to this server. Each has its own name, its own cookie and the same [guard](#private-previews), and gets its certificate when somebody opens it first. Only names of sites that exist can ask for one. Every certificate is listed in [public logs](https://certificate.transparency.dev/), so these names, and with them the IDs of the sites, can be seen by everybody. They open nothing. Without that DNS record they open only through the tunnel.

**A private WordPress site** knows one address, `site-….localhost:9443`, and saves it in its database. When it is opened below the panel domain, the settings file of Keelstead changes the other address to this one in everything that the browser sends, and back in the pages, styles, scripts, JSON and XML that it gets. So the database keeps one address, whichever one you work at. Files to download stay as they are and name the saved address. It needs the WordPress files of v0.8.1. A site from before gets them with the next change of WordPress, a plugin or a theme in the dashboard. Until then it opens through the tunnel.

### Files and signals of a site

Keep `/etc/caddy/keelstead/` and its site directories root-owned. They select the live backend. The CLI checks the recorded image, ownership labels and port mapping before lifecycle operations. Log filtering is best effort. Prevent applications from writing credentials to stdout or stderr.

### Staging visibility

The development CLI requires a `.test` name and local HTTPS for every preview. Processes with access to host loopback can reach them. Staging receives no inherited settings, credentials, deployment grants or upstream approvals. The only repository grant it can take from production is that of Keelstead's own PHP image, for a site from files. A new repository grant must match the source. Keep credentials out of images and static bundles. [Proxy previews](CLI.md#preview-a-reverse-proxy) require an explicit test upstream with a dedicated URL and pinned address. Different endpoints can still lead to the same application behind a load balancer. Verify the backend and its data, integration settings and access controls independently. Container network controls do not apply to an external service.

[Optional database seeding](CLI.md#seed-staging-with-masked-postgresql-data) copies production data before masking. Review all retained columns, including embedded data and identifiers, before granting access to a preview. A rule for every column cannot guarantee anonymity. An interrupted copy can leave a sensitive dump or unpublished database. Restrict access and remove those remnants after verifying their identity.

Staging bridges use `ks-app-s*`. The host policy drops forwarded IPv4 and IPv6 traffic from those interfaces and denies new connections to the host. Caddy can still receive responses to loopback requests. The resolver uses container loopback to prevent forwarding external queries through Docker. Keelstead checks the live rules and managed files, and verifies the candidate bridge and resolver before start and at readiness. The host still pulls approved images. One-off containers run without networking. PostgreSQL uses its Unix socket and environment-specific roles.

Keep the managed service enabled and the rules loaded throughout the lifetime of the previews. A privileged operator can change live firewall rules outside Keelstead. Checks at deployment and in `doctor` cannot enforce continuous protection against host changes. The outbound policy does not govern code running in a visitor’s browser, secrets baked into images or application jobs writing to local storage. Use synthetic fixtures, test keys and disabled delivery and scheduling settings.

### Application integration isolation

[Staging controls](CLI.md#staging-integration-controls) select disabled adapters for mail, payments, webhooks, queues and scheduling. Keelstead checks new settings before writing a revision, checks stored settings when assembling the process environment, then verifies Docker’s effective settings before startup. Missing or duplicate managed controls fail the launch. This also covers one-offs and commands using migration credentials.

The following keys must be absent or empty in staging. Matching is case insensitive.

- Mail settings include `MAIL_URL`, `MAIL_HOST`, `SMTP_URL` and `SMTP_HOST`.
- Payment settings include `STRIPE_SECRET`, `STRIPE_SECRET_KEY` and `PAYPAL_CLIENT_SECRET`.
- Callback and queue settings include `WEBHOOK_URL`, `WEBHOOK_SECRET`, `QUEUE_URL`, `REDIS_URL` and `SQS_QUEUE`.

These checks cover known settings. They cannot identify arbitrary credentials or suppress arbitrary code inside an image. Keep the outbound block enabled and use test-only data and credentials. Wire custom schedulers and workers to the managed controls and verify that they skip execution. Build applications without precompiled live configuration.

[Production process commands](CLI.md#production-processes) run with the application identity, network policy, uploads and runtime credentials. Command arguments are visible in the inventory and Docker metadata. Pass secrets through managed settings. Keep scheduling out of the web entrypoint and disable external copies. Keelstead can enforce ownership only for scheduler containers it manages on this host.

For all five preview types Caddy appends a Content Security Policy to existing policies. Browser connections, scripts, frames and form submissions are restricted to the preview origin. The policy permits inline scripts and styles, plus data and blob images. External assets may need local substitutes. Caddy sets `Cache-Control: no-store` and `Referrer-Policy: no-referrer`. Top-level navigation and clients that ignore browser policies remain outside these restrictions.

Staging probes and proxied requests include `X-Keelstead-Environment: staging` and `X-Keelstead-Integrations: disabled`. These are advisory hints. Never authorize access based on them. Configure a separate test service for proxies. Keelstead cannot change another server’s credentials, network or scheduler.

### Calls to sites on the same server

When a hostname resolves directly to this host, a managed application container cannot open an HTTPS connection to it. This includes callbacks to its own public URL and requests to a neighboring API on the same VPS. A browser reaching the site successfully does not prove the application can make the same request. One-off commands also lack network access.

Keep the host restriction for v0.2 staging. Use in-process test doubles for callbacks and API dependencies. A blanket exception for port 443 would let staging call production services on this host. Treat any future exceptions as an explicit per-environment design decision.

## Access and isolation

- Keep the browser API unprivileged. Standard [Docker daemon access grants root-level control](https://docs.docker.com/engine/install/linux-postinstall/). Restrict it to the host component and trusted administrators. Never mount the Docker socket into application containers.
- Restrict management actions to recognized operations and validated resource IDs. Resolve mount paths, network bindings and service names from approved records. Keep build and application code out of privileged host processes.
- Separate runtime identities, storage, database roles, queue destinations and configuration by environment. Restrict staging access before activation. Deny live delivery integrations by default.
- Keep production credentials out of build and test jobs. Authorize the [CI deploy job](CI-CD.md) to submit an approved image digest for a specific site and environment over SSH. Verify the host identity. Do not grant shell, Docker, settings, migration or deletion access. An approved image still runs with application privileges, so protect publishing rights separately.
- Run [one-off commands](CLI.md#one-off-application-commands) in a short-lived restricted application container. Authorize migrations separately. Do not persist secret values, raw command arguments or environment file contents in job records. No shell is added, and a command is finished only when its container has stopped.
- For Static Website, publish an explicit build directory with a verified manifest. Reject absolute paths, path traversal and symbolic links. Never publish private files such as environment files or repository metadata. Give Caddy read-only access to the release directory. The [Caddy site root](https://caddyserver.com/docs/caddyfile/directives/file_server) alone does not isolate files.
- For Reverse Proxy, restrict targets to operator-approved destinations. Keep management endpoints off limits, separate staging and live destinations, and validate every route change before activation.
- On each managed application database, revoke the default public connection grant and explicitly allow only approved roles. Match the [PostgreSQL privileges](https://www.postgresql.org/docs/current/ddl-priv.html) with [local authentication rules](https://www.postgresql.org/docs/current/auth-pg-hba-conf.html). Test both directions between production and staging. Reserve schema changes for a migration identity.
- Before team access, enforce site-scoped permissions in the API and agent, require strong authentication and log the actor, target, time, outcome and revision for each change. Redact secrets from logs, errors and support bundles.

## Local job agent

The optional [local job agent](JOBS.md) runs as root. Filesystem access to its `0600` Unix socket inside a private `0700` directory is the local trust boundary. The agent sets the root CLI actor to `local-root`. Keep the socket private. Remote operators and applications have no direct access.

Only root can read and write `queue.db` and the host signing key.
Signatures detect corruption, mismatched files and program faults.
Root can delete rows, sign new records or retire a site directly. Under
the [v0.3.13 decision](milestones/v0.3.13-plan.md#a2-prove-the-return-to-v0312-before-any-new-write)
of 22 December 2026, record findings that require direct root edits to
the queue or key. Stop if normal dashboard, API or CLI use, a crash,
restore or version change can produce the same result. This exception
leaves the other release checks unchanged.

The queue encrypts the typed payload with XChaCha20-Poly1305 under a key derived from the host key. Associated data binds the request ID, version and inventory target. A separate keyed fingerprint detects conflicting ID reuse. The agent stores it in the local queue and in the schema 24 inventory. The journal contains no queued command arguments. Terminal transitions clear the payload, including on cancellation or review. SQLite uses [secure deletion](https://www.sqlite.org/pragma.html#pragma_secure_delete) and a delete-mode journal. This cannot erase earlier disk snapshots. Protect offline copies separately. Status exposes operational metadata and coarse results. Never submit secret settings, recovery keys or restore keys.

## Step A isolation

The [optional probe](INSTALLATION.md#optional-management-probe) has a [dedicated systemd service](../packaging/systemd/keelstead-api.service). Caddy alone serves the loopback management route. It passes requests over a [systemd socket](../packaging/systemd/keelstead-api.socket) to a service with a private network namespace and only Unix sockets. The agent uses a separate restricted socket and checks the API peer identity. The agent enforces [session controls](milestones/v0.3.4-step-b.md#session-contract) and [redacted job reads](milestones/v0.3.8-job-history.md). The sole signed-in administrator can see all current environments and job summaries including terminal jobs. Job reads omit actor IDs. The audit retains the actor. [Typed actions](milestones/v0.3.9-rollback.md#shared-action-rules) require a reviewed plan and operator-bound retry key. Missing targets and unauthorized targets both return HTTP 404. No operation accepts a domain as its read identifier. The API can see a password submitted through it and active browser credentials. Keep access limited to an SSH tunnel. Use [local recovery](CLI.md#management-probe) if compromise is suspected. A missing API identity or invalid runtime directory keeps this channel unavailable without disabling local CLI jobs.

The [original Linux checks](milestones/v0.3.4-step-a.md) and [dev.2 recovery checks](milestones/v0.3.4-step-a-recheck.md) cover startup restrictions, saturation and port clashes. The API unit hides other users' processes, restricts system calls to the native system service set, protects the clock and hostname, disallows realtime scheduling and hides `/srv/keelstead-public`. Management hostnames are reserved across ports, including on restore. The loopback listener rejects a different HTTP host with 421. Keep the Caddy signing root out of the workstation's system trust store. The browser probe uses a dedicated profile. Omit the local policy and service runtime files from restore media.

### What the dashboard asks for

**New in v0.4.1.** The server decides which actions need your password or a typed domain, and lists them in each review. The screens hold no list of their own, and a request without them is refused. The [approved table](milestones/v0.4.1-plan.md#passwords-and-confirmations) has every action. In short:

- **The password** is needed where data can be lost, copied or redirected: migrations on a database that already existed, changing or removing a variable, copying production data to staging, ending scheduled backups or their off-server copies, and downloading the audit. From v0.4.7 also letting a schedule delete its old backups, or keep them for a shorter time, and turning a schedule off. Only changing how often it runs is one confirmation.
- **The password and the domain** are needed to retire a site, approve the address of a proxy that was only registered or publish a private service.
- **The password alone** is needed from v0.7.1 to add a reverse proxy, to change its destination, health path or Host, and to let it follow DNS. The review names the exact address and says if it is on this server or in a private network. Turning the following off needs nothing.
- **Neither** is needed to restart, stop, roll back, deploy an update or create a new site. Someone at an unlocked computer can do these. Sign out when you leave it.

### Accounts and roles

**New in v0.8.1.** Several people can have an account, each with a name, an email, a password, a role and sites. An administrator always has all sites. Everybody else has the chosen ones or all of them. The [table of roles](milestones/v0.8.1-plan.md#what-each-role-may-do) says what each role may do.

- **One check stands in front of every action.** The agent asks it for each request, before any other code of that action runs. It reads the role and the sites again each time. An action without an entry in the table is refused for everybody.
- **A site that somebody may not see does not exist for them.** The answer is the same as for a site that was never there. Lists of sites, jobs, releases, CI keys and the audit trail leave it out, and so do their totals.
- **A staging copy belongs to its site.** A site that was restored beside its original belongs to the original as long as the backup it came from is on this server.
- **A change works at once.** A new role, other sites, a disabled account or its end count from the next request, also in an open window. Jobs of that person that still wait are cancelled. One that runs finishes. Nobody else's work is touched.
- **The last active administrator stays.** That account cannot be removed, disabled or given another role.
- **Wrong passwords make only this account wait.** An email without an account gets the same answers and the same waits, so nobody learns which emails exist.
- **Removing somebody** keeps the name for the audit trail and frees the email. The days on which staging copies of that person end go to the administrator who removes the account.
- **What stays after a removal.** CI keys, SFTP accounts and database logins belong to a site, not to a person. The page lists those of their sites before you remove somebody. Change the ones that the person knows.
- **Root in the terminal** can always create, reset, sign out and list accounts. Accounts are in no backup.

### Alerts by email and Slack

**New in v0.8.1.** Keelstead can send alerts through Brevo, a mail server or Slack. Without one of these it sends nothing and asks no site.

- **The key is checked before it is saved.** The service has to accept a test message first. The key waits in the memory of the agent until Save, for ten minutes at most, and ends with the session. Then it is sealed like every other secret. No answer, log, audit entry or message has it.
- **Password and code** are needed to save, replace or remove a service, because it decides who hears of a problem. Adding, changing and removing an alert needs the code where two-factor login is on. What to report and how often a site is checked need nothing. Only administrators change these, except the check of a site, which its site managers change too.
- **Addresses.** The agent connects to `api.brevo.com` and `hooks.slack.com` over HTTPS, and to nothing else for this. A mail server is a name that an administrator types. It can be on this server or in a private network.
- **A mail server needs encryption.** Port 465 uses TLS from the start, and every other port has to offer STARTTLS. The certificate has to be valid for the name. Otherwise neither the password nor a message is sent, and the page says why.
- **What a message contains:** the name of the server, the site or service, what happened, when, and where to look in the dashboard. It never has a line of a log, a measured value, a setting or a password. An alert for a value names the threshold.
- **Who gets what.** Administrators get everything, and site managers what is about their sites. Everybody can turn it off for themselves. Users and viewers get nothing, and neither do disabled accounts and those without an email. Slack gets everything, so everybody in that channel sees the names of all sites.
- **A server that is down cannot send.** Let a service outside watch it too.

[When alerts are sent](JOBS.md#alerts) has the details.

**What needs a password.** Every change of the team needs the password of the administrator who makes it, and the code while their two-factor login is on. For your own account, name, time zone and notifications need nothing more. A new email or password needs your present password. Where a code is needed too, the answer never says which of the two was wrong.

**Sessions.** Account settings lists your own sessions with browser and last use. You can end one or all others. A new password ends the others too. A session ends after 30 minutes without use and always after 12 hours.

**The audit trail** names who did something, also after the account is removed. You can filter it by person and site. A site manager sees and downloads only the entries of their own sites. Entries from before v0.8.1 have no name.

### The first account

**New in v0.8.1.** On a server without an account, `keelstead api enable` prints the address of the dashboard and a setup code. Open the address through the tunnel, then enter the code, your name, your email and a password. You are then signed in as administrator.

- The code has 12 characters without look-alikes. It works once, for 30 minutes. Five wrong codes end it. `keelstead operator setup-code` prints a new one.
- The server stores only a digest of the code.
- Until the account exists, the dashboard answers this page and nothing else. If two people send the same code at once, one of them gets the account.

The account from v0.7.1 signs in with its password as before. The dashboard then asks for a name and an email. After that, sign in with the email.

### Two-factor login

Each account has its own two-factor login. The commands below take the email of the account when there is more than one.

**New in v0.4.3.** With two-factor login on, signing in needs your password and a code of six digits from an authenticator app. It needs [inventory schema 31](CLI.md#inventory-schema-31). It is off until the operator turns it on.

- **Turning it on** needs the password, then one code from the app. Nothing is active before that code. The key is shown once, for ten minutes at most, and only to that session. Every other session ends. There are no printed recovery codes: the way back in is the terminal.
- **The codes** follow [RFC 6238](https://www.rfc-editor.org/rfc/rfc6238), with a new one every 30 seconds. One step early or late is accepted.
- **Each code works once,** for signing in and for confirming an action together. The step of the last code is stored in the same transaction as the session. A code from an earlier step no longer works either.
- **A wrong password and a wrong code give the same answer.** A missing code is refused before the password is checked. From v0.4.8 the page asks for the code on a second screen, which therefore also comes after a wrong password.
- **Wrong codes have their own wait,** which counts only when the password was right. The fifth wrong code in a row means 15 minutes, the sixth 30, and each one after that an hour. Restarting the agent, waiting or resetting the password does not end the count. A right code does. The next sign-in warns that someone used the password with a wrong code. **Reset the password if that was not you.**
- **Turning it off** needs the password and a code. From v0.4.7 it is possible at any time, and saved tokens keep working. Up to v0.4.6 Keelstead refused it while one was stored.
- **The phone is lost:** run `keelstead operator two-factor --remove` as root on the server. If you are locked out by a wait and did not enter wrong codes yourself, run `keelstead operator reset` first. The removal ends every session and is written to the audit. If wrong codes were entered with the right password, it says how many and when the last one was. The next sign-in cannot warn any more. **If that was not you, run `keelstead operator reset` before you sign in again:** until then the password alone is enough. `keelstead operator reset` changes the password only and keeps the second factor.
- **The key** is stored in `queue.db`, encrypted with a key derived from the host key. It is never in a job, the audit, a log or a host backup. Set it up again after a restore on a new server.

**From v0.4.7 two-factor login is a free choice.** Every feature of the dashboard works without it. Tokens for [private images](#private-images), GitHub and Composer can be saved, replaced and used while it is off. Saving or replacing one needs the password, and also a code while two-factor login is on. Up to v0.4.6 the dashboard refused all of this while it was off.

**What someone with only the panel password can reach while it is off.** They also need a way to the dashboard, which is an SSH tunnel to this server. Then they have everything that you have:

- **Your sites:** deploy, change, stop and retire them, read their logs, and run a command of their own in a site. Such a command can read the variables and the data of that site.
- **Your saved tokens, by using them:** see the commits and check the files of every repository, load every Composer package and deploy every private image that a token opens. A repository or an image that they deploy can be read by the site that runs it, and so by them. The token itself is never shown, not even to them.
- **The token's place:** replace a saved token with their own. Afterwards your server downloads with it.
- **Two-factor login itself:** turn it on with their own phone. You get back in through the terminal: first `keelstead operator reset`, then `keelstead operator two-factor --remove`.

So give each token read access to only what this server needs, choose a long password that you use nowhere else, and turn two-factor login on if you can. While it is on, the password alone opens none of this.

**What it does not protect against:**

- Someone with root on the server, or a compromised agent. A compromised API can still use the session of an operator who is signed in, or pass on a code the moment it is typed.
- A false sign-in page that passes the password and the code on at once. The code works once, but that is enough for a session.
- The long wait tells an attacker that the password was right. It can also make the operator wait, and removing two-factor login at the terminal is what that attacker hopes for. If you are made to wait and did not enter wrong codes yourself, run `keelstead operator reset` first and remove two-factor login after it. The reset keeps the count of wrong codes.
- Someone who sees a code you just used can test guessed passwords with it for up to about 90 seconds. A right guess answers `code_used`, not `login`, and raises no warning. Wrong guesses still run into the ordinary delay. It gives no session.
- A wrong server clock. The codes depend on it. If the server's clock was set back, or is far off when you turn this on, the answer says so and shows the server's time. `keelstead doctor` warns when the clock is not synchronised. If right codes still answer `clock_wrong` after the clock was corrected, the last code was used while it was ahead. Run `keelstead operator two-factor --remove` and turn it on again.

### Private images

**New in v0.4.3.** A credential lets the server download images that are not public. It has a registry such as `ghcr.io`, an optional owner or path, a user name and a token. It needs [inventory schema 31](CLI.md#inventory-schema-31). Up to v0.4.6 it also needs two-factor login.

- **Use a token that can only read.** For GitHub that is a classic token with `read:packages`. Whoever controls the registry account decides which code your sites run.
- **Give an owner or path** on a registry that many people share, such as Docker Hub. A credential for all of `docker.io` covers every public image there too. If its token expires, new deployments of those images fail as well.
- **Which one is used:** the one with the longest path that matches whole parts of the image name. `ghcr.io/team` covers `ghcr.io/team/shop`, and never `ghcr.io/team-other/shop`. The registry must match exactly, with its port.
- **Saving** needs the password, and also a code [while two-factor login is on](#two-factor-login). It checks the login with the registry. If the registry refuses it or does not answer, nothing is saved. Whether the token may read one image shows at the first lookup of that image.
- **Storage.** The token is encrypted in the inventory with the host key and is never shown again. It is in no job, audit, log, error or process argument, and in no Docker configuration file.
- **Where it goes.** Keelstead passes it to the local Docker service with each request, only for images of its own registry. Docker sends it to that registry and to the login service the registry names. It does not follow a redirect to another host name. A registry that redirects to another port of its own name can receive it there.
- **What uses it:** Add site, Deploy update, staging, CI, migrations and [saved commands](DEPLOYMENT.md#saved-commands). A command in a site that is online also works after the credential is gone, because its image is already on the server.
- **Using it** asks for nothing. From v0.4.7 this does not depend on two-factor login. Up to v0.4.6 the dashboard refused every lookup or deployment of an image that a saved credential covers while two-factor login was off.
- **Removing it** needs one confirmation. The sites keep running and can be restarted. A version that is no longer on the server cannot be downloaded again.
- **`image_private`** means that no credential covers the image. Many registries give the same answer for an image that does not exist. **`credential_refused`** means that the registry refused the saved one. If the last check of the credential still says that it works, the token has no right to this image.
- **Backups.** A backup of the whole server contains the credentials, encrypted. A backup of one site does not. A restore on a new server encrypts them with the new host key and uses them to download the images. If a token has expired by then, the restore stops before it changes anything and names the image. Download it with `docker login` and `docker pull`, run `docker logout`, then repeat the restore.

### Docker images with data

From v0.7.1 a Docker site can have kept folders with complete paths, and its own start command.

- **An image can only suggest.** Its description comes from a registry and is untrusted. Keelstead reads a limited part of it, shows it, and starts nothing for it. Every path is checked again when it is saved and before a container starts.
- **System folders are never mounted over,** and neither is a folder above one. A kept folder whose path is a link in the image is refused with `writable_image`, because Docker would follow the link and mount the folder at another place.
- **No hidden volume.** An image that declares a data folder outside the kept folders is refused with `volume_missing`, one inside a kept folder with `volume_inside`. For both Docker would make a volume that is in no backup.
- **One version at a time uses the data.** The version online, its workers and its cron jobs stop before the next one starts. After a failure or a crash of the agent the new container is removed before the old one starts again. Two versions at once need the password of the operator.
- **The application can change its own tables.** On PostgreSQL its login acts as the owner of this one database from the moment it connects. On MySQL it has the rights of the owner there: tables, views, routines and triggers, but no events. It reaches no other database, and what it makes belongs to the owner, so backups and copies have it. A hole in the application can therefore also delete tables, not only rows, or leave a routine behind that runs again after an update. On PostgreSQL it can also change the password of the owner's login. **Change password** for the application sets that one again too. For a site from files or a Docker site from before, only an approved migration can do that.
- **What a failed container printed is not repeated.** Keelstead only looks for the path of a write to a read-only system, and only accepts a complete, clean path of limited length.
- **The limits stay the same:** user 65532, no rights, a read-only system. An image that insists on the administrator does not start.

### PHP files from GitHub and ZIP files

**New in v0.4.5.** Files arrive from somebody else, so nothing trusts them before they are checked.

- **A helper reads the archive.** systemd starts [one for each archive](../packaging/systemd/keelstead-archive@.service), with a user of its own. Its file system is empty except for its own program, so it sees no file, socket or process of the server. It has no network and cannot open a new connection of any kind. The archive waits in a folder in memory with room for 101 MiB, the only place where it can write. All its memory together is at most 384 MiB, and it ends after 10 minutes, or at once when the agent hangs up. Three can run at the same time: two for the dashboard and one for CI. The agent sends it the bytes and gets plain entries back: name, kind, runnable or not, size and content.
- **The agent treats that helper as hostile.** It checks every name, size, link and limit again and writes the files itself, below a new folder that only root can open. It refuses paths that lead out, signs that change the direction of a name outside `vendor`, devices, two names that differ only in capital letters, encrypted archives, more data than declared and links that leave the project.
- **Limits:** 100 MiB sent, 500 MiB unpacked, 50,000 files, folders 32 deep. The agent checks the free disk space first and keeps the same reserve as for backups.
- **Left out and named:** `.git`, `node_modules`, `.env` files except `.env.example`, private keys, `auth.json` and `.npmrc`. This finds common mistakes, not every secret. Keep secrets out of the repository.
- **A ZIP** goes to the agent in pieces and not through the job queue. The agent compares size and SHA-256 at the end. At most two wait on the server, for at most 24 hours. One stays after its check, so it can be checked again with other choices, until it is deployed or a new upload needs the place. A piece can take 30 seconds to arrive, any other request 5. Only four pieces can come at the same time, so slow senders cannot tie up the service.
- **GitHub:** the agent asks only `api.github.com` and follows to GitHub's own archive address, always over HTTPS and never through a proxy. The commit inside the archive must be the requested one. The API service still has no network. GitHub allows 60 requests an hour for each server without a token, and all sites share them. A look for new commits needs two of them, or one if the branch did not move, so without a token count on about 30 looks an hour. A check needs more: it also downloads.
- **Commits of other people:** GitHub also serves the commits of every fork through your repository. So a chosen commit is refused with `commit_not_on_branch` unless the branch of the site has it, or a version of this site from the same repository was online with it before. After a rewritten branch you can therefore go back to what was online here, and to nothing else. If GitHub cannot say, the check stops with GitHub's reason.
- **A branch is looked up as a branch.** A tag or a short commit ID with the same name is not used.
- **A check changes nothing that is online.** A deployment uses exactly the files that its review showed. If the source, the PHP image or the folders changed since, it answers `prepared_changed`.
- **Commands that create files** run only if their saved set is approved. A new version takes the saved folders and commands in the same transaction that records it. If somebody saved others since the review, the deployment answers `stale_plan` and starts nothing. A version that comes back, for example with a rollback, keeps the ones that were approved for it.
- **Old code goes away.** The server keeps the files of the two newest different versions of a site and of its staging copy, of finished checks for up to 24 hours, and whatever a container still has. The downloads that Composer kept for a site go when none of these versions has packages from Composer. It never removes a kept folder, because that is data.
- **A backup is input too.** The files of a version come out of an archive only through the same checks as a ZIP: every name, link, size and limit. Each content must match its SHA-256, and the whole its digest, which the version of the site names. Nothing outside the store is written, and a check of an archive writes nothing.
- **A backup reads kept folders while the site can change them.** It goes from open folder to open folder, follows no link, leaves the disk of the folder never and reads names in parts, so a site can neither lead it to a file of the server nor fill its memory. In a restored archive nothing decides about owners: every file of a kept folder belongs to the site, without special rights.
- **A site can make links in its own kept folders.** If visitors can see that folder, the web server of the site follows such a link, but only inside the container of the site. There it reaches what the site itself can read anyway, such as its own code, and no file of the server or of another site. So a hole in an application that lets a visitor make links can show the files of that site. Keelstead itself never follows a link there when it measures, copies or removes a folder.
- **From v0.4.6, CI can send files too.** They pass the same checks. CI never starts Composer on the server: without the complete `vendor` folder the files are refused, before a PHP image is downloaded or an access secret is read. A stolen key has one transfer and one check at a time, both with a time limit, and the dashboard keeps its own two checks. Stopping the key ends a transfer and a check within about a second. What CI hears is a [code with a fixed sentence](CI-CD.md#files-over-ssh).
- **What CI may do with data is decided on the server.** A deployment of CI is a job of the agent. The request that it gets over the local socket names only the site, the key and the checked files or the image, never a command, an option or a choice. The job makes the review itself, reads the [switch for commands](CI-CD.md#commands-that-change-data) when it starts, and asks the key and that switch again in the same transaction that starts each command that can change data, and the key once more before the switch of the visitors. The same transaction asks for the finished backup of this deployment. Only a staging copy goes without one, once its owner turned its own switch on with the password. What the site is comes from its record at that moment, never from the request, and a copy that is being promoted or deleted, or that belongs to a restored site, does not count. Whatever needs a second look of a person is refused before the backup. CI never hears the text or the output of a command, only a code, a number and a fixed sentence.
- **From v0.5.1, a Node.js build can arrive the same way.** The check reads its files as text and runs none of them. `node_modules` is taken from the archive, because the server never installs packages. The start command is one program with its arguments and never passes a shell. Another command needs the password, and so does another folder of the application in staging, because the same command then starts another file. CI can never change either: its files run with the command that is online. A rollback and a promotion bring back or take over a command that was approved before, so they show it and do not ask again.
- **From v0.6.1, the packages of a Python project are installed like those of Composer:** in a container without rights, that reads the lists alone, then downloads with a network that reaches only `pypi.org` and `files.pythonhosted.org`, then installs without a network. The program is uv, one exact file of the release, compared with its SHA-256 before each use. It takes finished packages only, so no code of a package runs, and no step sees the code of the project or a secret. Two projects never share downloads. PyPI itself hides projects that were reported as harmful.
- **A finished Go program is read, never run, by the check.** The start command follows the rules of Node.js. A variable that makes a program load code from a writable folder, such as `PYTHONPATH`, `GUNICORN_CMD_ARGS` or `LD_PRELOAD`, is refused on Python and Go sites from files.
- **Changing the source of a site needs the password,** because it decides whose code runs. Looking for commits, sending a ZIP and checking files do not.

### WordPress

**New in v0.7.1.** Plugins are code of others, and they are the usual way into a WordPress. These rules limit what a harmful one reaches:

- **WordPress itself is locked in both modes,** together with `wp-config.php` and Keelstead's own small plugin. Every new version of the files gets both from the Keelstead that is installed then. In Managed the plugins and themes are locked too. In Standard a plugin can change them, as on any other host.
- **Commands of WordPress run in the container of the site,** with WP-CLI, one exact file of the release. Passwords go in through the input, never as an argument, and stand in no log and no saved plan.
- **Files from wordpress.org are compared with its checksums** for WordPress and plugins. It has none for themes and languages, so there HTTPS is the only proof. Your own ZIP has none either.
- **The database login of the site** reaches the tables of its own database only. It cannot make triggers, views, routines or events.

**Log in to WordPress** needs an open session in the dashboard and nothing more. Whoever has one can already set a new administrator password.

- The page on the site makes a random secret and keeps it in a cookie that no script can read. It shows the dashboard only a fingerprint of it.
- The agent then makes a random pass. In the database of the site it only leaves a fingerprint of the pass, with the address, the administrator, the browser and an end after 60 seconds. No key of the site can make a pass, so somebody who finds out such a key, for example through a hole in a plugin, cannot use this way in.
- The site accepts it once, in this browser, and removes the entry before anything else. The pass arrives in the body of a request, so it is in no access log. The history of the site shows each time that somebody asks for a login, never the pass.
- **On a private address the pass names no browser,** because only a browser that the dashboard let in reaches that address. The pass is there for a moment in the address bar behind a `#`, which browsers never send to a server.
- A plugin that runs its own code on the site, or that writes into its database, can log in anybody anyway, with or without this button.

### Files of a site

**New in v0.4.7.** The page **Files** shows and changes what a site has written. The site can put anything there, also on purpose, so nothing trusts it.

- **A helper does everything that reads or writes a file.** systemd starts [one for each work](../packaging/systemd/keelstead-files@.service). It has no rights, no network and an empty file system, and gets one or two open folders of one site. The kernel translates the user number of the site for these folders only. So it can do there what the site can do, and nothing anywhere else. It sees no other site, no variables, no process and no other helper. At most 16 run at once, each with 256 MiB of memory at most, and one ends when the agent hangs up.
- **The agent is root and never opens such a file.** It opens folders step by step without following a link, renames entries between two of them, and gives a file a second name in the trash before it is replaced.
- **No link is followed or created.** A link, a pipe or a device is only shown and can be renamed, moved and deleted. A copy or a ZIP leaves them out and says how many.
- **A new file grows out of sight** and appears complete. An upload that is cut off, a full disk or a stop at any point leaves the old file as it was. After a stop every file is in its folder or in the trash, never in neither.
- **Limits:** 100 MB for each upload and download, 1 MB for an edit, 1 GB, 10,000 files and 32 levels for a copy or a ZIP. The reserve for backups stays free. A ZIP with a path that leads out, a link, or more data than declared is refused as a whole.
- **Nothing runs in the dashboard.** The content of a file always arrives as plain data for a download. Only a real PNG, JPEG, GIF or WebP is shown as a picture, whatever its name says. SVG and HTML are downloads.
- **Two people at once:** saving names the version that was opened. If the file changed since then, nothing is written.
- **Who may:** the operator, with the session and its proof as for every change. Daily work asks for no password, because the trash undoes it. Emptying the trash asks once. The audit log has every change, every text that was opened and every download when its first part is read, without names of files.
- **The release is read-only.** It can contain secrets that somebody sent with it. The page shows it only to the operator.

### SFTP accounts

**New in v0.4.7.** An account lets a person move files into and out of one site. It is off until you add the first one.

- **What an account can do:** read and write the uploads and the kept folders of its site, and nothing else. **Whoever has an account can put files where your site may run them,** so give it only to people who may change that site.
- **A service of its own at port 2222.** It has its own settings, its own identity and only file transfer: no shell, no command, no tunnel, no new links. Keelstead never changes a setting of the normal SSH service, so a mistake here cannot lock you out. The service starts with the first account and stops with the last.
- **Each account is a user of its own** with a number from 70000 to 79999, a locked password, no shell and an empty home that belongs to root. The kernel translates the number for the shown folders only. Outside of them nothing belongs to it. The normal SSH service refuses it, also only for a tunnel, and also if somebody uploads an `.ssh` folder. If you add these users to `AllowUsers` or a key file yourself, that protection is gone.
- **Links** in the folders stay visible and can be deleted. They never lead out, because the account sees only its own folders.
- **Only with a key,** Ed25519 or RSA from 2048 bits. Options in front of a key are refused. The private key never reaches the server.
- **Letting somebody in needs the password:** adding an account, another key, and turning an account on again. **Off** and **Remove** need one confirmation and end open connections before they answer.
- **On a static site, from inventory 37,** an account sees one folder, `/site`. It is a working copy of the files online. Nothing in it reaches a visitor until the operator publishes it. Then Keelstead checks the files as those of a ZIP: it refuses programs and links and leaves hidden files out. The files that visitors get belong to root and never change.
- **When Keelstead replaces a folder,** it ends the connections to it first. A retired site, a staging copy and a restored site have no active account.
- **Limits:** 20 seconds and 6 attempts to sign in, 60 connections that have not signed in yet and 10 of them from one address, 4 sessions for each connection, and 30 minutes without activity. The service has at most 256 processes, which all accounts share. So somebody with an account can keep others away from SFTP. The sites do not notice.
- **There is no quota.** An account can fill the disk, as the site itself can.
- **The system log** has the IP address and the name of every attempt to sign in, as for the normal SSH service. Keelstead reads from it only when an account came last. It never logs the names of files.
- **The numbers stay the same,** but a restored site gets new ones on the new server.

### Access secrets

**New in v0.4.5.** A GitHub token for one owner, or a user name and token for one host of Composer packages. They follow the rules of [credentials for private images](#private-images), with these differences:

- **Add, replace and remove** need the password, and also a code while two-factor login is on. What you prepared before you turned it on asks for the code too. Up to v0.4.6, add and replace were refused while it was off.
- **The user name is encrypted together with the token.** The inventory shows only the owner or host, the dates and the last answer about the token.
- **The GitHub token goes only to `api.github.com`,** never to the address of the archive, a log, a job, an answer or a container. GitHub is asked before the token is saved, so a wrong one never replaces one that works. Create a fine-grained token with **Contents: read-only**.
- **A Composer secret** goes only to the container that installs the packages of a site, and only if the project needs its host. Keelstead cannot test it before that, so its last check shows **none** at first. A host without a token is only allowed for downloads.
- **Whoever is signed in can read what a saved token can read.** Listing commits and checking files need no password, also for a site that does not exist yet. So a signed-in session can look into every repository of the owner that the GitHub token opens, and load every package that the Composer secret opens. Give each token only the repositories and packages that this server needs.
- **Looking up and checking files** with a saved token does not depend on two-factor login from v0.4.7. Up to v0.4.6 the dashboard refused it while two-factor login was off.
- **Backups:** a backup of the whole server contains them, encrypted. A backup of one site does not.

### Private previews

**New in v0.4.1.** A [private preview](DEPLOYMENT.md#private-preview) is served by the management listener on loopback port 9443, never by the public configuration. It needs the SSH tunnel and a signed-in dashboard. From v0.8.1 it can also open at the [public address](#the-public-address-of-the-dashboard).

- **Access belongs to one browser and one site.** The browser holds a random secret and the signed-in dashboard approves only its digest. The agent keeps the approvals in memory and checks every request. Signing out, an expired session, an agent restart, `keelstead api disable` and retiring the site all end access.
- **The address is not a secret.** It only names the site. The audit records who opened which site, never the secret.
- **Applications are kept apart from the dashboard.** Each private site has its own address and cookies. Keelstead refuses service workers there and cuts the link to the dashboard tab.
- **Staging and restored copies use the same guard** from v0.4.8, at an address of their own. Their content policy and the `noindex` header apply there too.
- **Open connections end within 60 seconds** of signing out. This does not stop the site, its workers or work already started. Pages the browser already saved stay in that browser.
- **A preview is not staging.** It has none of the [integration controls](#application-integration-isolation) of a staging copy, so it can send real mail and take real payments.

The [security review](milestones/v0.4.1-plan.md#security-review) lists what was tested and which limits were accepted.

### Imported certificates

**New in v0.4.4.** An [imported certificate](DEPLOYMENT.md#names-and-certificates) comes with a private key. Whoever has it can pretend to be your site.

- **Importing needs the password.** Between the review and the submission the key is in the memory of the agent, for at most two minutes. An accepted job finds it there too. It is never written to the queue, not even encrypted. If the agent restarts before the job starts, the job fails with `draft_expired` and changes nothing. Enter the certificate again.
- **In memory** the agent overwrites the key when its review ends in any way, and after each request and job. The API process does so too. Go makes copies while it reads a request. Those cannot be overwritten and stay until their memory is used again.
- **On this server** the key is in the inventory, encrypted for its site, and in [one file for Caddy](CONVENTIONS.md) that only root and the group `caddy` can read. `keelstead site reconcile` writes a lost file again. It can never become a variable of the application.
- **Answers, jobs, the audit and errors** hold only names, issuer, dates and the SHA-256 fingerprint.
- **Removal.** Replacing a certificate, returning to automatic HTTPS and deleting the site delete the key on this server. The first two do so only after the new certificate answers. **Older backups still hold it,** encrypted. If a key may be known to others, ask its issuer to revoke the certificate.
- **The API process** sees the key while it passes it on, as it does with passwords.

### Destinations of a reverse proxy

**New in v0.7.1.** The operator types an address, this server connects to it, and visitors reach it. So the address is checked before anything connects, when it is saved, and again before each use.

- **Allowed:** public names over HTTPS, private networks (10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16 and 100.64.0.0/10) and 127.0.0.1. The last two need a clear approval.
- **Never allowed, also not with an approval:** link-local addresses with the metadata service of a cloud provider, other known addresses of that kind, multicast, reserved, documentation and test ranges, the networks of Docker and Keelstead, and other addresses in 127.0.0.0/8. On this server, by whichever of its addresses, also the ports of SSH, Caddy, Docker, databases, Keelstead and other containers, a port that a system service listens on, and ports that Linux gives to programs by itself. A name of a site on this server is refused too, because its requests would go in a circle.
- **One way to write it.** Decimal, octal, hexadecimal and shortened IPv4 addresses are refused, as are passwords, paths, queries and fragments. IPv6 inside of which an IPv4 address hides is judged by that address. A service with only IPv6 is not supported yet.
- **Every answer of DNS counts.** One that breaks a rule refuses the name, and so do public and private answers together.
- **Caddy never asks DNS.** It connects to the address that was checked. With HTTPS it always checks the certificate against the approved name, never the name that the visitor sent. So DNS that answers differently a second later changes nothing.
- **Redirects are not followed,** neither by a check nor by Caddy. The visitor gets the redirect.
- **The check in the form is not a port scanner.** It needs a session. It refuses an address by the rules alone, before a connection, so a refusal does not tell if something listens there. A service in your private network is not contacted at all before you gave your password: the form shows the address, and the deployment asks the service. A service on the same server can be asked, except Keelstead's own ports, the databases and other sites. It gives back only the status of the health path, never the content. It has 4 seconds, and 30 checks a minute for the whole server.
- **Following DNS trusts the certificate.** Who controls DNS for the name and has a certificate for it can take over the traffic of a site that follows. Without the switch, a new address needs the operator. A public name that moves into a private network is neither asked nor taken.
- **A restored site has no destination.** A single site from a backup comes back without its approval, because the same address can be another service on another server. Approve it again there.

A service in a private network or on this server is not protected by Keelstead. Whoever can reach the site can reach it. Processes and containers with access to it reach it without the site too.

### Routing settings and access logs

**New in v0.4.4.** One Caddy configuration serves all sites, so the text a person types there is checked strictly.

- **Every field has a short list of allowed characters.** Quotes, braces, line breaks and placeholders are refused. Headers for logins, cookies and the visitor's address cannot be set. The checks run when a draft is saved, again at the review and again right before the change.
- **Caddy checks the complete file** before it is used. If the reload or a check after it fails, the old file returns.
- **Settings that let somebody in need the password,** from v0.4.7 and also when they are an earlier version: a protection that is switched off, a new or wider exception, path without a password or **Allow**, and a **Deny** that is removed or narrower. Root in a terminal gets a warning instead.
- **No rule can cover the health path of the site,** because Keelstead asks for it after every switch.
- **An access log holds personal data:** the address of each visitor, the path, the time and the browser. Query strings, cookies and all other headers are left out. Files are at most 100 MiB for each site, readable by root and Caddy.
- **Old lines go every hour.** In the file in use Keelstead overwrites them with spaces, because Caddy keeps the file open. A full file goes when its newest line is too old. On a site that fills files slowly, a line can therefore stay up to twice the chosen days.
- **A log that was turned off, or of a retired site,** goes when its last line is older than the days chosen before. Removing a retired site for good deletes its logs at once.

### Site protection

**New in v0.4.7.** Rules on who may open a site, for every site type and every name of a site. They run in Caddy before redirects and everything else. A private site needs none, because it is behind the sign-in of the dashboard. The dashboard and SSH are never behind these rules.

- **The order is fixed.** IP and bot rules first, then **Cloudflare only**, **Bot filtering** and **Basic authentication**. An IP exception skips the last three and never a **Deny**. **Allow** for an address wins over a **Deny** for a wider network. **Allow** for a bot only skips bot filtering.
- **Exceptions and Allow look only at the address that really connected.** With **Cloudflare only**, the address that Cloudflare reports in `CF-Connecting-IP` goes to the application and into the access log, and a **Deny** uses it too. It can keep somebody out and never lets anybody in. On every other site such a header changes nothing.
- **Cloudflare only does not prove which account a visitor came through.** Anybody can send requests to your server through an own Cloudflare account. Cloudflare can also answer from its own cache without asking your server. Then no rule here runs.
- **The networks of Cloudflare** come with Keelstead. While a site uses them, Keelstead reads `https://www.cloudflare.com/ips-v4` and `ips-v6` once a day. Nothing about the server is sent except its address. A new list is only used after you accept it, with the password when it adds networks.
- **Bot filtering is polite, not strong.** It keeps out bots that give their real name.
- **Passwords of visitors** have 12 characters or more. Keelstead keeps only a bcrypt hash, encrypted in the inventory and in a file that only root and Caddy can read. Between the review and the submission the hash is in the memory of the agent, and an accepted job carries it encrypted. The names stand in that file too, not in the Caddyfile that everybody on the server can read. Answers, jobs, the audit and logs hold no password and no hash.
- **Wrong passwords.** A site compares one password at a time, so an attack slows down the sign-in of that site and no other site. An unknown name is refused without a comparison. Somebody who measures the time can find out which names exist. Nobody is locked out.
- **The application never sees the password.** Caddy removes `Authorization` after the sign-in.
- **Keelstead's own checks** pass with a secret that is new after each change of the rules and counts only from the server itself. Caddy removes it before the application and writes `REDACTED` instead of it into its logs. After each change Keelstead also asks without the secret. If the first rule that applies does not refuse, the change is taken back.
- **If the protected files are lost,** Caddy keeps what it has read. It refuses to start or reload without them, so a site never opens by accident. `keelstead site reconcile` writes them again.
- **An earlier version of the settings** brings back rules, never names or passwords. If it needs a password and nobody has one, it is refused.
- **A staging copy** takes over names, passwords and bot filtering. Rules on addresses and **Cloudflare only** stay behind, because a copy answers only on the server.

### Reading and exporting logs

**New in v0.4.7.** The page **Logs** of a site has its container, its workers, its cron jobs, its access and error logs, and the lines of Caddy about it.

- **Another site's line does not appear.** Access and error logs are own files for each site. From the common log of Caddy a line is shown only when it names this site and no other one. A line that names two sites, or none, is only in the terminal: `journalctl -u caddy`. Lines from before the site was made are left out, but a name that moved between two existing sites can show older lines about its certificate.
- **An error log holds personal data,** like an access log: the address of the visitor, the path and the time. It has no query, no cookie and no other header. It is on for new sites, for 14 days, and has at most 30 MiB. Old lines go as in the access log.
- **Secret variables are hidden** in every source, also in a path. The page shows `[redacted]`, and a search does not find what is hidden. The output of an application and of a worker also loses every line with a word like `password`. Caddy's lines appear without their addresses, headers and other fields.
- **An export needs no password,** because the same lines can be read on the page. The audit trail records who exported which source and day. The server writes it into a file without a name, which is gone after the download, after two minutes without a request or when the agent stops. If one file cannot be read to its end, there is no export.
- **These logs are in no backup.**

### Cache rules and the clear command

**New in v0.4.7.** Browsers and other caches may keep images, styles, scripts and fonts for the time you choose. The rule is off until you turn it on.

- **What is private is not kept for others.** The rule only touches a complete answer with the ending and the type of such a file, without a cookie and without an own rule of the application. On a site with **Basic authentication** only the browser of the visitor may keep it. A staging copy always says *do not store*.
- **Purge cache runs a saved command** in the container of the site, with the [rules for saved commands](#saved-commands). A new or changed text or time limit needs the password. After a restore the command waits until somebody saves it again. Nothing can empty the browsers of visitors or Cloudflare.

### Saved commands

**New in v0.4.4.** Saved commands run on production data without a password each time, so these rules hold.

- **The password approves the text of a command,** for the dashboard. It does not approve what the image does with it, as for every deployment. Root in a terminal needs no password.
- **A deployment cannot bring a command.** Its review shows the saved set, and the deployment is refused if that set changed since.
- **Only the migration gets the owner of the tables, and it has no network.** Deploy commands have the rights and the network of the application. Both run without root, with a read-only image and the limits of the site.
- **Command lines are not secret.** They are stored as plain text and copied with a backup. Never write a password into one. Audit entries, jobs and logs hold only a fingerprint.
- **Output is kept for 30 days,** at most the last 64 KiB for each command, and is never part of a backup. Keelstead removes the values of secret variables from it. It cannot recognize a secret that a program prints in another form.
- **After a restore** no saved command runs until somebody confirms it.
- **Cron jobs and workers with an own command** follow the same rules. Saving one asks for the password. Run now, stop, pause and resume do not, because they only use what was approved. The audit names the job and the run, never the command.
- **Characters that a reader cannot see,** or that change the direction of the text, are refused in every command line, so nobody approves something else than what the screen shows.

### Composer

**New in v0.4.5.** Keelstead runs Composer for a project that it does not trust. The options `--no-scripts` and `--no-plugins` are not the protection, the container is.

- **Up to four runs, each with less.** The first compares PHP version and extensions with `composer.lock` and can write nothing. The second asks Packagist for its list of harmful packages. The third downloads, and sees only `composer.json`, `composer.lock` and packages inside the project. The last makes the list of classes and sees the whole project. Only the second and third have a network. Only the third has access secrets and kept downloads.
- **The container** has no rights, a read-only system, no variable, socket or upload of the site, 512 MiB of memory and 10 minutes in all, the download of the PHP image included. It can write only to `vendor` and the downloads, in a file system of 1 GiB that exists only for this run. One runs at a time. The agent, also when it starts, and `keelstead site reconcile` remove what a stopped one left, and the container ends by itself if nobody does.
- **The network** is closed except for HTTPS to the addresses of the hosts that the project names, and GitHub's. Keelstead looks each up once and gives that answer to the container and to the rules. A host with a private or special address, or one of this server, is refused. The container cannot look up a name. An address closes by itself after the time of the run.
- **If somebody loads other network rules** during a download, Keelstead notices within a few seconds and ends the container. Until then it can reach other addresses. The file of `nftables.service` on Ubuntu removes all rules when it is loaded. Keelstead's rules for Composer are loaded again right after a restart or reload of that service, with every address closed. In all other cases, run `keelstead network protect --apply`. [More about this](#other-network-rules).
- **Every project on this server can read whatever a saved secret can read on its host.** The secret belongs to the host, not to a site: a project only has to name a package there. So a secret should reach only what all sites of the server may see, and only read. It has at least 8 characters.
- **Where a secret is.** In one file in memory, readable for the container only, and gone after the download. It is in no argument, variable, log or audit entry. Output that contains one is masked, and a package that contains one is refused. The token that fetches a repository from GitHub is never given to Composer.
- **Where a secret can go.** Composer sends it only to its own host. A hostile package that finds a way to run during the download could send it to every address that is open in this run, GitHub's included. The rules open addresses, not names: other names that share such an address, as with a large provider, can be reached too.
- **Harmful packages.** For a project that uses Packagist, Keelstead asks `repo.packagist.org` for its list of packages that are known to do harm, before it downloads any. A locked version on that list stops the installation. The project cannot switch this off or turn it into a warning. If the list cannot be read within a minute, the installation goes on and the result says that this was not checked. The owner decided this on 28 December 2026.
  - **What Packagist gets:** the address of this server, the versions of Composer and PHP, and the names of packages that come from Packagist and are on its list. If Packagist asks for all names one day, it gets the names of all packages that come from there. Names of private packages and access secrets are never part of this run.
  - **What it does not cover:** packages from other hosts, packages for development, and a project that has `"packagist.org": false`. A project that sends its own `vendor` folder is never checked, because Composer does not run. Other lists, those of `config.policy` in `composer.json` included, are not asked. Run `composer audit` before you send a project, because known security holes are not looked for.
  - **Where a package comes from** is read from `notification-url` in `composer.lock`. If a package does not name Packagist there, `composer.json` has to explain it: with the `vcs` address of its source, with its name in a `package` repository, or as a folder or file of the project. Otherwise its name is not sent, and the result says that it was not checked. If the project names another `composer` repository, every such package can come from there, and there is no notice.
- **Refused in a project:** `config.disable-tls`, `config.cafile`, `config.capath`, and `transport-options` of a package that comes over the network. They can switch off or change the check of the host.
- **Kept downloads** stay with their site. A check for a site that does not exist yet keeps none and uses none. `composer.lock` has no checksum for packages from GitHub, so these are used again only if composer.json, composer.lock, local packages, PHP image and Composer are exactly the same. Everything else needs the checksum in the new `composer.lock`.
- **The program** is the file of the release package. Its SHA-256 is compared before each run, and the container gets the copy that was compared.

### Operator backup authority

The [single-environment backup](milestones/v0.3.4-step-d.md) requires the exact origin, a live session and its CSRF proof. The agent derives the operator and resolves the UUID. It generates the internal request ID and binds the operator, target and revision to the fingerprint. An API key cannot address a CLI job. The caller cannot choose a destination, command or retention policy. A captured session can still request backups within the host limits. Reset, revoke or disable cancels unstarted API work and leaves started captures to finish. Restore and acknowledgement stay local.

Two detail reads at most can inspect Docker at once. They have a two-second inspection deadline. A paused worker contributes zero to the running count. The dashboard must stop polling on inactivity or when hidden because reads extend the idle window.

### Shared login limits

The 256 outstanding challenges are shared by everyone who can reach loopback port 9443. A local shell user can temporarily block browser login by exhausting them. From v0.8.1 the login delay belongs to one account. Somebody who knows its email, or reaches the login while the only account has none, can trigger it. Local CLI control remains independent. A backwards clock adjustment caps the remaining delay at 30 seconds. Wrong codes for [two-factor login](#two-factor-login) have a separate, longer wait, which only someone with the password can start.

The agent buffers anonymous and denial counters by minute and reason, flushing once per second and on clean shutdown. A crash can lose the last second of counts, or more during storage failure. Failed password checks still update the delay and its counter atomically. Account changes, session events, API controls and backup transitions remain transactional. The agent and API units disable core dumps.

## Planned management access

The [v0.3.4 access plan](milestones/v0.3.4.md) starts with one trusted operator. In v0.3.4, grant the API service only the operations it needs. Run `keelstead-api` under a dedicated unprivileged identity without Docker group membership, sudo, inventory access or host encryption keys.

- Only Caddy binds the management HTTPS listener, on loopback and disabled by default. Give the API no IP networking. Pass it the Caddy-facing Unix listener and permit a distinct agent socket with a dedicated protocol. Keep Caddy admin, PostgreSQL and root management sockets out of reach. Use an SSH tunnel for remote access and require application login even through the tunnel. Keep both dashboard and API off public site routes. Prevent hosted proxy destinations from targeting management listeners. Require two-factor login and an access review before any public exposure. [Two-factor login](#two-factor-login) arrived in v0.4.3. The access review is still open. v0.8.1 adds an optional [public address](#the-public-address-of-the-dashboard).
- Enforce login, sessions and target permissions in the agent. Require [authorization for each request](https://cheatsheetseries.owasp.org/cheatsheets/Authorization_Cheat_Sheet.html) and each target. Rotate sessions on login, expire and revoke them, protect state changes against CSRF, rate-limit login attempts and test logout. A static bundle or a hidden button grants no authority.
- Check the local peer and restrict agent requests to named operations. Resolve resource IDs on the host. Recheck grants, revisions and confirmations at execution time. Reject arbitrary host commands, paths and Docker options. Keep emergency CLI capabilities separate from browser permissions.
- A compromised API can misuse a session or capture a login password and reuse it until reset. The agent defines the maximum allowed actions. Disable management access, revoke sessions and reset from a trusted CLI. Follow the [incident and audit plan](milestones/v0.3.4.md#b--login-sessions-and-audit-from-the-first-event) before restoring access.
- Record the actor, operation, target, request ID, time, revision and result, including denied actions. Redact secrets and session data. Export the audit separately because host backups exclude `queue.db`. Review each step and the combined system before building the dashboard. Throughout v0.3, keep restore, permanent deletion, recovery keys and forced worker removal exclusive to the local CLI. Omit these operations from the API and its agent capabilities.

## v0.1 secret storage and recovery

### Preparing recovery

Before [initialization](CLI.md#host-setup), generate a dedicated [age identity](https://age-encryption.org/) on a separate trusted machine. Keep that identity in an independent recovery store. Supply only its public recipient to Keelstead. The build accepts a single native age public key.

By default, the operator pulls an encrypted export over SSH. [Download and verify the file](INSTALLATION.md#4-download-and-confirm-recovery) on the workstation. Verify decryption before confirmation and store the private identity separately. A checksum verifies file equality only.

For mounted recovery, use an existing, root-owned `0700` directory on separately mounted off-server storage outside the backup set. The mount must support private files, atomic rename without replacement and directory sync. Keelstead rejects common local filesystems, volatile memory mounts and symlinks. It cannot establish physical independence or retention. Confirm both before use.

### What initialization writes

Fresh development installations store a 32-byte key in `/etc/keelstead/key-v2` with mode `0600`. Existing v1 installations continue using `key-v1`. There is no automatic rotation. Exclude this key from backups. The inventory holds one pending age-encrypted copy. The CLI never displays the plaintext key.

- **Workstation download.** `recovery export` streams the same ciphertext on each retry and refuses terminal output. Confirmation compares the supplied SHA-256 digest and clears the pending record in a transaction. Until then, `doctor` warns and the host is unready for deployment.
- **Mounted destination.** The CLI writes `keelstead-<server-id>-vN.age` for the active key version with mode `0600`. A retry compares existing bytes and refuses to overwrite a different file. A successful check clears the pending record.

Subsequent runs verify the local key against an encrypted server ID. If the key is lost, `init` refuses to generate a replacement.

### Off-site backup access

Keep [storage credentials](BACKUP-RECOVERY.md#off-site-storage) outside archives, application settings, service arguments and source control. Use a separate collection per host with read and create permissions. Enforce retention and prevent overwrite and deletion at the destination. Keep the age identity, protected key export and an independent record of archive IDs and checksums outside that collection. A writer with the public age recipient can produce new encrypted files. Matching a receipt from the same storage account alone cannot establish who created an archive.

### Access to destinations

**New in v0.8.1.** A [destination](BACKUP-RECOVERY.md#destinations) has an access key or a password at another provider.

- It is encrypted in the inventory with the key of the server, like other secrets. It is never in a log, a job, the activity list or an answer of the dashboard.
- Adding, changing and removing need your password, and the code while two-factor login is on. Only an administrator can do it. The answer never says which of the two was wrong.
- The saved access is used again only for the same type, endpoint or address, server, port and user. For anything else it must be entered again.
- HTTPS is required and certificates are checked. Redirects are refused, so the access never goes to another host.
- An administrator may choose an address in the own network, such as a NAS. Keelstead connects to it as root's agent. So whoever is an administrator can learn whether something answers at such an address.
- The public key for SFTP comes from the key of this server. It is the same after a recovery with that key.
- With a period, the saved access can delete. Somebody who takes over the server can then delete the copies too. Choose **Always** and an access without this right, or a lock at the provider, if that matters to you.

### Recovery drill

Keep the matching age identity on the operator machine. Place a verified, consistent SQLite snapshot in a private directory on an isolated machine, owned by the verifying user with mode `0600`. Use the key version from the manifest. For a retained v1 export, run on the operator machine

```bash
set -o pipefail
age -d -i recovery.identity key-v1.age |
    ssh "$TARGET" 'keelstead recovery verify --inventory=/root/inventory.db --key-version=1'
```

This read-only check takes exactly 32 bytes on stdin and authenticates the server proof and every encrypted record, including old settings. Compare the reported count against a known fixture. A zero count proves only the server binding. Repeat with the matching export and version 2 for a new installation. No installed target key is needed or replaced. Retain every export separately for as long as its backups are needed.

[Whole-host restore](BACKUP-RECOVERY.md#fresh-server-drill) requires a separately initialized destination. Only import a trusted backup. Recovery decrypts source records and seals them under the replacement host’s own key. From v0.4.2 the databases keep their passwords, added users included. Change them if the old server may be compromised. The operator retains the original export separately. Keep recovery isolated even after the HTTPS checks pass. The database, settings, uploads and private archive contain sensitive data. The application may still use integrations unknown to Keelstead. Treat both machines as containing production data.

### Material and recovery policy

| Material | Where it belongs | Recovery rule |
|---|---|---|
| Site and registry credentials | Encrypt each record separately. Store key versions and references in SQLite. Scope registry pull access separately from application values. | Restore encrypted records with the matching key version. Reissue credentials if their original authority is unavailable. |
| Server encryption key | Root-owned file readable only by the privileged host component | Keep the protected recovery copy off-server. Test it against an encrypted fixture on a replacement host. |
| Backup access and decryption material | Separate operator-controlled recovery store | A fresh host must be able to reach and decrypt the backup without the failed machine. |
| Runtime values | Supply only required values to each service at startup. Treat every published static file and frontend setting as public. | Generate new staging credentials. Never copy production configuration wholesale. |

Use [Go's XChaCha20-Poly1305 implementation](https://pkg.go.dev/golang.org/x/crypto/chacha20poly1305#NewX) with a fresh random nonce for each encryption. Authenticate the owning site, environment, record name and key version as associated data. Keep the nonce and key version with the ciphertext. Reject a record moved to a different scope. For a deliberate migration, verify the original scope before re-encrypting for its new identity.

Exercise rotation and [key recovery](https://cheatsheetseries.owasp.org/cheatsheets/Key_Management_Cheat_Sheet.html) against retained backups. Keep earlier protected keys while their backups remain recoverable. Deleting a site makes encrypted records inactive. A new site reusing its domain receives a new ID and no previous secrets. Local encryption cannot protect a running host from an administrator with full machine control.

## Distribution and reporting

The [planned security address](CONVENTIONS.md#contact-addresses) is `security@keelstead.dev`. **No private reporting channel is verified yet.** Do not send sensitive information to this address or post incident details or customer data in public issues.

Before public beta, test delivery, confirm who monitors the inbox and publish the verified channel here alongside supported release branches and the process for fixes and advisories. No response time has been promised.

Sign release artifacts and publish verification instructions. Test refusal of an unverified package and recovery from an interrupted Keelstead update. Track dependent releases after changes to Go toolchains, PHP builds, base images or frontend dependencies. Use the [tested update path](RUNTIME-MANAGEMENT.md).
