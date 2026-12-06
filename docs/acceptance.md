# Acceptance on testbox

Log for spec section 10. Test machine: testbox (CachyOS, GNOME on Wayland, kernel
7.3.6-cachyos, GDM). Server: `zeitly-server` running natively on the development machine,
agent API reachable through an SSH reverse tunnel (`ssh -R 18443:127.0.0.1:8443`). Docker
was not running on either machine.

UI copy is quoted in English with the German original once in parentheses. These rounds
ran with the German UI, before the English texts existed.

On testbox the account `alex` (UID 1000) is logged in and in use. So for the first round:
Alex is managed, but **without a limit** (measuring only). Everything that would lock or
end his session or deny his login was postponed to a second round with the maintainer's
okay.

## Round 1 (2026-12-01, without touching Alex's session)

| # | Scenario | Result |
|---|---|---|
| 1 | Add PC | ✅ Wizard: SSH key added for root, connection, check (CachyOS, x86_64, everything present), account `alex` assigned to a new person, installed, first sync after a few seconds. Desired state: all five base parts ok. There is no second, unmanaged account on testbox. |
| 2 | Apps with names and minutes | ✅ partly: the running game "0 A.D." (GNOME app) and Alacritty recognized with names. Steam and Minecraft are not installed on testbox. Autostart programs (limine-snapper-notify, DiskUtilityNotify) also show up as apps. |
| 6 | Server gone, minutes delivered later | ✅ Server stopped for 3 minutes: the agent kept counting (3 minutes buffered) and delivered them after the server restarted. 6 minutes in the database, 6 distinct, none duplicated. |
| 7 | Delete parts by hand | ✅ Deleted `/etc/pam.d/gdm-password` and removed the zeitly lines from `/etc/pam.d/sshd`, then ran `zeitly-agent reconcile` (like the pacman hook): both restored immediately, event "repaired: login lock (PAM)" (DE: „repariert: Anmeldesperre (PAM)“) in the UI. |
| 9 | Uninstallation | ✅ during the preliminary check (agent without server): no zeitly files, units or directories left, `/etc/pam.d` byte-identical. |

Bugs found and fixed:

- On CachyOS the GDM PAM files only live under `/usr/lib/pam.d`; the graphical login was
  not protected (6e20dd4).
- Uninstallation aborted when a part that had never been applied (`auto-updates`) was to be
  removed (3f0b7e5).
- Self-update looped when the binary reported a different version than its file name
  (a8bda49).

Checked beforehand without a server: the PAM check, run through a dedicated PAM service
and `pam_acct_mgmt`, denies with "No screen time left today. Back at 04:00." (DE: „Keine
Bildschirmzeit mehr für heute. Wieder ab 04:00.“) when the budget is used up; root is never
checked. notify-send (with and without a button) and zenity run in Alex's Wayland session.

## Round 2 (2026-12-01, the maintainer at testbox's screen, account alex)

Alex with a small budget, grace period 1 and countdown 3 minutes, so the flows run through
quickly. In addition the unmanaged test account `parent2` (UID 1001). The screen was partly
recorded via gnome-remote-desktop (VNC).

| # | Scenario | Result |
|---|---|---|
| 3 | Warnings and request | ✅ after a fix: warning "10 minutes of screen time left" (DE: „Noch 10 Minuten Bildschirmzeit“) with button, click → dialog → request in the UI → "+15" → "+15 minutes approved" (DE: „+15 Minuten genehmigt“) in the session. Denying shows "Request denied" (DE: „Anfrage abgelehnt“). ntfy not tested (no topic set up). |
| 4 | Expiry, lock, session end, login | ✅ Lock at 0, session ended 2 minutes later. After a fix GDM denies with "No screen time left today. Back at 04:00.", SSH as well. `parent2` logs in normally. TTY not tested (same PAM lines in `login`). |
| 5 | Network gone for 3 minutes | ✅ after a fix: notice "Lock in 3 minutes" (DE: „Sperre in 3 Minuten“), network back, no lock, event "Network back after 3 min" (DE: „Netzwerk wieder da nach 3 min“). |
| 6 | Server gone | ✅ additionally, unplanned: tunnel gone for 20 minutes, the agent kept counting offline and locked at 0 remaining minutes (spec 6.2). Delivered later without double counting. |
| 8 | "Lock network" switch | ✅ polkit rule active, alex may not change connections ("Insufficient privileges"), removed from group `network`. Switched off: rule gone, group restored. |
| 11 | Manual lock until 21:40 plus +15 | ✅ Locked immediately, session ended after 2 minutes, login (GDM and SSH) denied despite the grant with "Locked by your parents." (DE: „Von deinen Eltern gesperrt.“) |
| 12 | Network gone, countdown expired, reboot | ✅ Network gone 22:05:30, lock 22:09:30, session ended 22:11:30, reboot 22:12. Afterwards GDM denies with "No network connection. You can log in again once the network is back." (DE: „Keine Netzwerkverbindung. Anmeldung erst wieder mit Netzwerk.“) Network back via timer at 22:16:45, login works, event "back after 12 min". |
| 9 | Uninstallation via "Remove agent" | ✅ on the next sync: service stopped, no zeitly files in /etc/pam.d, hooks, units, applications, polkit, sudoers; /usr/lib/zeitly, /var/lib/zeitly, /run/zeitly gone; server SSH key removed from authorized_keys; groups unchanged. |

Answers to the open questions from the plan:

- **GDM shows the denial** only if it arrives as a PAM error message. GDM immediately
  replaces the info message from `pam_exec … stdout` with its generic "Sorry, that didn't
  work. Please try again." (DE: „Die Passwort-Legitimierung hat leider nicht geklappt“).
  Solution: `pam_nologin file=/run/zeitly/pam-message` (29d1b8b).
- **Unlocking the lock screen** goes through the PAM account phase and shows the message,
  but GNOME still lets the user back into the session. Ending the session after 2 minutes
  catches that.
- **Notifications** only appear if the sender name matches no .desktop file. With "zeitly"
  (= status launcher zeitly.desktop) GNOME 51 drops them silently (44b200d).
- Critical notifications stay up until dismissed; further ones queue behind them.
- Fullscreen game and controller idleness: not checked yet.

Other findings in round 2: self-update succeeded twice (29d1b8b, 44b200d), and the
reconciler replaced the old PAM block in the process. If the agent binary is missing, alex
now gets in (fail open); before, every account from UID 1000 up would have been locked out.

After acceptance, zeitly is no longer installed on testbox. All that remains is the
unmanaged test account `parent2` (login with the development machine's key).

## Round 3 (2026-12-06, status window, elios, account elijah)

Setup as before, but the server runs on rubble (data in `~/.local/share/zeitly-dev`) and
the test machine is elios (CachyOS, GNOME, GTK 4.24, libadwaita 1.10). The agent updated
itself from 1d405c6 to 67d9dde and installed the new part `status-window`.

| # | Scenario | Result |
|---|---|---|
| W1 | Window opens in the session | ✅ started like the notification button does (`systemd-run --user` → `status-dialog`), real data from the socket. Without a limit: "Heute ohne Zeitlimit." and today's apps. |
| W2 | Remaining time, bar, reset | ✅ budget 480 min: "1:25 h", "395 von 480 Minuten genutzt", "wieder 8 Stunden ab 04:00". |
| W3 | Request pending | ✅ request for 30 min (socket op `request`, the same call as the button): spinner row with the time sent. |
| W4 | Denial and pause | ✅ "No" in the web UI: within 12 s the window shows the banner "Anfrage abgelehnt" and, before any click, "Bitte warte noch 10 Minuten, bevor du wieder fragst." with the controls disabled. |
| W5 | Top bar menu | ✅ (read over D-Bus) label "1:25 h"; menu "Heute noch 1 h 25 min Bildschirmzeit", "wieder 8 Stunden ab 04:00", separator, "Mehr Zeit anfragen …" (disabled during the pause), "Bildschirmzeit öffnen". |

![Request pending](screenshots/status-window-pending.png) ![Denied, pause](screenshots/status-window-denied.png)

Findings:

- **"Heute genutzt" lists autostart helpers** (Cachy-Update tray applet,
  limine-snapper-notify, DiskUtilityNotify) with the whole session time, because they run
  as their own app scopes. Already seen in round 1 (scenario 2); with the list now shown to
  the child it needs fixing in usage detection.
- The indicator process keeps running the old binary after a self-update until it is
  restarted (here by hand); the new menu items only appear after that.
- Both fixed in 4e763c9 and checked on elios: after the self-update the indicator unit was
  replaced on its own ("zeitly status indicator 4e763c9"), and from 21:33 the minutes are
  still counted but no longer attributed to the three helpers (minutes recorded earlier
  that day stay in the list until the reset).
- Not checked: clicking in the window itself (no screen access), the zenity fallback
  without libadwaita, the locked grace phase.

## Open

- 10: a second PC with the same person.
- Fullscreen game, controller, TTY login, ntfy with a real topic.
- Docker build.
