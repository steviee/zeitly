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

## Offen für Runde 2 (braucht Maintainers Okay)

- 3, 4, 11: Warnungen, Sperre, Beenden und Login-Ablehnung (GDM, TTY, SSH) mit kleinem
  Budget. Am besten mit einem eigenen Testkonto statt `alex`.
- 5, 12: Netzwerk trennen (Kabel/WLAN aus) für Countdown und Sperre über Neustart.
- 8: Schalter „Netzwerk sperren“ (ändert Alex' Gruppen und NetworkManager-Rechte).
- 10: zweiter Rechner mit derselben Person.
- Fragen aus dem Plan: Zeigt GDM die Ablehnungsmeldung? Läuft beim Entsperren des
  Sperrbildschirms die PAM-Account-Phase? Kommt `notify-send -u critical` über einem
  Vollbild-Spiel an? Zählt logind beim Spielen mit Controller als untätig?
