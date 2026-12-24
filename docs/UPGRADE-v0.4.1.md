# Upgrade Keelstead from v0.3.14 to v0.4.1

> v0.4.1 is in development. This page covers what is built so far.

Install v0.4.1 the way you [installed v0.3.14](UPGRADE-v0.3.14.md#1-install-the-programs), with the v0.4.1 package. The queue stays at schema 6 and the inventory stays at 28 until you upgrade it yourself.

## Restarts and updates

**Restart** and **Deploy update** start a new copy, check it and switch to it while the old one keeps answering. After the switch, the old copy has 15 seconds to finish the requests it already holds. A longer request, such as a slow upload or export, is cut. Run those when nobody is waiting on one.

## Upgrade the inventory to 29

This is a separate step, and you can wait with it. Until then every earlier feature works, and the controls that need 29 stay visible but disabled, with the command beside them.

**There is no way back to v0.3.14 after this step** except restoring the set you saved before it. Follow [Inventory schema 29](CLI.md#inventory-schema-29).

After it, sites you set up from one form get the usual database names your framework reads, such as `DB_HOST` and `DATABASE_URL`. An existing site keeps the variables it has. It gets no new names, so **Deploy update** cannot run its Laravel migrations. Keep running those with [`site run`](CLI.md#one-off-application-commands). A name you set yourself always wins.

## Return to v0.3.14

You can go back only while the inventory is at 28. The v0.3.14 agent does not know **Deploy update**. It keeps finished updates in its history, but does not start if one is waiting or running.

Check these first, with v0.4.1 still installed:

1. Settle every private release while dispatch still runs. In the dashboard, use **Continue** or **Keep current version** on an interrupted update, and **Activate** or **Discard** on any other. Start no new changes.
2. Run `keelstead agent pause`. From here the dashboard refuses new changes. Let running jobs finish and cancel the waiting ones with `keelstead job cancel ID`.
3. An update that was still running can leave one more private release. Run `keelstead site status DOMAIN` for each site it changed. It shows the revision and the candidate ID. Then settle that release with one of the commands below.
4. Resolve every review hold.
5. Check that `keelstead agent status` shows dispatch paused and nothing open.

To keep the current version:

```bash
keelstead site discard DOMAIN --candidate=ID
```

To put the new version online, name the revision that is online now. Use `--local` instead of `--public` for a `.test` site:

```bash
keelstead site activate DOMAIN --candidate=ID --public --expected-revision=N
```

Then reinstall the v0.3.14 package and compare the sites, job history and `keelstead doctor` with your record.

### If the v0.3.14 agent does not start

This is what a skipped check looks like: `inconsistent or unverified dashboard action history`. Your sites keep running, and the refusal changes nothing in the queue.

1. Reinstall v0.4.1 and start the agent. It never runs an interrupted update again. It repairs that site first, then records what happened.
2. Inspect the open jobs and the sites they name. Dispatch is still paused if you paused it before, so settle private releases with the two commands above.
3. Finish the checks above and return to v0.3.14, or run `keelstead agent resume` to stay on v0.4.1.
