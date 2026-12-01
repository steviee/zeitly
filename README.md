# zeitly

Bildschirmzeit für Linux-Rechner im Heimnetz (CachyOS/Arch mit GNOME). Eltern sehen im
Browser, wie lange und womit ihre Kinder die Rechner nutzen, setzen ein Tageslimit über
alle Rechner, sperren sofort und geben angefragte Extrazeit frei, auch per Push aufs Handy.
Auf jedem Rechner setzt ein Agent die Regeln durch, auch ohne Netzwerk.

Design: [docs/specs/2026-12-01-zeitly-design.md](docs/specs/2026-12-01-zeitly-design.md)

## Teile

- **zeitly-server** läuft als Docker-Container im Heimnetz: Web-UI (HTTP, Port 8080),
  Agent-API (HTTPS mit selbstsigniertem, gepinntem Zertifikat, Port 8443), SQLite unter `/data`.
- **zeitly-agent** läuft auf jedem Rechner als root (`zeitly-agent.service`): misst pro
  Minute, warnt bei 10/5/1 Minuten, sperrt und beendet die Sitzung, verweigert die
  Anmeldung per PAM und hält seinen Sollzustand selbst aktuell.

## Server starten

In `deploy/docker-compose.yml` die beiden Adressen auf den eigenen Server setzen:

- `ZEITLY_PUBLIC_URL`: Adresse des Web-UI im Heimnetz, z. B. `http://zeitly.lan:8080`.
  Die Knöpfe in der ntfy-Nachricht rufen sie auf.
- `ZEITLY_AGENT_URL`: Adresse der Agent-API, z. B. `https://zeitly.lan:8443`.
  Sie landet bei der Installation in der Konfiguration des Agenten.

```bash
docker compose -f deploy/docker-compose.yml up -d --build
```

Dann `http://zeitly.lan:8080` öffnen und das erste Eltern-Login anlegen.

Ohne Docker geht es auch: `make all`, die Agent-Binary als
`<bin>/zeitly-agent-<version>` ablegen und den Server mit `ZEITLY_DATA`, `ZEITLY_BIN`,
`ZEITLY_PUBLIC_URL` und `ZEITLY_AGENT_URL` starten.

## Rechner hinzufügen

1. Unter **Rechner → Rechner hinzufügen** zeigt zeitly seinen SSH-Schlüssel. Ihn beim
   Zielnutzer in `~/.ssh/authorized_keys` eintragen (root oder ein Nutzer mit sudo).
2. Rechnername und Nutzer eingeben. zeitly prüft die Voraussetzungen und listet die Konten.
   Ein sudo-Passwort wird nur für diesen Lauf im Speicher gehalten.
3. Jedem Konto eine Person zuordnen oder „nicht verwaltet“ wählen.
4. zeitly installiert den Agenten und wartet auf den ersten Abgleich. Den Rest
   (PAM-Zeilen, pacman-Hook, Status-Starter, Schalter) richtet der Agent selbst ein.

Neue Konten auf einem Rechner erscheinen später als „Neues Konto – noch nicht zugeordnet“.

**Agent entfernen** auf der Seite des Rechners: Beim nächsten Abgleich nimmt der Agent alle
Änderungen zurück und löscht sich. Per SSH geht es mit
`/usr/lib/zeitly/zeitly-agent uninstall`.

## Benachrichtigungen

Unter **Einstellungen** ntfy-Server, Topic und optional ein Zugangs-Token eintragen. Eine
Anfrage kommt dann als Push mit „+15“, „+30“ und „Nein“. Jeder Knopf enthält ein
Einmal-Token, das nur für diese Anfrage gilt und nach 12 Stunden verfällt. Die Knöpfe
funktionieren nur im Heimnetz.

## Grenzen

zeitly ist eine Hürde, keine Festung (Spec 6.7):

- Verwaltete Konten dürfen keine Admin-Rechte haben. Dafür gibt es den Schalter
  „Kein Admin“; ohne ihn warnt das UI.
- Wer den Rechner von einem USB-Stick startet, umgeht zeitly. Dagegen helfen ein
  BIOS-Passwort und eine gesperrte Bootreihenfolge.
- Gemessen wird „läuft“, nicht „im Vordergrund“. Ein untätiger oder gesperrter
  Bildschirm zählt nicht.
- Ist der Server weg, rechnet der Agent mit dem letzten Stand weiter. Nutzt dieselbe
  Person in dieser Zeit zwei Rechner gleichzeitig, kann das Budget um diese Zeit
  überschritten werden.
- Fehlt die Agent-Binary, obwohl die PAM-Zeilen noch da sind, lässt die Anmeldung
  jeden durch (fail open). Deinstalliert wird trotzdem am besten über „Agent entfernen“
  bzw. `zeitly-agent uninstall`.
- Entsperrt jemand den Sperrbildschirm, zeigt GNOME zwar die Ablehnung, lässt ihn aber
  wieder in die Sitzung. Deshalb beendet zeitly die Sitzung 2 Minuten nach der Sperre.

## Entwicklung

```bash
make test   # go vet und go test -race
make all    # bin/zeitly-agent und bin/zeitly-server, statisch
make image  # Docker-Image
```

Beide Binaries sind statisch (`CGO_ENABLED=0`). Auf dem Client braucht der Agent nur
systemd, logind, NetworkManager, `notify-send`, `zenity` und `runuser`.
