# Abnahme auf testbox

Protokoll zu Spec 10. Testrechner: testbox (CachyOS, GNOME unter Wayland, Kernel
7.3.6-cachyos, GDM). Server: `zeitly-server` nativ auf dem Entwicklungsrechner, Agent-API
per SSH-Rückwärtstunnel (`ssh -R 18443:127.0.0.1:8443`) erreichbar. Docker lief auf
keinem der beiden Rechner.

Auf testbox ist das Konto `alex` (UID 1000) angemeldet und wird benutzt. Deshalb gilt
für die erste Runde: Alex ist verwaltet, aber **ohne Limit** (nur messen). Alles, was
seine Sitzung sperren, beenden oder seine Anmeldung ablehnen würde, ist auf eine zweite
Runde mit Maintainers Okay verschoben.

## Runde 1 (2026-12-01, ohne Eingriff in Alex' Sitzung)

| # | Szenario | Ergebnis |
|---|---|---|
| 1 | Rechner hinzufügen | ✅ Assistent: SSH-Key bei root eingetragen, Verbindung, Prüfung (CachyOS, x86_64, alles vorhanden), Konto `alex` einer neuen Person zugeordnet, installiert, erster Abgleich nach wenigen Sekunden. Sollzustand: alle fünf Basis-Teile ok. Ein zweites, nicht verwaltetes Konto gibt es auf testbox nicht. |
| 2 | Apps mit Namen und Minuten | ✅ teilweise: laufendes Spiel „0 A.D.“ (GNOME-App) und Alacritty mit Namen erkannt. Steam und Minecraft sind auf testbox nicht installiert. Autostart-Programme (limine-snapper-notify, DiskUtilityNotify) erscheinen ebenfalls als Apps. |
| 6 | Server weg, Minuten nachliefern | ✅ Server 3 Minuten gestoppt: Agent zählte weiter (3 Minuten gepuffert), nach dem Neustart des Servers nachgeliefert. In der Datenbank 6 Minuten, 6 verschiedene, keine doppelt. |
| 7 | Teile von Hand löschen | ✅ `/etc/pam.d/gdm-password` gelöscht und die zeitly-Zeilen aus `/etc/pam.d/sshd` entfernt, dann `zeitly-agent reconcile` (wie der pacman-Hook): beide sofort wiederhergestellt, Ereignis „repariert: Anmeldesperre (PAM)“ im UI. |
| 9 | Deinstallation | ✅ bei der Vorab-Prüfung (Agent ohne Server): keine zeitly-Dateien, Units oder Verzeichnisse übrig, `/etc/pam.d` byte-gleich. |

Gefundene und behobene Fehler:

- GDM-PAM-Dateien liegen auf CachyOS nur unter `/usr/lib/pam.d`; die grafische Anmeldung
  war nicht abgesichert (6e20dd4).
- Deinstallation brach ab, wenn ein nie angewendeter Teil (`auto-updates`) entfernt
  werden sollte (3f0b7e5).
- Selbst-Update im Kreis, wenn die Binary eine andere Version meldet als ihr Dateiname
  (a8bda49).

Vorab geprüft ohne Server: PAM-Check über einen eigenen PAM-Dienst und `pam_acct_mgmt`
lehnt bei aufgebrauchtem Budget mit „Keine Bildschirmzeit mehr für heute. Wieder ab
04:00.“ ab, root wird nie geprüft. notify-send (mit und ohne Knopf) und zenity laufen in
Alex' Wayland-Sitzung.

## Runde 2 (2026-12-01, Maintainer am Bildschirm von testbox, Konto alex)

Alex mit kleinem Budget, Gnadenfrist 1 und Countdown 3 Minuten, damit die Abläufe
schnell durchlaufen. Zusätzlich das nicht verwaltete Testkonto `zeltern` (UID 1001).
Bildschirm teils per gnome-remote-desktop (VNC) mitgeschnitten.

| # | Szenario | Ergebnis |
|---|---|---|
| 3 | Warnungen und Anfrage | ✅ nach Fix: Warnung „Noch 10 Minuten Bildschirmzeit“ mit Knopf, Klick → Dialog → Anfrage im UI → „+15“ → „+15 Minuten genehmigt“ in der Sitzung. Ablehnen zeigt „Anfrage abgelehnt“. ntfy nicht getestet (kein Topic eingerichtet). |
| 4 | Ablauf, Sperre, Beenden, Login | ✅ Sperre bei 0, Sitzung 2 Minuten später beendet. GDM lehnt nach Fix mit „Keine Bildschirmzeit mehr für heute. Wieder ab 04:00.“ ab, SSH ebenso. `zeltern` meldet sich normal an. TTY nicht getestet (gleiche PAM-Zeilen in `login`). |
| 5 | Netz 3 Minuten weg | ✅ nach Fix: Hinweis „Sperre in 3 Minuten“, Netz zurück, keine Sperre, Ereignis „Netzwerk wieder da nach 3 min“. |
| 6 | Server weg | ✅ zusätzlich ungeplant: Tunnel 20 Minuten weg, Agent zählte offline weiter und sperrte bei 0 Restminuten (Spec 6.2). Nachgeliefert ohne Doppelzählung. |
| 8 | Schalter „Netzwerk sperren“ | ✅ polkit-Regel aktiv, alex darf Verbindungen nicht ändern („Insufficient privileges“), aus Gruppe `network` entfernt. Ausgeschaltet: Regel weg, Gruppe wiederhergestellt. |
| 11 | Manuelle Sperre bis 21:40 plus +15 | ✅ Sperre sofort, Sitzung nach 2 Minuten beendet, Anmeldung (GDM und SSH) trotz Gutschrift abgelehnt mit „Von deinen Eltern gesperrt.“ |
| 12 | Netz weg, Countdown abgelaufen, Neustart | ✅ Netz weg 22:05:30, Sperre 22:09:30, Sitzung beendet 22:11:30, Neustart 22:12. Danach lehnt GDM ab mit „Keine Netzwerkverbindung. Anmeldung erst wieder mit Netzwerk.“ Netz per Timer zurück 22:16:45, Anmeldung klappt, Ereignis „wieder da nach 12 min“. |
| 9 | Deinstallation über „Agent entfernen“ | ✅ beim nächsten Abgleich: Dienst gestoppt, keine zeitly-Dateien in /etc/pam.d, Hooks, Units, Anwendungen, polkit, sudoers; /usr/lib/zeitly, /var/lib/zeitly, /run/zeitly weg; Server-SSH-Key aus authorized_keys entfernt; Gruppen unverändert. |

Antworten auf die offenen Fragen aus dem Plan:

- **GDM zeigt die Ablehnung** nur, wenn sie als PAM-Fehlermeldung kommt. Die Info-Meldung
  von `pam_exec … stdout` ersetzt GDM sofort durch „Die Passwort-Legitimierung hat leider
  nicht geklappt“. Lösung: `pam_nologin file=/run/zeitly/pam-message` (29d1b8b).
- **Entsperren des Sperrbildschirms** durchläuft die PAM-Account-Phase und zeigt den Text,
  GNOME lässt trotzdem zurück in die Sitzung. Das Beenden nach 2 Minuten fängt das ab.
- **Benachrichtigungen** erscheinen nur, wenn der Absendername zu keiner .desktop-Datei
  passt. Mit „zeitly“ (= Status-Starter zeitly.desktop) verwirft GNOME 51 sie still (44b200d).
- Kritische Benachrichtigungen bleiben stehen, bis man sie wegklickt; weitere warten dahinter.
- Vollbild-Spiel und Controller-Untätigkeit: noch nicht geprüft.

Weitere Funde in Runde 2: Selbst-Update zweimal erfolgreich (29d1b8b, 44b200d), der
Reconciler hat dabei den alten PAM-Block ersetzt. Fehlt die Agent-Binary, kommt alex jetzt
herein (fail open), vorher wären alle Konten ab UID 1000 ausgesperrt gewesen.

Nach der Abnahme ist auf testbox kein zeitly mehr installiert. Übrig ist nur das
nicht verwaltete Testkonto `zeltern` (Anmeldung per Key des Entwicklungsrechners).

## Offen

- 10: zweiter Rechner mit derselben Person.
- Vollbild-Spiel, Controller, TTY-Anmeldung, ntfy mit echtem Topic.
- Docker-Build.
