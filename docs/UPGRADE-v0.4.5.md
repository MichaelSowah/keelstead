# Upgrade Keelstead from v0.4.4 to v0.4.5

> **Draft.** v0.4.5 is not released. This note covers the programs and the new helper. The [release review](milestones/v0.4.5-plan.md#g-lab-review-and-rehearsal) completes it.

**Installing v0.4.5 and upgrading the inventory are separate decisions.** On inventory 32 every site works as before, and you can still return to v0.4.4. The PHP files, access secrets and prepared versions need schema 33, which is **one-way**. The queue stays at schema 7.

## 1. Install the programs

Follow [steps 1 to 6 of the v0.4.4 guide](UPGRADE-v0.4.4.md#1-install-the-programs), with v0.4.4 as the installed release. Then, as root in the unpacked package:

1. Stop `keelstead-password.socket` and `keelstead-agent.service`.
2. Install the three programs and the unit files. **Two unit files are new:** `keelstead-archive.socket` and `keelstead-archive@.service`.

   ```bash
   install -m 0644 keelstead-archive.socket keelstead-archive@.service /etc/systemd/system/
   ```
3. Reload systemd, start the two earlier units and enable the new socket.

   ```bash
   systemctl daemon-reload
   systemctl start keelstead-password.socket keelstead-agent.service
   systemctl enable --now keelstead-archive.socket
   ```
4. Check that all three programs report v0.4.5, then run `keelstead doctor`. On inventory 33 it also checks the archive helper.

There is no account to create. systemd makes the user `ks-archive` for as long as a helper runs.

If the socket is not running, every site keeps working. Only new PHP files cannot be unpacked, and the message names the command above.

## 2. Return to v0.4.4

This is possible on inventory 32 only. Follow the [v0.4.4 guide](UPGRADE-v0.4.4.md#return-to-an-earlier-release) with the v0.4.4 package and also remove what v0.4.4 does not know:

```bash
systemctl disable --now keelstead-archive.socket
rm /etc/systemd/system/keelstead-archive.socket /etc/systemd/system/keelstead-archive@.service
systemctl daemon-reload
```
