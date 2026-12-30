# v0.4 closing test

**Written on 30 December 2026. Not run yet.** The choices below need the owner's answer first.

**Question.** Can a developer take a real Laravel application and a real plain PHP application from nothing to daily use
in the dashboard, without a terminal? This is the [test for v0.4](ROADMAP.md#v04--php-end-to-end). It must pass before
v0.4 closes.

**Two people.** The **owner** does what a developer would do, only in the browser. The **operator** does the tasks that
[belong in the terminal by design](milestones/post-v0.4-dashboard.md#part-c--terminal-by-design): the secure
connection, switching the dashboard on and off, and the restore.

## Choices before the start

| # | Choice | Recommendation |
| --- | --- | --- |
| 1 | Which Laravel application | One of your own with a database and a few pages, with test data only |
| 2 | Which plain PHP application | A small one of your own, without a framework |
| 3 | Where the files come from | Laravel from GitHub, plain PHP as a ZIP. A finished image was already proven in [v0.4.1](milestones/v0.4.1.md). |
| 4 | Which database | PostgreSQL for Laravel. MySQL for plain PHP, if it needs one. |
| 5 | Which server | The existing test server. It runs v0.4.7-rc.1. The program code of the release is the same, only the version number differs. |
| 6 | Two public names | `test-laravel.keelstead.dev` and `test-php.keelstead.dev` |
| 7 | How to look at a staging copy | Through the operator's connection, see [the known gap](#known-gap-a-staging-copy-has-no-open-button) |
| 8 | What happens afterwards | Retire both sites. Their data and backups stay on the server. |

**Never use real customer data, real payment keys or a real mail account.** A private site and a public site can both
send mail and call other services.

### Known gap: a staging copy has no open button

Found while writing this guide. A staging copy answers only on the server itself, under a `.test` name. The dashboard
can create, check and promote it, but not show it. **Visit site** on a copy opens an address that no browser can reach.
**Open preview** exists only for a private site.

For this test the operator's connection also carries the staging address, and one setting in the separate Firefox
profile makes the name work. The setting was tried with a page on the Mac, not yet with a staging copy. A developer
without a terminal cannot do any of this, so **it is already a finding** and the test cannot pass this point without a
fix. The recommendation is to run the test first and to fix it together with the other findings.

## What the applications need

**npm does not run on the server.** Built front-end files, such as `public/build`, must be in the repository or ZIP.
**A ZIP or repository may have up to 100 MiB**, and 500 MiB unpacked.

| Version | Laravel, four commits on one branch | Plain PHP, three ZIP files |
| --- | --- | --- |
| 1 | Works, with a page that reads and writes the database | Works, with a page that saves a file in the folder `data` |
| 2 | A visible change and one new migration that only adds something | A visible change |
| 3 | Broken on purpose: in `bootstrap/app.php` change `health: '/up'` to `health: '/broken'` | Broken on purpose: a syntax error in the start page |
| 4 | Health path corrected, and another visible change | Not needed |

- **Push each version only just before its step.** A new site always takes the newest commit of the branch.
- **Laravel** needs [the line for secure links](DEPLOYMENT.md#laravel-behind-keelstead). Laravel 10 has no `/up` page and
  needs the extra variables named there.
- **Have ready** the variables of your `.env` that the application needs. Leave out `APP_KEY`, `APP_URL` and `DB_*`:
  Keelstead supplies them.
- **Have ready** one more `APP_KEY` for the staging copy. The one from your local `.env` is fine.
- **A private repository** needs a [GitHub token](SECURITY.md#access-secrets) that can only read it.

## The run

The owner's part takes about 90 minutes. That is an estimate, nobody has run it yet. It can be split after each part.

**If a form also asks for a code,** type the one from your phone.

**At every step write down** whether it worked, and each place where you hesitated, needed help or found it too long.
That is the main result of this test. If something fails, stop and tell the operator before you press anything else.

### 0. Preparation

**Operator**, after the owner approved access to the server:

1. Check the version, `keelstead doctor`, free memory and free disk space. Take a full backup of the server.
2. Switch the dashboard on. Open one connection for the dashboard, port 9443, and for local names, port 8443. Prove the
   certificate as in [step 10 of the last rehearsal](REHEARSAL-v0.4.7.md#10-mac--operator-opens-the-tunnel-and-checks-its-certificate).
3. Send the owner the address.

**Owner:**

1. At Cloudflare add an **A** record for both names with the address of the server, **DNS only**, the grey cloud.
2. In the separate Firefox profile open `about:config`, search `network.dns.localDomains` and set it to
   `stage-laravel.test,restored-laravel.test`.
3. Open the address and sign in with **Password** and **Authentication code**. Leave **Email address** empty. If Firefox
   warns about the certificate, stop.

### Part A. Laravel

#### A1. Create it privately

1. **Add site** → **Laravel** → **Repository**. Enter **Repository** and **Branch**. For a private one press
   **Add GitHub token**.
2. Press **Check files** and wait for *Files checked*. Read the notes. They name variables from `.env.example` that are
   not set. **Add variables** puts them into the form.
3. **Who can open this site?** → **Only me for now**.
4. Keep **Create a private PostgreSQL database** and **Run database migrations** ticked.
5. **Environment variables**: enter your values. Read the line *Supplied automatically*.
6. **Advanced settings**: set **Queue workers** to 1 and tick **Run the Laravel scheduler** if the application uses them.
7. Enter your **Operator password** if the form asks for it, and press **Create private preview**.

**Expected:** *Your private preview is ready.*

8. Press **Open preview**. Create one record in the application, called `before backup`.

#### A2. Put it online

1. On the site press **Put online**, enter `test-laravel.keelstead.dev` as **Domain** and press **Put online**.

**Expected:** the site is online over HTTPS. **Visit site** opens it, and the record is still there.

#### A3. Update it, with a database change

1. Push version 2. On the site press **Deploy** → **Check for changes**, choose the commit and press **Check files**.
2. The migration is in the list, and **Back up first** is ticked and cannot be removed. Press **Deploy**.

**Expected:** *Revision r… is online.* The change is visible and the record is still there.

#### A4. A bad update

1. Push version 3 and deploy it in the same way.

**Expected:** *The private health check failed* and *No traffic was switched.* Open the site in another tab: version 2
still answers.

2. Press **Keep current version**.

#### A5. Go back, and forward again

1. Press **Roll back**, read the review and press **Confirm rollback**. **Expected:** version 1 is online, the record is
   still there.
2. Press **Roll back** again and confirm. **Expected:** version 2 is back.

#### A6. Try it in staging, then promote

1. Push version 4. **Deploy** → **Check for changes** → choose the commit → **Check files** → **Try in staging**.
2. **Staging domain** `stage-laravel.test` → **Review** → **Prepare staging** → **Done**.
3. On the tab **Staging** leave **Database** at *Start empty* and press **Create private copy**. Confirm with
   **Create private copy** → **Done**.
4. The copy has none of your variables. Press **Edit release**. That opens the copy. In its tab **Settings** →
   **Environment** → **Add variable**, save `APP_KEY` with your second key, and whatever else the application cannot
   start without. No mail or payment values: a copy refuses them.
5. Go back to `test-laravel.keelstead.dev` → **Deploy**, choose the same commit → **Try in staging** → **Review** →
   **Staging · Deploy privately** → **Done**.
6. Tab **Staging** → **Edit release** → **Test in staging** → **Review** → **Staging · Activate locally** → **Done**.
   The review lists the migration, because the copy has its own empty database.
7. Open `https://stage-laravel.test:8443/`. **Expected:** version 4 without your record.
8. Back on the site, tab **Staging** → **Run checks**. **Expected:** *Ready to promote*. It is valid for two minutes.
9. **Review promotion** → tick the confirmation → type the domain → **Operator password** → **Promote release**.

**Expected:** version 4 is online on `test-laravel.keelstead.dev`, and the record is still there.

#### A7. Daily work

1. **Settings** → **Environment** → **Add variable**, a harmless one → **Save and restart**. The site stays reachable.
2. **Workers & Cron** → **Cron jobs** → **Add cron job** with `php artisan about` → **Run now** → **Output**.
3. **Logs**: find your own last visit in the source **Access**.
4. Look through all 11 tabs. Write down each control that you expected to work and that does not. Compare with
   [the known list](milestones/v0.4.7-plan.md#what-a-php-site-still-cannot-do).

#### A8. Backup and restore

1. Press **Back up** → **Start backup** and wait for the end. Then **delete** the record `before backup` in the
   application.
2. **Operator:** copy this backup to the Mac and start its restore as a private copy named `restored-laravel.test`, as in
   [the restore guide](BACKUP-RECOVERY.md#restore-a-site-without-overwriting-production). The site online is not touched.
3. In the terminal window that the operator names, type the path of your recovery key. This is your only step in a
   terminal.
4. Open `https://restored-laravel.test:8443/`. **Expected:** the record `before backup` is there. On
   `test-laravel.keelstead.dev` it is still deleted.

### Part B. Plain PHP

1. **Add site** → **PHP** → **Upload files** → **Choose ZIP archive**, version 1 → **Check files**.
2. **Everyone**, **Domain** `test-php.keelstead.dev`. Keep the database only if the application needs one.
3. **Advanced settings** → **Add folder** `data`, *Kept*. Check **Public folder**. Set **Health path** to a page that
   answers without a sign-in, such as `/`.
4. **Create site and put it online**. **Expected:** *Your site is online.* Let the application save a file.
5. **Deploy** version 2. **Expected:** the change is visible, the saved file is still there.
6. **Deploy** version 3. **Expected:** *The private health check failed*, and version 2 still answers. Press
   **Keep current version**.
7. **Roll back** to version 1, then **Roll back** again to version 2.
8. **Settings** → **Runtime** → **Change PHP version**. Choose the other version, press **Check files** and then
   **Deploy**. Open the site. Then **Roll back**.
9. **Files & SSH**: open `data`, press **Upload** for a small text file, and see it in the list.

### Close

**Owner:**

1. On both sites **Backups** → **Schedules** → **Remove**, if there is one. A retired site would keep it.
2. On the tab **Staging** of the Laravel site press **Remove staging**.
3. **Settings** → **Retire site** on both sites. Sign out.
4. Delete both DNS records. Empty `network.dns.localDomains` in Firefox.

**Operator:** retire the restored copy, compare the other sites with the start, run `keelstead doctor`, take the last
backup, switch the dashboard off and close the connection.

## When it has passed

| [Finish line](ROADMAP.md#when-a-type-is-finished) | Proven by |
| --- | --- |
| Online from every source, one page, one button | A1 GitHub, B1 to B4 ZIP, image in [v0.4.1](milestones/v0.4.1.md) |
| Every control in the 11 tabs works | A7, compared with the known list |
| No more steps than the preview | The owner's notes on each step |
| Deploy, failed update, rollback, staging, promotion, backup and restore on a real application | A3 to A6 and A8 |
| Everyday walkthrough without a terminal | A1 to A7 and part B. The restore is a terminal task by design. |

**Passed** means that every *Expected* came true. After that the owner decides for each finding: fix it before v0.4
closes, or place it in a later release. The known gap needs that decision too.

**Stop at once** if one of the existing sites is affected, data is missing, or a step asks for something this guide does
not name. The operator reads first and changes nothing without the owner's yes.

## Results

Not run yet.

| Step | Worked | Too long or unclear | Note |
| --- | --- | --- | --- |
