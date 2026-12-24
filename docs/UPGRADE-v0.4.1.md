# Upgrade Keelstead from v0.3.14 to v0.4.1

> v0.4.1 is in development. This page covers what is built so far.

Install v0.4.1 the way you [installed v0.3.14](UPGRADE-v0.3.14.md#1-install-the-programs), with the v0.4.1 package. The queue stays at schema 6 and the inventory stays at 28 until you upgrade it yourself.

## Restarts and updates

**Restart** and **Deploy update** start a new copy, check it and switch to it while the old one keeps answering. After the switch, the old copy has 15 seconds to finish the requests it already holds. A longer request, such as a slow upload or export, is cut. Run those when nobody is waiting on one.

## Return to v0.3.14

You can go back while the inventory is at 28. The v0.3.14 agent does not know **Deploy update**. It keeps finished updates in its history, but does not start if one is waiting or running.

Check these first, with v0.4.1 still installed:

1. Run `keelstead agent pause`. Let running jobs finish and cancel the waiting ones.
2. Resolve every review hold.
3. Activate or discard every private release. **Continue** and **Keep current version** do the same in the dashboard.
4. Check that `keelstead agent status` shows dispatch paused and nothing open.

Then reinstall the v0.3.14 package and compare the sites, job history and `keelstead doctor` with your record.

### If the v0.3.14 agent does not start

This is what a skipped check looks like: `inconsistent or unverified dashboard action history`. Your sites keep running, and the refusal changes nothing in the queue.

1. Reinstall v0.4.1 and start the agent. It never runs an interrupted update again. It repairs that site first, then records what happened.
2. Run `keelstead agent pause`, then inspect the open jobs and the site they name.
3. Finish the four checks above. Resume dispatch, or return to v0.3.14.
