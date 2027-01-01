# CI/CD for Keelstead

[CLI](CLI.md) · [Operator checklist](OPERATOR-CHECKLIST.md) · [Deployment](DEPLOYMENT.md) · [Security](SECURITY.md)

A repository builds and tests a service, a publisher pushes the tested image, and a separate job sends its immutable reference over SSH. The server has no build runner or source checkout. The same release can be deployed again while its digest remains pullable.

## Dashboard build

Keelstead's own [Vue 3 + Nuxt UI + Vite dashboard](ARCHITECTURE.md#dashboard-delivery) uses a separate [release build machine](UPGRADE-v0.3.5.md). Run `npm ci --ignore-scripts` from the pinned lockfile, type-check and test, then verify the reproducible Vite assets before embedding them in the tagged API build. Match the manifest hash in the API version output and `REVISION`. Verify deep links and API routing through Caddy. Keep credentials out of the static assets. The application templates below remain for hosted sites. The [Node.js application template](#nodejs-image-lab) builds hosted services separately from the dashboard.

## Choose a template

Copy [templates/ci](../templates/ci) to `.keelstead/ci` in the application repository. Copy [deploy.yml](../templates/ci/deploy.yml) into `.github/workflows/`. Commit both directories. The workflow runs manually on the default branch for one application, one environment and one Linux AMD64 target.

| Input | Meaning |
|---|---|
| `node26` (default) or `node24` | Test and package a server-rendered app with the [Node.js template](../templates/ci/node.Dockerfile). The target needs [schema 26](CLI.md#inventory-schema-26). |
| `go` | Build the module under `APP_DIR` with the [Go template](../templates/ci/go.Dockerfile). The default main package is `./cmd/api`. |
| `php84` or `php85` | Use the matching pinned [FrankenPHP parent](../templates/ci/build.sh), install `pdo_pgsql` and build from `composer.lock` with the [PHP template](../templates/ci/php.Dockerfile). |
| `revision` | Supply the current deployment revision. Use `0` only on a fresh site. A stale revision stops the deployment. |

For Go, the builder reads `go.mod`, uses automatic toolchain selection, verifies dependencies, runs the module tests and cross-compiles with `CGO_ENABLED=0`. It includes the binary and CA bundle in a scratch image. The program stays at `/service` and starts in `/app`. Applications needing cgo need a customized runtime. The Go builder also accepts `ARCH=arm64` on a runner capable of testing that target.

A Go program often contains its own files, so the image has none by default. To ship templates or other files, set the repository variable `GO_FILES` to a space-separated list of folders under `APP_DIR`, such as `web templates`. Each is copied to the same name under `/app`, so the program opens `templates/page.html` and a site can choose `web` as its folder. Only committed files are included. The build refuses missing folders, links, absolute paths and `..`, and records the list as `files` in the build receipt.

> **Images built before v0.3.14.** A Go image from the earlier template starts in `/` and does not support choosing a folder. It keeps deploying, restarting and rolling back unchanged. After copying the new template, a program that opens relative paths starts in `/app` instead of `/`. Check those paths in the image smoke test. Rolling back to an older image restores its own starting point.

For PHP, provide `public/index.php`, `composer.json`, `composer.lock` and a Composer `test` script. The build installs development dependencies for tests, removes them for the release and checks platform requirements. Both PHP variants serve HTTP on port 8080. Adjust the Dockerfile for additional extensions. A site with a MySQL database needs `pdo_mysql`, so add it to the line that installs `pdo_pgsql`. Choosing a [folder](CLI.md#release-folders) needs the standard FrankenPHP configuration, so leave the server file and command unchanged. Keep production secrets, environment-specific caches, writable data and private files out of the image.

## Set up CI in the dashboard

**New in v0.4.6.** This needs [inventory schema 34](CLI.md#inventory-schema-34). It works for every site that runs a container and is online, also a private one, and since v0.5.2 for [static sites](#a-static-site). A new site's first version you put online yourself, because a CI key never decides who can see a site.

Open the site, then **Deployments → Set up CI**. The page has a list of keys, the values for GitHub, and a ready workflow for this site. **Server → Settings → CI access** lists the keys of all sites. You can stop them there too.

1. **Make a key.** Enter a name and choose **Make key**. Your browser makes the key and sends only the public half to Keelstead. **The page shows the private key once.** Copy it to GitHub before you leave. The page asks first if you try to leave, and nobody can show it again. If you lost it, discard the key and make a new one. If your browser cannot make this kind of key, the page shows a command for your own computer and takes the public key from it. A new key is `waiting` and opens nothing.
2. **Install it.** As root on the server, run the command that the page shows. It works for 24 hours:

   ```bash
   keelstead ci install api.example.com --key='ssh-ed25519 AAAA...'
   ```

   It asks the SSH service where root's keys are, adds one line there and changes no SSH setting. The other lines, the owner and the rights of the file stay as they are.
3. **Copy the values and the files** of the page to GitHub. First choose where you keep the key, **GitHub environment (recommended)** or **Repository secrets**. Both are described [below](#where-the-values-belong-at-github). The page suggests the address and port of the server. Change them if GitHub must use others, for example behind a firewall that forwards a port. Compare the host key in `DEPLOY_KNOWN_HOSTS` over a connection you already trust. **Add the workflow file to the branch that deploys, because a push works only with the file on that branch, and to the default branch as well if you want the button Run workflow, which GitHub shows only then.**

A site can have 5 waiting and 10 active keys. Keys made with `ci key` do not count. The new line in root's file names only the site and the key. It works only while the list in Keelstead allows it, and survives a new main name.

| State | Meaning |
|---|---|
| `waiting` | Not installed yet. It ends after 24 hours. You can discard it. |
| `active` | It can read the status and deploy an image from the approved repository, or files to a site from files. |
| `stopped` | It is refused at once with `stopped_key`, also in the middle of a deployment. If visitors are just being switched, they go back to the earlier version. |
| `old` | It has a line made with `ci key`. It works as before, and you can stop it. With the reason `no_line`, it deployed before, but its line is gone. |

- **Stop** needs no password. **Allow again** does. A stop also works while a deployment runs, and if the SSH service or the log does not answer.
- **A check of files from CI ends when you stop the key,** within about a second. **Stop** on the check itself is for those that you started in the dashboard. For one from CI it answers `busy`, because another program does the work.
- **Put online stops the keys of a private site**, with the reason `went_online`. They were made for something only you could see. Allow them again, or make new ones. An `old` key can't be allowed again after that, because its line names the old address.
- **Remove** a key as root with the command that the page shows. The key is blocked for good first, then its line is taken out. If someone puts the line back by hand, it opens nothing. The command also takes out a line that the list does not know, for example after an interrupted installation. If one half fails, it does the other half and says so.
- **The log** in the dashboard names the fingerprint of the key for every change. A key is not added or installed if its entry cannot be written.
- **A restore of the server ends every key**, also those made with `ci key` and also when the backup is older than schema 34. The lines can still be in root's file if it is the same machine, but they open nothing. Add new keys, or run `ci key` again and use the line it prints. That line works at once, so the command writes it to the log first, and prints none if it cannot. A single site that you import gets a new ID, so earlier lines never fit it. This needs a restore done with v0.4.6 or later. An older version does not know what was stopped since, so take the lines out of root's file yourself before you restore with it.
- **Run saved commands** can be switched on for a site, with a password. See [commands that change data](#commands-that-change-data).

### Where the values belong at GitHub

Two ways do the same. The page has the values and the workflow for both, made from one template. **Use the environment if your plan has it.**

| | Environment (the default) | Secrets of the repository |
|---|---|---|
| Where GitHub has it | Public repositories on every plan. Private ones with GitHub Pro for a personal account, or GitHub Team for an organization. | Everywhere, also private repositories on GitHub Free |
| Who can read the key | Only a workflow run on the branch that deploys | **Everybody who can push any branch to the repository** |
| In the answer of the page | `values`, `workflow`, `workflowPath`, and the name in `environment` | The same three in `repository` |

**With an environment:**

1. At GitHub, open **Settings → Environments** of the repository and make the environment that the page names, which is the address of the site. So several sites fit in one repository.
2. **Restrict it to the branch that deploys.** Under **Deployment branches**, choose **Selected branches and tags**, then **Add deployment branch or tag rule**. Choose the Ref type **Branch**, enter the branch that the page names, and choose **Add rule**. Without this rule, anybody who can push another branch could change the workflow there and read `DEPLOY_KEY`.
3. Add the values of the page to this environment, the secrets as environment secrets. **A name that contains the site belongs to the repository instead,** under **Settings → Secrets and variables → Actions**, because the build has no environment. For a site from images this is the variable `IMAGE_REPOSITORY_SHOP_EXAMPLE_COM`.

Make the environment before the first run. If a workflow names one that does not exist, GitHub makes it without the rule and without secrets.

**With the secrets of the repository:** take the values and the workflow in `repository`, and add the values under **Settings → Secrets and variables → Actions**. Their names contain the site, such as `DEPLOY_KEY_SHOP_EXAMPLE_COM`, so several sites fit in one repository. A dot becomes `_` and a hyphen `__`. GitHub allows 100 secrets for each repository, and each site needs two. It documents no longest name. If it refuses one because the address is very long, use the environment, where the secrets have short names. Do not use the workflow for the environment here: GitHub does not describe what such a run does in a private repository without environments.

**Optional variables** of the workflow for images, such as `APP_DIR`, `RUNTIME`, `HEALTH`, `PORT`, `GO_MAIN` and `GO_FILES`, belong to the repository in both ways and have the same ending: `APP_DIR_SHOP_EXAMPLE_COM`.

The secrets of the repository protect less. Everybody who can push a branch to the repository can read the key. The key can only send new versions of this one site, and you can stop it in Keelstead at any time. But a version can read and change the data and the variables of its site.

In both ways, whoever can push to the branch that deploys can put a version online and read the key.

### What the page says

One table for every reason. DOMAIN is the main name of the site. The page never runs a command by itself. A sentence in the table is the one on the screen, unless the last column says otherwise.

| Where | Reason | Sentence | Command |
|---|---|---|---|
| The page | `upgrade_needed` | Keys in the dashboard need a newer inventory. | The one in `upgradeCommand` |
| The page | `proxy` | CI deploys files or an image, and this site has none. | None |
| The page | `not_online` | Put the first version online yourself. A key never decides who sees a site. | None. Use **Put online** or **Deploy**. |
| The page | `site_stopped` | Start the site first. | `keelstead site start DOMAIN` |
| `ssh` | `root_login` | Root cannot log in with a key on this server, or not run this program with one. | `sshd -T -C user=root,host=x,addr=203.0.113.1` shows the settings |
| `ssh` | `keys_program` | Another program supplies root's keys, so a line in the file could be ignored. | The same. See `authorizedkeyscommand`. |
| `ssh` | `accept_env` | The SSH service takes variables from a client that could change what the program does. | The same. See `acceptenv`. |
| `ssh` | `keys_file` | Root's file with keys is a link, belongs to someone else, or others can write to it. | `ls -l /root/.ssh` |
| `ssh` | `ssh_unavailable` | The settings of the SSH service cannot be read. | `sshd -t` shows what is wrong |
| A key | `went_online` | Stopped when the site went online. A push now reaches every visitor. | None. **Allow again** needs the password. |
| A key | `address_changed` | The line names the earlier address or visibility. Make a new key. | The one in `remove` |
| A key | `no_line` | The key deployed before, but its line is no longer in root's file. | The one in `remove` blocks it for good |
| A key | `waiting` (its state) | Waiting for the key… Run this once as root on the server. Below it stands when the key ends by itself. | The one in `install` |
| An answer | `key_known` | This key was already used in Keelstead. Make a new one. | None |
| An answer | `stopped_key` | This key was stopped. Allow it again, or make a new one. | None |
| An answer | `key_missing` | There is no such key any more. | None |
| An answer | `key_not_waiting` | The 24 hours are over. Make a new key. | None |
| An answer | `stale_plan` | The site or the key changed. Nothing was done. Try again. | None |
| An answer | `too_many_waiting`, `too_many_keys` | 5 keys wait, or 10 are active. Discard or stop one. | None |
| An answer | `invalid` with the field `name`, `publicKey` or `host` | Check this field. | None |
| An answer | `unavailable`, or none at all | The page says that it could not confirm the change, and reads again what is saved, because the server can fail after it saved a change. After **Make key**, press it again: the same key is sent, and Keelstead adds it only once. Before **Allow again** or the switch sends anything, the sentence is: The change was not made. | `keelstead doctor` |
| The workflow | `project_folder` in `workflowReason` | The name of the project folder, or of the public folder of a static site, has characters that a workflow cannot use safely. Use only letters, numbers, `.`, `_`, `-` and `/`. | None |
| The workflow | `branch_name` in `workflowReason` | The name of the saved branch has characters that a workflow cannot use safely. Save another branch for this site, or remove its repository. Then the default branch deploys. | None |
| The workflow | `pack_names` in `workflowReason` | The version online has too many files at its top, or names that a workflow cannot use safely. Put them in folders and deploy it once from the dashboard. | None |
| The workflow | `node_version` in `workflowReason` | This release of Keelstead has no build image for the Node.js version of the site. Choose a newer Node.js in Settings. | None |
| `files` | Not empty | Copy these files to the paths they name. The workflow needs them. | None |

**The last push.** The page shows when CI deployed last, the name of the key, the commit that CI reported, and how it ended. A key keeps its name here after it is removed, and one that was installed by hand has none. If a push stopped, it gives the sentence that CI got and the exact reason, for example which file of the archive cannot be used. **Deployments** shows the same: a push that became a job stands there with its stages and commands, like every other job, and also in **Activity** with the source **CI**. A push that was refused before stands beside **Set up CI**.

The reasons under `ssh` stop only a new key: `ci install` refuses with the same sentence and changes nothing. Keys that are installed keep working, and the page still lists them, stops them and shows how to remove them. If the settings cannot be read, it looks in root's usual files.

`accept_env` allows `LANG`, names that begin with `LC_`, `COLORTERM` and `NO_COLOR`. Ubuntu 24.04 accepts the first two by default, and newer systems the others too.

A key that is already in root's file, in any form, is refused too. SSH uses the first line it finds, so a second one could be ignored.

Keelstead replaces root's file in one step and checks what it took out, so a change that another program makes at the same moment is not lost. On a file system that cannot swap two files, a file that another program puts there in that same instant can be lost.

The SSH service must stay as it is for this. Keelstead never loosens it. If root may not log in with a key on your server, deploy from the dashboard.

### A site from PHP files

**New in v0.4.6.** The page of such a site has `kind` `files` and its own workflow. There is no image, no `IMAGE_REPOSITORY` and no file to copy except the workflow.

1. At GitHub, make the environment with the name in `environment`, which is the address of the site, and **restrict it to the branch that deploys**, because anybody who can push another branch could otherwise read `DEPLOY_KEY`. Put the four values there. A private repository on GitHub Free has no environments and uses the [secrets of the repository](#where-the-values-belong-at-github). Both ways keep several sites in one repository apart, and none gets the key of another by mistake.
2. Save the workflow under `workflowPath`, such as `.github/workflows/keelstead-shop.example.com.yml`. Each site has its own file. For an address of 242 characters or more, the file name has only its beginning and a hash of the whole address, because no file name can be longer than 255 bytes. **Add the workflow file to the branch that deploys, because a push works only with the file on that branch, and to the default branch as well if you want the button Run workflow, which GitHub shows only then.**

**The branch.** The workflow deploys the branch that is saved for the site in Keelstead, or the default branch of the repository if none is saved. The page names it in `branch`, where empty means the default branch. A workflow can use letters, numbers and `.`, `_`, `-`, `/`, `+`, `@`, `=` and `#`. For a saved name with other characters there is no workflow, with `branch_name` in `workflowReason`, because another branch must never deploy in its place. GitHub's `if:` does not see the difference between `Main` and `main`, so the workflow compares the exact name itself, before it builds and before it uses the key. If you save another branch, copy the workflow again and change the rule of the environment.

On every push to this branch it installs the packages with the PHP image of the site, runs `npm ci` and `npm run build` if `package.json` has a script `build`, and runs the Composer script `test` if there is one. Tests run in a copy, with the development packages and with `.env.example` as `.env`. What they write is not sent. Commit `composer.lock`, and `package-lock.json` if you have a build script.

**What is sent.** A ZIP of the committed files of the project folder, with `vendor` and the built files, **under its path in the repository**: `apps/shop/index.php`. Keelstead takes the project folder that is saved for the site and refuses an archive without it. So a workflow with the wrong folder cannot put another project online. If you change the folder, the branch or the PHP version in Keelstead, copy the workflow again.

**CI never starts Composer on the server.** If the project has a `composer.json`, then `vendor/autoload.php` and `vendor/composer/installed.php` must be in the archive.

The commit is what the workflow says. The dashboard shows it as *reported by CI*.

### A site from a Node.js build

**New in v0.5.1.** The page of such a site also has `kind` `files`, and a workflow for Node.js. The environment, the values, the branch and the file name are those of [PHP files](#a-site-from-php-files). GitHub's computers do all the work with npm. Your server never does.

On every push to the branch it does this:

1. **Installs the packages** with the program of your lock file: npm for `package-lock.json`, pnpm for `pnpm-lock.yaml` and Yarn for `yarn.lock`. Without a lock file, or with those of two programs, it stops. pnpm and Yarn come in the version that `packageManager` in `package.json` names, otherwise in one that Corepack knows. A pnpm or Yarn project should name it. A site that needs `node_modules` must get that folder from Yarn: if your project has none, add the line `nodeLinker: node-modules` to `.yarnrc.yml`, run `yarn install` and commit both files.
2. **Runs `build`,** then `test` in a copy. A missing script is named and left out, and so is the `test` that `npm init` writes.
3. **Removes the packages for development,** if `node_modules` is sent.
4. **Packs what the list `PACK` names** and sends it.

**It builds with the same Node.js version, on the same Debian and for the same processor as your server,** so compiled packages fit. For an ARM server these are GitHub's ARM computers, `ubuntu-24.04-arm`, also [for private repositories](https://github.blog/changelog/2026-01-29-arm64-standard-runners-are-now-available-in-private-repositories). If you move to a server with another processor or choose another Node.js version, copy the workflow again.

**`PACK` is what the site gets,** one path on each line. A `/` at the end sends what is in the folder. The page fills it in from the version that is online:

| Project | `PACK` |
| --- | --- |
| Next.js, `output: 'standalone'` | `.next/standalone/`, `.next/static`, `public` |
| Nuxt and others with Nitro | `.output/` |
| An API | `dist`, `node_modules`, `package.json` |

A path that the build does not have stops the workflow and is named. The cache of Next.js is never sent. If the names at the top of the version cannot stand in a workflow, there is none, with `pack_names` in `workflowReason`.

**Variables for the build** go into `BUILD_ENV`, such as `NEXT_PUBLIC_API_URL=https://api.example.com`. Next.js writes these into the files for the browser, so the ones on the Environment page come too late. **Everybody who can read the repository sees them.** Do not put a secret there.

`APP_DIR` is the folder with `package.json`. In a repository with several projects, keep it at the folder with the lock file, let `build` build the right one, and write the paths in `PACK` from there, such as `apps/web/.next/standalone/`.

### A site from a Python project

**New in v0.6.1.** This needs [inventory schema 38](CLI.md#inventory-schema-38). The page of such a site also has `kind` `files`, and its own workflow. The environment, the values, the branch and the file name are those of [PHP files](#a-site-from-php-files).

On every push to the branch it does this:

1. **Installs the packages** with uv from `uv.lock`, `pylock.toml` or `requirements.txt` into the folder `python_packages`. It does so in the Python image of your site, for the processor of your server. Here packages may also be compiled, because it is not your server.
2. **Tests** a copy with pytest, if the project has it.
3. **Packs the project with `python_packages`** and sends it. The server installs nothing.

If you choose another Python version or move to a server with another processor, copy the workflow again.

### A site from a Go program

**New in v0.6.1.** This needs [inventory schema 38](CLI.md#inventory-schema-38), and the site must have been added from files. The page of such a site also has `kind` `files`, and its own workflow. The environment, the values, the branch and the file name are those of [PHP files](#a-site-from-php-files). A site from an image keeps the [workflow for images](#choose-a-template).

On every push to the branch it takes the Go version from `go.mod`, tests, builds `MAIN_PACKAGE` with `CGO_ENABLED=0` for the processor of your server, packs and sends.

- **`MAIN_PACKAGE`** is the folder of the program, such as `./cmd/api`. The page fills it in from the last checked program.
- **`PACK`** names other files and folders to send, one on each line, such as `templates`. The program itself is always sent.

Both fields on the page change only the workflow that it shows.

### A static site

**New in v0.5.2.** This needs [inventory schema 37](CLI.md#inventory-schema-37). The page of such a site also has `kind` `files`, and its own workflow. The environment, the values, the branch and the file name are those of [PHP files](#a-site-from-php-files).

On every push to the branch it does this:

1. **Installs, builds and tests** the project as for [Node.js](#a-site-from-a-nodejs-build), if `package.json` has a script `build`. If not, nothing is installed and the files go as they are. Another tool, such as Hugo, can build in its place: change that step so that it leaves the finished site in `OUTPUT_DIR`.
2. **Packs what is in the folder `OUTPUT_DIR`** and sends it. The folder needs an `index.html`, otherwise the workflow stops. The page fills in the public folder of the newest version that did not come from CI, in `outputFolder`. After a version from the terminal without a folder it is `dist`.

**Visitors can read everything that is sent.** `OUTPUT_DIR: '.'` sends the whole project folder, which fits a site without a build. Hidden files stay out on the server, except the folder `.well-known`.

**A static site has no variables on the server.** Addresses that the browser needs belong into the build, in `BUILD_ENV`, such as `VITE_API_URL=https://api.example.com`. Everybody can read them, so do not put a secret there.

**The archive is the finished site itself,** with `index.html` at its top. Keelstead refuses one without it as `static_project`, and one with a program or a link as `static_program` or `static_link`. CI hears `archive_refused`, and the page shows the exact reason with the file.

The index file and the single-page choice stay as they are online. If the new files have no page with the chosen name, `index.html` is used. A `404.html` in the new files becomes the page for missing addresses, unless you turned that off or the site is a single-page application. Only the two newest different versions keep their files, see **Old files** in [Deployment](DEPLOYMENT.md). CI runs no commands for a static site, so there is no switch for them.

### Commands that change data

**New in v0.4.6.** A site can have [saved commands](DEPLOYMENT.md#saved-commands). Those that create files always run, also for CI, because they belong to the new version. **Those that can change data run for CI only while the switch on the page is on.** It is off by default, and turning it on needs the password, because then everybody who can deploy decides what runs on the data of the site. **A migration of a MySQL database cannot be undone.** If one fails halfway, the database stays as it is then, and only the backup has the state from before.

- **With the switch off,** CI leaves them out, and its answer has `"commands":"ci_skipped_commands"`. A site from images works exactly as before.
- **With the switch on,** a deployment of CI does what **Deploy update** does: an encrypted backup on the server, a private start with the health check, the migration, the other commands and then the switch of the visitors. No backup is made if nothing saved can change data, or for a [staging copy](#commands-that-change-data). It is a job of Keelstead, so a lost connection or an ended workflow does not stop it. The dashboard shows it like every other job.
- **CI prints each step,** such as `Keelstead: Command 1 of 3 finished.`, and waits for up to 60 minutes. The text of a command and its output are only in the dashboard. What the check of the files found is printed as a code, and so is `partial_backup`, for a backup that lacks some files, and `newer_php_image`, if the new version gets another PHP image than the one online. None of them stops the deployment.
- **What needs a person is refused before anything changes,** with `needs_operator`: commands that nobody approved since a restore, commands that already finished with exactly this version, a migration that failed or whose result is unknown, a version that waits, and a database that is not complete. The page **Set up CI** and the job name the exact reason and, if it is about one, the command.
- **Stopping the key** also stops its job. The key is asked again right before each of these commands and before the switch. A command that already runs ends normally. After it, nothing else starts, and the version does not go online.
- **Turning the switch off** stops the commands that are left. The switch is asked again in the same moment as the key, right before each command. If none ran yet, CI hears `old_revision: commands_off.`, and nothing was changed. The workflow stops there and does not try again by itself, because another run puts the new version online without these commands. If some have finished, it hears `not_switched`: the earlier version stays online with the changed data. The page names `commands_off` as the exact reason. The next deployment leaves the commands out. If all commands have finished already, the version goes online.
- **If all commands finished but the version did not go online,** it can wait in the dashboard, where you put it online or discard it.
- **A site without saved commands** never migrates through CI, also not with the older choice **Run database migrations** of Laravel.

**A staging copy** takes deployments of CI too, from images and from files, with a key of its own. It also has its own switch, with the same password. A new copy starts with it off, also if that of production is on. Everything above is true for a copy, with one exception:

> **Keelstead makes no backup of a staging copy. If a migration fails halfway, its database stays as it is then.**

The page, the review before you turn the switch on, the job and the output of CI say this too. A failed migration does not touch production, and the earlier version of the copy stays online. The next deployment of CI is refused with `migration_doubt` until you have looked. If you need the state from before, make a backup of the copy yourself before you push, not while CI runs. A backup from the middle of a deployment can hold a database that is only half migrated. A promotion that you reviewed before such a deployment must be reviewed again, also if the copy still has its earlier version.

**Only a copy goes without a backup.** The server reads from its own records what the site is, again in the moment when each command starts. For production, no command starts without the finished backup of this deployment (`backup_missing`). A copy that is being promoted or deleted, that belongs to a restored site, or whose database is not complete runs no command either (`copy_not_ready`). CI hears `needs_operator` for both.

**Workflows from before.** A workflow for images that you copied earlier keeps working, also with the switch on. But if it loses its connection, it gives up after 20 minutes, while the job goes on. `status` still names the job then. Copy the workflow again, or change one line in it:

| Workflow | Line | Change it to |
|---|---|---|
| From the page Set up CI | `for wait in {1..80}; do` | `for wait in {1..280}; do` |
| [deploy.yml](../templates/ci/deploy.yml) of the templates | `-o UserKnownHostsFile="$tmp/hosts" -i "$tmp/key"` | `-o ServerAliveInterval=30 -o UserKnownHostsFile="$tmp/hosts" -i "$tmp/key"` |

The second one never asks again after a lost connection. Without the change, a firewall can close a connection on which nothing is sent for some minutes.

## Prepare the host

This is the way in the terminal, without the list of keys. It still works in v0.4.6. After [inventory schema 34](CLI.md#inventory-schema-34) its keys appear on the page as `old`.

Complete [installation and recovery](INSTALLATION.md) and install the v0.1.6 CLI at `/usr/local/bin/keelstead`. Run the following as an operator on the host. Substitute the domain and repository you control. For a public site, configure DNS and HTTPS access before the first deployment.

```bash
SITE=api.example.com
REPO=ghcr.io/owner/api
keelstead site create "$SITE" --type=go --port=8080 --health=/health
keelstead site authorize "$SITE" --repository="$REPO"
keelstead ci key "$SITE" --public < deploy.pub > deploy.authorized
```

Create a dedicated Ed25519 key pair for this site. Transfer **only the public key** to the operator. Keep the private key in the protected deployment environment. Use `--local` with a `.test` hostname for a loopback trial. PHP sites use `--type=php`. For a managed database, add `--database=postgresql` and configure the application to read the [PostgreSQL variables](CLI.md#database-commands). Operators handle settings and migrations separately.

`ci key` prints one [OpenSSH restricted entry](https://man.openbsd.org/sshd.8#AUTHORIZED_KEYS_FILE_FORMAT) tied to the site UUID, hostname, visibility and key fingerprint. It leaves the SSH service and existing access unchanged. Review the generated line. A trusted operator installs that complete line in the root account's authorized keys file on a host permitting forced command public key authentication. Preserve existing access and never install a bare copy of the same key. Do not loosen a host's SSH policy to run this workflow. Remove the restricted line to revoke the grant. On inventory schema 34 you can stop the key in the dashboard too. A new site at a retired domain requires a new grant, and so does a private site after it is [put online](DEPLOYMENT.md#put-a-private-site-online).

### Sites from Add site

**New in v0.4.1.** A site created from **Add site** already has its approved repository, so skip `site create` and `site authorize`. Create only its key with `ci key`.

CI runs [saved commands](DEPLOYMENT.md#saved-commands) that can change data only with [the switch](#commands-that-change-data). If it left some out, the answer contains `"commands":"ci_skipped_commands"`, and the dashboard shows the same. Use **Deploy update** in the dashboard for a release that needs them, and enter the digest from the release artifact. While the first migration of a new site is unfinished, CI cannot put a release online. Choose **Continue** on the site first.

## Configure GitHub Actions

1. Set the repository variable `IMAGE_REPOSITORY` to the exact lowercase GHCR repository approved on the host. The package can be public or, from v0.4.3, private. For a private one, first save a credential for it in the dashboard, with a token that can only read packages. The server uses it for every deployment of this site. The workflow and the deployment key never see it. Up to v0.4.2 the package must be public.
2. Optionally set `APP_DIR`, `GO_MAIN`, `GO_FILES`, `HEALTH` and `PORT` on the repository. Defaults are `.`, `./cmd/api`, no extra folders, `/health` and `8080`. The application must serve a read-only endpoint returning 200 under the [container restrictions](SECURITY.md#private-container-settings) without production secrets during the image smoke test.
3. Create a protected `production` environment. [Restrict deployments to the default branch](#where-the-values-belong-at-github), because anybody who can push another branch could otherwise read `DEPLOY_KEY`, and configure reviewers. **A private repository on GitHub Free has no environments.** There, take out the line `environment: production` and add the same names as variables and secrets of the repository. Everybody who can push a branch to the repository can then read the key. It can only send new versions of this one site, which can read and change the data of that site, and you can stop it at any time. For several sites in one repository, use the workflow of the page [Set up CI](#set-up-ci-in-the-dashboard), whose names contain the site. Set its `DEPLOY_HOST` variable to the hostname or IPv4 address of the SSH server. From v0.4.6, set the variable `DEPLOY_PORT` if the server does not use port 22, and write the known_hosts entry as `[HOST]:PORT`. Add `DEPLOY_KEY` and `DEPLOY_KNOWN_HOSTS` as secrets of the environment. Verify the host key through a trusted channel before saving the matching known_hosts entry.
4. Review the workflow and pinned action revisions. Run **Deploy to Keelstead** with the runtime and expected revision. The build job has read-only source access. The publisher receives package write permission and checks the loaded image ID against the tested build. The deployment job has no repository checkout or package write permission. Review the release metadata before approving deployment.
5. Check the returned digest, revision and job against the release artifact and `keelstead ci history "$SITE"`. Check the endpoint separately from outside the host for public sites. After a failed run, start a new full workflow with a reviewed revision. Artifacts and temporary tags are scoped to one attempt.

The [GitHub Actions security guide](https://docs.github.com/en/actions/reference/security/secure-use) describes protecting workflow credentials and reviewing action code. A published image runs with application privileges. Treat publishing and deployment rights as sensitive even though they are separate.

## Run the templates outside GitHub

From a clean Keelstead checkout on a Linux AMD64 builder with Git, Bash, jq, curl, Go, Docker and a registry you can publish to, test the [Go](../templates/examples/go) or [PHP](../templates/examples/php) example. The builder archives the committed tree at HEAD. Uncommitted changes are excluded.

```bash
export RUNTIME=go APP_DIR=templates/examples/go
export TAG=registry.example.com/team/api:build-001
export METADATA=build.json
templates/ci/build.sh && templates/ci/publish.sh
jq '{image,revision,platform,compiler,php,extensions,parent}' "$METADATA"
```

The build script runs the image as UID 65532. It applies `umask 022` inside a private temporary directory for image inputs and restores the caller’s mask before writing the receipt. If testing the pinned v0.1.6 checkout, use a separate build shell with `umask 022`. Its original templates inherit the recovery shell’s `077` mask, which can leave the application unreadable inside the image. Keep the recovery shell private.

For PHP set `RUNTIME=php84` or `php85` and `APP_DIR=templates/examples/php`. Use separate image tags and metadata files. Authenticate only the publisher with a registry-scoped credential. The publisher requires a successful build receipt and an immutable digest. The optional Podman adapter supports local test builds with `ENGINE=podman`. Set `CA_BUNDLE` to a trusted PEM bundle when the runner lacks `/etc/ssl/certs/ca-certificates.crt`.

### Node.js image lab

Run the build and [local container check](../scripts/acceptance/node.py) on a native runner for the deployment architecture. These checks require no registry credentials. For [deployment](DEPLOYMENT.md#nodejs-http-service), use the approved repository and the registry digest of the tested image. Existing Go and PHP workflows should keep setting their explicit runtime.

The [builder](../templates/ci/build.sh) selects a Linux platform digest for each Bookworm slim parent. The pins are Node.js 26.15.1 or 24.24.0 with npm 11.21.3. Use a runner that can build and execute the selected architecture. The example below uses Bash, Git, jq, OpenSSL, curl, Python 3 and Docker. Set `ENGINE=podman` for the Podman adapter. Use the architecture of your local runner.

```bash
set -eu
export ENGINE=docker ARCH=amd64 APP_DIR=templates/examples/node
for RUNTIME in node26 node24; do
  export RUNTIME TAG="localhost/keelstead-example:$RUNTIME-$ARCH"
  export METADATA="build-$RUNTIME-$ARCH.json"
  bash templates/ci/build.sh
  python3 scripts/acceptance/node.py --engine "$ENGINE" --arch "$ARCH" \
    "$TAG" "$(jq -er .node "$METADATA")"
done
```

The [example](../templates/examples/node/) listens on port 8080. The check opens only a loopback port, verifies the rendered HTML and `/health`, waits for HTTP 100 Continue on a form submission, sends SIGTERM, completes the request and requires a clean exit. It repeats with the container engine's init helper.

For your own application, commit `package.json` and `package-lock.json` at the app root. Provide explicit `test` and `build` scripts. The build must produce `dist/server.mjs` and all other runtime assets inside `dist/`. This template assumes one npm project and dependencies that work without install hooks. The root dependency manifests drive separate full and production-only installs with `npm ci --ignore-scripts`. Only the requested test and build scripts run. The final application directory contains the built output and the clean production dependency tree.

Build only from trusted commits. The builder archives the committed tree and excludes local modules, previous output and workflow files. Keep credentials out of Git, lockfile URLs, build arguments and build jobs. The receipt records the source commit and tree, platform, pinned parent digest, lockfile SHA-256, Node.js and npm versions and local image ID. The separate [publisher](../templates/ci/publish.sh) checks that ID and adds the immutable registry reference after publication. The local image ID cannot substitute for the registry digest.

### Local Podman builds

The AI rehearsal ran on an ARM64 Mac using a Podman Linux VM capable of running AMD64 containers. Verify emulation is available before selecting `ARCH=amd64`. The PHP parents require AMD64. The rehearsal used `ENGINE=podman` and `CA_BUNDLE=/etc/ssl/cert.pem`. Use a CA bundle appropriate for your workstation.

Use a TLS registry accessible from both builder and server. If you choose a disposable HTTP registry, each machine’s loopback address refers to that machine. Arrange a private lab connection and configure the publisher for that exact endpoint. The original publisher assumes HTTP only for the local fixture on `127.0.0.1:5015`. Other ports use the publisher’s normal registry settings.

## SSH protocol and recovery

Using an SSH alias configured with the dedicated identity, strict host-key checking and the root username, send exactly one request per connection.

```bash
ssh -nT keelstead-deploy status
IMAGE=$(jq -er .image build.json)
ssh -nT keelstead-deploy "deploy 0 $IMAGE"
ssh -nT keelstead-deploy status
```

For a [container preview](CLI.md#preview-a-container-site), launch and activate the baseline first. Bind a separate CI grant to the staging UUID and `.test` domain with `--local`. Use its own protected key and staging revision. Production grants cannot deploy to the stage. A staging deployment updates the preview only.

A restricted deployment waits up to ten minutes for the writer, subject to an earlier caller deadline. Keelstead checks the SSH output channel during the wait, at handoff and immediately before recording deployment intent. A timeout or detected disconnect before intent withdraws the request. A lost reply after intent can still mean the deployment ran. After a disconnect, check the site status before submitting a new request.

The server accepts only `status`, `deploy REVISION IMAGE` and, from v0.4.6, `deploy-files REVISION COMMIT SIZE SHA256`. It never evaluates the request as a shell command. It checks the bound site, repository, visibility and expected revision under the inventory lock. An existing candidate or stopped site blocks a new CI deployment. Successful deployment returns JSON with `revision`, `image`, `job` and `state` after HTTPS verification and cleanup. **New in v0.4.6:** this answer and the one of `status` also have `domain`, the address of the site. Compare it before you send, so a mixed-up key does nothing. The workflows of the page do that. The status reply describes committed state and may include a pending `candidate` ID. It does not perform a live health probe.

### Files over SSH

For a site from PHP files, a Node.js build or static files, the archive follows on standard input.

```bash
ssh -T keelstead-deploy "deploy-files 7 $(git rev-parse HEAD) $(wc -c < release.zip | tr -d ' ') $(sha256sum release.zip | cut -d ' ' -f 1)" < release.zip
```

Keelstead checks the key, the site, the revision, the size and the free disk before the first byte. **Until the files are complete, a lost connection changes nothing. After that the work goes on without the connection.** Then ask `status`. For such a site it also names:

| Field | Meaning |
|---|---|
| `commit`, `sha256` | The commit of the version online, and the SHA-256 of its archive if CI sent it |
| `last` | The last archive of this key that arrived complete: `id`, the `revision` it expected, `commit`, `sha256`, `state` (`running`, `done` or `failed`), and after a failure `reason` and `message`. After success, `job` is the version that went online. A site from images has it too, with `image`, for a deployment with the switch for commands on. |

If `last.id` is still the earlier one a minute after the connection was lost, nothing arrived, and you can send again.

| Limit | Value |
|---|---|
| Archive | 100 MiB, and 500 MiB with 50,000 files unpacked |
| Silence of the sender | 30 seconds |
| The whole transfer | 10 minutes |
| On their way or waiting | One for each key, four on the whole server |
| Checks of files from CI | One at a time on the server, in the order in which the files were complete. None starts while the dashboard runs two. The dashboard never waits for CI. To end one, stop its key. |
| Waiting for that check | 10 minutes, then `busy` |

A refusal is one line with a code and a fixed sentence. It never contains a path, a variable or the output of a command. The reason in detail is on the page of the site, with the check of the files.

| Code | Meaning | What to do |
|---|---|---|
| `stopped_key` | The key was stopped, also in the middle of the transfer or the check | Allow it again, or make a new key |
| `wrong_kind` | The site runs an image and got files, or the other way round | Copy the workflow again |
| `old_revision` | The site, its project folder, PHP version or writable folders changed since. With `commands_off`, the switch for commands went off before the first one ran. | Run the workflow again. After `commands_off`, that puts the version online without the commands. |
| `busy` | Another change goes on, or too many files wait | Try later. The workflow tries for 10 minutes. |
| `too_large` | Over a limit above | Send less |
| `disk_full` | Not enough room on the server | Make room |
| `site_limit` | The site has reached its [disk limit](BACKUP-RECOVERY.md#disk-limits) | Free some space of the site, or raise the limit in the dashboard |
| `vendor_missing` | `composer.json` without the complete `vendor` | Run `composer install` before you send |
| `archive_refused` | Another size or SHA-256 than announced, not a ZIP, no project folder, or something in it is not allowed | See the check in the dashboard |
| `check_failed` | The check took too long | See the check in the dashboard |
| `needs_operator` | The site is stopped, a version waits, a migration is in doubt, commands are not approved or already finished with this version, or something is missing on the server. Nothing was changed. | Look at the site in the dashboard. The page **Set up CI** has the exact reason. |
| `incomplete` | The files did not arrive in time | Run the workflow again |
| `interrupted` | The program on the server ended in the middle, before any command that can change data | Look at the state of the site, then run the workflow again |
| `backup_failed` | The backup before the commands failed. Nothing was changed. | See the job in the dashboard |
| `start_failed` | The new version did not start, or a check or a command that creates files failed. The earlier version is online, and no command that can change data has run. | See the job in the dashboard |
| `command_failed` | A command that can change data failed, or nobody knows how it ended. **The database may have changed.** The earlier version is online. | Look at the site before you run this again |
| `not_switched` | Commands that can change data have finished, but the version did not go online. **The database may have changed already.** The earlier version is online. | Look at the site before you run this again |
| `still_running` | The job still runs after 60 minutes, or the program that waited for it was ended. Keelstead goes on. | Look at the site. `status` has the end. |

These reasons also come for an image, if the switch for commands is on.

| Event | Response |
|---|---|
| Tests, smoke check or publication fail | Stop before SSH. Keep the previous image active. |
| Unauthorized repository, floating tag or stale revision | Reject before pulling. Review the site policy and current revision. |
| Candidate fails readiness | Keep the existing route. Inspect `keelstead site status DOMAIN` and `keelstead ci history DOMAIN` on the host. |
| Connection lost | The workflow of the page asks for up to 70 minutes, which is longer than a deployment can work. If it still goes on then, it says **Not known yet**. By hand, read `status` first. Compare the image, job and revision to the intended deployment. If the outcome is unclear, have the operator inspect active jobs, run `keelstead site reconcile` after the writer exits and check HTTPS. Avoid automatic replay. |
| `stopped_key` | Someone stopped the key, or the site went online. Allow it again on the page **Set up CI**. After a restore of the server, make a new key. |
| An open candidate remains | The operator verifies its identity and either activates or discards it. An SSH grant cannot manage a pending candidate, and runs migrations only with [the switch](#commands-that-change-data). |
| A healthy deployment needs reversing | Use the operator's [rollback command](CLI.md#routing-and-rollback) with a reviewed revision. |

Static output and reverse proxies use the [operator-controlled paths](CLI.md#static-and-proxy-candidates). The deployment-only key covers PHP, Go and generic image sites.

## PHP source hotfix rehearsal

Run this only in a disposable lab. The [local CI driver](../scripts/acceptance/hotfix-ci.sh) pushes the example app to a new local Git repository. Each push runs the checked-in build and publish scripts from a clean clone. The second commit changes the PHP response and its test. The two source revisions each produce an 8.4 and an 8.5 image. This exercises the CI scripts and the server's restricted SSH protocol. Hosted GitHub Actions permissions and approvals require a separate check.

Use Bash, Git, jq, Podman with Linux AMD64 support and a disposable registry listening on the operator's loopback port 5015. Set `LAB_HOST` to a clean, initialized Ubuntu root SSH target. Keep the repository and output path unique. The registry must remain available during recovery.

```bash
set -euo pipefail
work=$(mktemp -d)
bash scripts/acceptance/hotfix-ci.sh "127.0.0.1:5015/rehearsal-$$/php" "$work/build"
scp "$work/build/images" scripts/acceptance/promotion.sh "$LAB_HOST:/root/"
ssh -o ExitOnForwardFailure=yes -R 127.0.0.1:5015:127.0.0.1:5015 "$LAB_HOST" \
    'bash -se' <<'GUEST'
mapfile -t pins </root/images
bash /root/promotion.sh "${pins[@]}"
GUEST
```

The [rehearsal](../scripts/acceptance/promotion.sh) uses the four references in file order. It activates the original pair, deploys the 8.4 hotfix through a site-scoped grant, rejects the stale preview and refreshes staging. A separate grant deploys the 8.5 build of the hotfixed source. A temporary SSH daemon on guest loopback port 22252 accepts only the generated grant. The normal SSH service and operator keys stay unchanged.

The four-image run deliberately interrupts the CLI during clone allocation, staging migration and production route change. It requires the new response on both sides of promotion and after rollback, the exact active image, one completed expansion, one scheduler owner and separate database and upload values. The shorter two-image mode exercises a configuration change only.
