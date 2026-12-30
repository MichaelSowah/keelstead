# v0.4 closing test

**Written on 30 December 2026. Tried once on a local server, not yet on the real one.** The trial ran every step in a
browser that a script controlled, and found [ten things to decide](#findings-of-the-local-trial). The choices below need
the owner's answer first.

**Question.** Can a developer take a real Laravel application and a real plain PHP application from nothing to daily use
in the dashboard, without a terminal? This is the [test for v0.4](ROADMAP.md#v04--php-end-to-end). It must pass before
v0.4 closes.

**Two people.** The **owner** does what a developer would do, only in the browser. The **operator** does the tasks that
[belong in the terminal by design](milestones/post-v0.4-dashboard.md#part-c--terminal-by-design): the secure
connection, switching the dashboard on and off, and the restore.

## Choices before the start

| # | Choice | Recommendation |
| --- | --- | --- |
| 1 | Which Laravel application | [BookStack](https://github.com/BookStackApp/BookStack), a wiki on Laravel 13. Its own real update from 26.09.3 to 26.12.1 is part of the test. |
| 2 | Which plain PHP application | [PrivateBin](https://github.com/PrivateBin/PrivateBin), which saves notes as files. The update is from 2.1.0 to 2.1.1. |
| 3 | Where the files come from | BookStack from a small public test repository on GitHub, PrivateBin as a ZIP. The trial used ZIP files for both. A finished image was already proven in [v0.4.1](milestones/v0.4.1.md). |
| 4 | Which database | MySQL, because BookStack needs it. PrivateBin has none. **PostgreSQL is then not tested with a real application.** |
| 5 | Which server | The existing test server. It runs v0.4.7-rc.1. The program code of the release is the same, only the version number differs. |
| 6 | Two public names | `test-laravel.keelstead.dev` and `test-php.keelstead.dev` |
| 7 | How to look at a staging copy | Through the operator's connection, see [the known gap](#known-gap-a-staging-copy-has-no-open-button) |
| 8 | What happens afterwards | Retire both sites. Their data and backups stay on the server. |
| 9 | Findings 1 to 5 | Fix them before the run on the real server |

**Never use real customer data, real payment keys or a real mail account.** A private site and a public site can both
send mail and call other services.

### Known gap: a staging copy has no open button

Found while writing this guide. A staging copy answers only on the server itself, under a `.test` name. The dashboard
can create, check and promote it, but not show it. **Visit site** on a copy opens an address that no browser can reach.
**Open preview** exists only for a private site.

For this test the operator's connection also carries the staging address, and one setting in the separate Firefox
profile makes the name work. The local trial opened a staging copy through such a connection, but in Chrome. The Firefox
setting was tried only with a page on the Mac. A developer without a terminal cannot do any of this, so the test cannot
pass this point without a fix. It is [finding 4](#findings-of-the-local-trial).

## What the applications need

**npm does not run on the server.** Built front-end files must be in the repository or ZIP. Both applications bring
theirs. **A ZIP or repository may have up to 100 MiB**, and 500 MiB unpacked.

**The operator prepares all versions.** The owner writes no code.

| Version | BookStack | PrivateBin |
| --- | --- | --- |
| 1 | Release 26.09.3 | Release 2.1.0, with an empty folder `data` added |
| 2 | Release 26.12.1. It brings five new migrations. | Release 2.1.1 |
| 3 | Broken on purpose: 26.12.1 with a syntax error in `public/index.php` | Broken on purpose: 2.1.1 with a syntax error in `index.php` |
| 4 | 26.12.1 that calls itself `v26.12.1 - closing test` | Not needed |

- **From GitHub, push each version only just before its step.** A new site always takes the newest commit of the branch.
- **BookStack starts with a publicly known login**, named in its own documentation. Change the password while the site is
  still private.
- **Have ready** one `APP_KEY` for the staging copy. The operator makes one.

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

1. **Add site** → **PHP** → **Repository**. Enter **Repository** and **Branch**. With a ZIP choose **Upload files**
   instead.
2. Press **Check files** and wait for *Files checked*. The first check took 49 seconds in the trial. Keelstead sees that
   this is Laravel, and the title becomes **Add Laravel site**. The note names variables from `.env.example` that are not
   set. BookStack needs none of them.
3. **Who can open this site?** → **Only me for now**.
4. **Database engine** → *MySQL 8.0*. Keep the ticks for the database and for **Run database migrations**.
5. **Environment variables**: add `APP_PROXIES` with the value `*`. BookStack makes secure links only with it.
6. **Advanced settings** → **Add folder** `public/uploads`, *Kept*. Set **Health path** to `/icon.png`. BookStack has no
   `/up`, and all its other pages fail while the database is empty, see [finding 1](#findings-of-the-local-trial).
7. Enter your **Operator password** and press **Create private preview**.

**Expected:** *Your private preview is ready.*

8. Press **Open preview**, sign in and **change the password at once**. Create a book called `before backup`, with a
   cover picture.

#### A2. Put it online

1. On the site press **Put online**, enter `test-laravel.keelstead.dev` as **Domain** and press **Put online**.

**Expected:** the site is online over HTTPS. **Visit site** opens it, and the book and its picture are still there.

2. **Settings** → **Runtime settings** → **Edit** → **Health path** `/status` → **Save and restart**. **Expected:**
   *Runtime settings applied.* A picture as health path would not notice a broken version.

**Deploy**, **Roll back** and **Visit site** are on the tab **Overview** only.

#### A3. Update it, with a database change

1. Push version 2. On the site press **Deploy** → **Check for changes**, choose the commit and press **Check files**.
   With a ZIP choose the file instead.
2. **Do not press Add variables** in the note about `DB_HOST` and the others, see
   [finding 3](#findings-of-the-local-trial). The new migrations are in the list, and **Back up first** is ticked and
   cannot be removed. Press **Deploy**.

**Expected:** *Revision r… is online.* The book and its picture are still there.

#### A4. A bad update

1. Push version 3 and deploy it in the same way.

**Expected:** *The private health check failed* and *No traffic was switched.* Open the site in another tab: version 2
still answers.

2. Press **Keep current version**.

#### A5. Go back, and forward again

1. Press **Roll back**, read the review and press **Confirm rollback** → **Done**. **Expected:** version 1 is online and
   the book can be read. **Only read.** Saving fails, because the database already has the form of version 2. The review
   says that database changes stay.
2. Press **Roll back** again and confirm. **Expected:** version 2 is back.

#### A6. Try it in staging, then promote

1. **Settings** → **Runtime settings** → **Edit** → **Health path** `/icon.png` → **Save and restart**. The copy starts
   with an empty database, so finding 1 applies to it too.
2. Push version 4. **Deploy** → **Check for changes** → choose the commit → **Check files** → **Try in staging**.
3. **Staging domain** `stage-laravel.test` → **Review** → **Prepare staging** → **Done**.
4. On the tab **Staging** leave **Database** at *Start empty* and press **Create private copy**. Confirm with
   **Create private copy** → **Done**.
5. The copy has none of your variables. Press **Edit release**. That opens the copy. In its tab **Settings** click the
   heading **Environment**, then **Add variable** for each of these:

   | Name | Value |
   | --- | --- |
   | `APP_KEY` | The key from the operator |
   | `APP_URL` | `https://stage-laravel.test:8443` |
   | `APP_PROXIES` | `*` |

6. Go back to `test-laravel.keelstead.dev` → **Deploy**, choose the same commit → **Try in staging** → **Review** →
   **Staging · Deploy privately** → **Done**.
7. Tab **Staging** → **Edit release** → **Test in staging** → **Review** → **Staging · Activate locally** → **Done**.
   The review lists the migration, because the copy has its own empty database.
8. Open `https://stage-laravel.test:8443/`. **Expected:** BookStack without your book. Its **Settings** page shows
   `v26.12.1 - closing test`.
9. Back on the site, tab **Staging** → **Run checks**. **Expected:** *Ready to promote*. It is valid for two minutes.
10. In the same window **Review promotion** → tick the confirmation → type the domain → **Operator password**, if asked →
    **Promote release**.

**Expected:** version 4 is online on `test-laravel.keelstead.dev`, and the book is still there.

#### A7. Daily work

1. **Settings** → the heading **Environment** → **Add variable**, a harmless one → **Save and restart**. The site stays
   reachable.
2. **Workers & Cron** → the heading **Cron jobs** → **Add cron job** with `php artisan about` → **Run now** → **Output**.
3. **Logs**: find your own last visit in the source **Access**.
4. Look through all 11 tabs. Write down each control that you expected to work and that does not. Compare with
   [the known list](milestones/v0.4.7-plan.md#what-a-php-site-still-cannot-do).

#### A8. Backup and restore

1. Press **Back up** → **Start backup** and wait for the end. Then **delete** the book `before backup` in BookStack.
2. **Operator:** copy this backup to the Mac and start its restore as a private copy named `restored-laravel.test`, as in
   [the restore guide](BACKUP-RECOVERY.md#restore-a-site-without-overwriting-production). The site online is not touched.
3. In the terminal window that the operator names, type the path of your recovery key. This is your only step in a
   terminal.
4. **Operator:** the copy still has the address of the live site as `APP_URL` and would send the browser there. Set it
   with `keelstead site env set restored-laravel.test APP_URL=https://restored-laravel.test:8443`, then run
   `keelstead site restart restored-laravel.test`. See [finding 5](#findings-of-the-local-trial).
5. Open `https://restored-laravel.test:8443/` and **check the address after signing in**. **Expected:** the book and its
   picture are there. On `test-laravel.keelstead.dev` the book is still deleted.

### Part B. Plain PHP

1. **Add site** → **PHP** → **Upload files** → **Choose ZIP archive**, version 1 → **Check files**.
2. **Everyone**, **Domain** `test-php.keelstead.dev`. Remove the tick for the database.
3. **Advanced settings** → **Add folder** `data`, *Kept*. Leave **Public folder** and **Health path** as they are.
4. **Create site and put it online**. **Expected:** *Your site is online.* Create a note in PrivateBin and keep its link.
5. **Deploy** version 2. **Expected:** *Revision r2 is online.* The link still opens the note.
6. **Deploy** version 3. **Expected:** *The private health check failed*, after about 45 seconds, and version 2 still
   answers. Press **Keep current version**.
7. **Roll back** to version 1, then **Roll back** again to version 2. The note opens in both.
8. **Settings** → **Change PHP version** → *8.4* → **Check files** → **Deploy**. **Expected:** *PHP 8.4 is online.* Press
   **Done** and open the note. Then **Overview** → **Roll back**.
9. **Files & SSH**: open `data`, press **Upload** for a small text file, and see it in the list.

### Close

**Owner:**

1. On both sites **Backups** → the heading **Schedules** → **Remove**, with your password.
2. On the tab **Staging** of the Laravel site press **Remove staging**.
3. **Settings** → **Retire site** on both sites. It is refused as long as a schedule or a staging copy is left. Sign out.
4. Delete both DNS records. Empty `network.dns.localDomains` in Firefox.

**Operator:** retire the restored copy, compare the other sites with the start, run `keelstead doctor`, take the last
backup, switch the dashboard off and close the connection.

## When it has passed

| [Finish line](ROADMAP.md#when-a-type-is-finished) | Proven by |
| --- | --- |
| Online from every source, one page, one button | A1 GitHub, part B ZIP, image in [v0.4.1](milestones/v0.4.1.md) |
| Every control in the 11 tabs works | A7, compared with the known list |
| No more steps than the preview | The owner's notes on each step |
| Deploy, failed update, rollback, staging, promotion, backup and restore on a real application | A3 to A6 and A8 |
| Everyday walkthrough without a terminal | A1 to A7 and part B. The restore is a terminal task by design. |

**Passed** means that every *Expected* came true. After that the owner decides for each finding: fix it before v0.4
closes, or place it in a later release.

**Stop at once** if one of the existing sites is affected, data is missing, or a step asks for something this guide does
not name. The operator reads first and changes nothing without the owner's yes.

## Findings of the local trial

30 December 2026, 02:42 to 03:10 UTC. The released v0.4.7 package for ARM64 on a new Ubuntu 24.04 machine on the Mac, in
Chrome. **Nothing is fixed yet.**

| # | Finding | Effect | Recommendation |
| --- | --- | --- | --- |
| 1 | The first setup and the first staging deployment ask the health page before the migrations have made the tables. | An application whose health page needs its database cannot start. BookStack answered every page with an error 500. | Fix first |
| 2 | After such a failed first setup the health path cannot be corrected. **Settings** wants an active release first. | The only way on is to retire the site and create it again. | Fix together with 1 |
| 3 | On an update the note *Named in .env.example, but not set for this site* also names `DB_HOST`, `DB_DATABASE`, `DB_USERNAME` and `DB_PASSWORD`, which Keelstead supplies. | Whoever follows the note and adds one of them [turns off all supplied database settings](CLI.md#connection-settings). | Fix |
| 4 | A staging copy cannot be opened from the dashboard. | [The known gap](#known-gap-a-staging-copy-has-no-open-button) | Fix |
| 5 | A restored copy keeps the `APP_URL` of the live site, and the dashboard cannot change it. | BookStack sent the browser from the copy to the live site. A tester could change live data by mistake. | Fix |
| 6 | After a rollback the page still says that the earlier revision is online. After a change of the PHP version it shows the old one until the site is opened again. | Confusing. The server itself was right. | Fix, small |
| 7 | *No answer on port 8080* also appears when the application answers with an error. | Points to the wrong cause. | Fix, small |
| 8 | A kept folder that is missing in the files is refused only after the last button, and the text does not say that the folder must be in the files. | PrivateBin does not bring its `data` folder. | Fix, small |
| 9 | A local `.test` site gets an `APP_URL` without the port `8443`. | Only for local names, not for a public site. | Later |
| 10 | In **Add site**, BookStack's 103 migrations are one block of text. **Settings** says *Set by the image* for a site made from files. | Hard to read. | Fix, small |

## Results

### Local trial

| Step | Worked | Note |
| --- | --- | --- |
| A1 | After a second try | The first try with `/status` failed, findings 1 and 2 |
| A2, A3 | Yes | The update took 9 seconds with its backup |
| A4 | Yes | All 339 visitor requests during the bad update were answered |
| A5 | Yes | Saving in the older version fails, as expected |
| A6 | After a second try | Finding 1 again. The copy had to be made again. |
| A7 | Yes | Not every control in the 11 tabs was tried |
| A8 | Yes, with a correction in the terminal | Finding 5. The restore took 5 seconds. |
| Part B | After a second try | The folder `data` was missing, finding 8. All 465 visitor requests during the bad update were answered. The saved notes could not be downloaded directly. |
| Close | Yes | |

**Not covered by the trial:** a repository on GitHub, a public name with a real certificate, Firefox, two-factor login,
PostgreSQL, a change of BookStack's first password, and how a person finds the way through the pages.

### Real server

Not run yet.

| Step | Worked | Too long or unclear | Note |
| --- | --- | --- | --- |
