# zeitly – Design

Stand: 2026-12-01 · Status: Entwurf zur Freigabe

## 1. Worum es geht

zeitly ist eine Bildschirmzeit-Verwaltung für Linux-Rechner im Heimnetz (zunächst
CachyOS/Arch mit GNOME unter Wayland). Eltern sehen in einem Web-UI, wie lange und womit
ihre Kinder die Rechner nutzen, setzen Tageslimits, greifen mit einer Sperre ein und geben
angefragte Extrazeit frei. Auf jedem Rechner setzt ein Agent die Regeln durch, auch ohne
Netzwerk.

**Warum:** GNOME bringt Bildschirmzeit (Wohlbefinden) und Kindersicherung (malcontent) mit.
Beides gilt nur lokal pro Rechner, lässt sich nicht von außen einsehen oder steuern und
kennt kein rechnerübergreifendes Budget. Der Auslöser ist kid-pc: Ben spielt mehrere
Stunden am Tag, und die Eltern wollen das sehen und begrenzen, ohne jedes Mal in den
3. Stock zu gehen.

## 2. Ziele, Nicht-Ziele, Anti-Ziele

**Ziele (MVP)**
- Nutzungsdauer pro Person anzeigen: gesamt und pro App/Spiel (Steam, Flatpak, GNOME-Apps,
  Minecraft-Launcher, weitere Launcher über Regeln).
- Tageslimit pro Person, gültig über alle Rechner dieser Person.
- Elterliche Intervention: sofort sperren (optional bis zu einer Uhrzeit), Zeit gutschreiben.
- Warnungen vor Ablauf mit der Möglichkeit, mehr Zeit anzufragen. Eltern bekommen die
  Anfrage aufs Handy und entscheiden dort oder im Web-UI.
- Ist die Zeit abgelaufen, ist für verwaltete Konten keine Anmeldung möglich. Nicht
  verwaltete Konten (z. B. Eltern) melden sich am selben Rechner weiterhin normal an.
- Verbindungsverlust am Rechner führt zu einem Countdown bis zur Sperre (Abschnitt 6.4).
- Rechner im Web-UI hinzufügen; zeitly richtet den Agenten per SSH ein.
- Der Agent hält einen Sollzustand aufrecht und repariert Abweichungen selbst, z. B. nach
  OS-Updates.

**Nicht-Ziele (später möglich, Datenmodell soll es zulassen)**
- Wochenbudget, unterschiedliche Budgets je Wochentag.
- Limits pro App/Spiel, erlaubte Zeitfenster („nicht nach 21 Uhr“).
- Messung „im Vordergrund“ statt „läuft“ (braucht eine GNOME-Shell-Extension).
- Andere Desktops (KDE), andere Distributionen, Windows/macOS.
- Zugriff von unterwegs: später als Option per VPN. Direkt aus dem Internet nie.
- Mandantenfähigkeit.

**Anti-Ziele (wäre ein Fehlschlag, selbst wenn es technisch funktioniert)**
- zeitly verändert die verwalteten Konten selbst: Passwort, Sperrstatus, Shell. Das Konto
  bleibt „vanilla“. Einzige Ausnahme sind Gruppenmitgliedschaften, die der Admin
  ausdrücklich per Schalter wählt (6.6).
- Eltern oder andere nicht verwaltete Konten werden eingeschränkt oder gemessen.
- Ein Ausfall des Servers (Update, Neustart) sperrt Kinder aus.
- Sperre, Neuanmeldung und erneute Sperre laufen als Schleife.
- Ein Kind kann die Durchsetzung ohne root-Rechte abschalten.

## 3. Begriffe

| Begriff | Bedeutung |
|---|---|
| **Person** | Jemand mit Regeln (Budget, Härtungen). zeitly kennt keine Kategorie „Kind“. |
| **Rechner** | Ein Linux-Gerät mit installiertem Agenten. |
| **Konto** | Ein Linux-Benutzerkonto auf einem Rechner (UID ≥ 1000). Ist entweder *nicht verwaltet* oder *verwaltet* und dann genau einer Person zugeordnet. Eine Person kann Konten auf mehreren Rechnern haben. |
| **Budget** | Erlaubte Nutzungsminuten pro Tag für eine Person. „Kein Limit“ ist erlaubt (dann wird nur gemessen). |
| **Tag** | Beginnt zur Reset-Uhrzeit der Person (Standard 04:00), in der Zeitzone des Servers. |
| **Gutschrift** | Zusätzliche Minuten für eine Person an einem Tag (aus einer Anfrage oder von Hand). |
| **Sollzustand** | Die Systemkonfiguration, die der Agent auf seinem Rechner herstellt und hält (6.6). |

## 4. Ansätze

| | Ansatz | Bewertung |
|---|---|---|
| **A** ✅ | Eigener Agent und eigener Server, beide in Go. Der Agent misst, setzt durch und hält den Sollzustand; Regeln holt er per HTTP. | Deckt alle Anforderungen direkt ab: rechnerübergreifendes Budget, Durchsetzung offline, Netz-Countdown, Anfragen. Am meisten eigener Code. |
| B | Auf Timekpr-nExT aufbauen, der Server steuert es fern. | Messen und Sperren gibt es fertig, aber nur pro Rechner. Budget über Rechner, Netz-Countdown und Anfragen müssten daneben gebaut werden, und Timekpr bringt eigene Dialoge mit. Am Ende zwei Systeme. |
| C | Sollzustand per Ansible, dazu ein schlanker Python-Dienst zur Durchsetzung. | Python und Ansible auf dem Client können bei Updates brechen. Ohne Netz wird nichts repariert. Ebenfalls zwei Mechanismen. |

**Gewählt: A** (von Maintainer bestätigt).

## 5. Architektur

```
┌─ Docker-Container (LAN) ───────────────┐          ┌─ Rechner (CachyOS/GNOME) ──────────────┐
│ zeitly-server (Go, eine Binary)        │◄─HTTPS───│ zeitly-agent (Go, root, systemd)       │
│  · Web-UI (serverseitig, htmx)         │  Pull,   │  · Messung: logind + cgroup-Scopes     │
│  · Agent-API                           │  ~60 s   │  · Durchsetzung: Warnung/Sperre/PAM    │
│  · SQLite (/data)                      │          │  · Netzüberwachung (Countdown)         │
│  · ntfy-Push an Eltern                 │          │  · Sollzustand herstellen/reparieren   │
│  · SSH nur zur Erstinstallation ───────┼─────────►│  · Hilfsprozesse in der Nutzersitzung  │
└────────────────────────────────────────┘          └────────────────────────────────────────┘
```

- **Pull-Modell:** Der Agent meldet sich etwa alle 60 s beim Server, liefert Nutzungsdaten
  und Ereignisse und holt Regeln, Sollzustand, Gutschriften und Befehle (Sperren). Der
  Server baut keine Verbindungen zu Agenten auf, außer per SSH bei der Installation und
  Deinstallation.
- **Offline zuerst:** Der Agent trifft alle Entscheidungen lokal anhand des zuletzt bekannten
  Stands und puffert Nutzungsdaten, bis der Server wieder erreichbar ist.
- **Transport, zwei Ports:**
  - **Agent-API** über HTTPS mit selbstsigniertem Zertifikat, das der Server beim ersten
    Start erzeugt. Der Agent bekommt bei der Installation den Fingerabdruck und pinnt ihn.
    Authentifizierung per Geräte-Token (Bearer), eines pro Rechner.
  - **Web-UI und ntfy-Aktionen** über HTTP im Heimnetz, weil Handy-Browser und ntfy-Aktionen
    selbstsignierte Zertifikate ablehnen. Wer TLS will, stellt einen eigenen Reverse-Proxy
    davor.
  *(Meine Entscheidung: Token sind so im LAN nicht mitlesbar, und das UI bleibt am Handy
  ohne Zertifikatswarnungen nutzbar.)*
- **Erreichbarkeit:** nur im Heimnetz (Maintainers Entscheidung). Zugriff per VPN ist eine
  spätere Option; der Server wird nie direkt aus dem Internet erreichbar gemacht.

## 6. Agent

Eine statische Go-Binary `/usr/lib/zeitly/zeitly-agent`, betrieben als systemd-Dienst
`zeitly-agent.service` (root, `Restart=always`). Zustand liegt in `/var/lib/zeitly/`
(Konfiguration, Zertifikats-Pin, Token, letzter Serverstand, Puffer), lesbar nur für root.

### 6.1 Messung

Pro Minute, nur für verwaltete Konten:

- **Gesamtzeit:** Eine Minute zählt, wenn das Konto eine logind-Sitzung hat, die
  `Active=yes` und `IdleHint=no` ist. Damit zählt eine Hintergrundsitzung bei schnellem
  Benutzerwechsel nicht, ebenso wenig ein gesperrter oder untätiger Bildschirm. Spiele und
  Videos verhindern Idle in der Regel selbst und zählen deshalb weiter, das ist gewollt.
- **Pro App:** Der Agent liest die App-Scopes des Kontos aus
  `/sys/fs/cgroup/user.slice/user-<uid>.slice/user@<uid>.service/app.slice/`. Auf kid-pc
  belegt: `app-gnome-<desktop-id>-<pid>.scope`, `app-flatpak-<app-id>-<n>.scope`,
  `app-steam-app<appid>-<pid>.scope`, `app-<name>-<pid>.scope`. Jede in der Minute laufende
  App bekommt die Minute; Apps zählen parallel, die Summe pro App ist also ≠ Gesamtzeit.
  Gemessen wird „läuft“, nicht „im Vordergrund“. Pro App zählt nur unter derselben
  Bedingung wie die Gesamtzeit (Sitzung aktiv, nicht untätig). Ein über Nacht offenes Spiel
  zählt also nicht.
- **Namen:** Der Agent ermittelt einen App-Schlüssel und einen Anzeigenamen:
  - `app-gnome-*` und `app-flatpak-*` → `Name=` aus der passenden `.desktop`-Datei.
  - `app-steam-app<ID>` → `"name"` aus `steamapps/appmanifest_<ID>.acf` in der Steam-Bibliothek
    des Kontos (inkl. weiterer Bibliotheken aus `libraryfolders.vdf`).
  - **Regeln für Kindprozesse** innerhalb eines Scopes, weil Launcher ihr Spiel als
    Kindprozess starten (Minecraft als `java` im Scope des Modrinth- bzw. Prism-Launchers;
    Heroic/GOG und Lutris starten Wine-Prozesse). Eine Regel ordnet anhand der
    Kommandozeile einem eigenen App-Schlüssel zu (z. B. `java … net.minecraft…` →
    „Minecraft“). Die Regeln liegen auf dem Server, sind im UI ergänzbar und werden an den
    Agenten verteilt. Mitgeliefert: Minecraft (Modrinth, Prism, offizieller Launcher),
    Heroic, Lutris, Steam.
  - Fallback: der Scope-Name.

### 6.2 Budget und Abgleich

- Der Server ist die Quelle der Wahrheit für den **Tagesverbrauch einer Person über alle
  Rechner**. Bei jedem Abgleich bekommt der Agent pro verwaltetem Konto:
  `budget`, `gutschriften`, `verbraucht_gesamt` (alle Rechner, Stand Server), `sperre_bis`,
  Reset-Uhrzeit.
- Lokale Restzeit = `budget + gutschriften − verbraucht_gesamt − lokal_seit_letztem_abgleich`.
- **Parallele Nutzung zählt einmal:** Ist eine Person in derselben Minute auf zwei Rechnern
  aktiv, ist das eine Minute Verbrauch. Agenten melden Minuten mit Zeitstempel
  (Minutengrenze); der Server zählt pro Person jede Minute einmal. Pro App und pro Rechner
  bleibt jede Meldung sichtbar. *(Meine Entscheidung: eine Person kann nur an einem Platz
  sitzen.)*
- Ist der Server nicht erreichbar, die Netzwerkverbindung aber da, rechnet der Agent mit dem
  letzten Stand weiter. Nutzen in dieser Zeit zwei Rechner gleichzeitig dieselbe Person,
  kann das Budget um diese parallele Zeit überschritten werden. Das wird in Kauf genommen.
  *(Meine Entscheidung: Die Idee mit Zeitportionen ist damit gestrichen. Weil ein
  Verbindungsverlust ohnehin zum Countdown führt, ist der verbleibende Fall „Server weg“
  selten und harmlos, und ohne Portionen bleibt es deutlich einfacher.)*
- Nach einem Tageswechsel ohne Serverkontakt beginnt der Agent mit dem zuletzt bekannten
  Tagesbudget und `verbraucht = 0`.
- Uhrzeit: Kinder ohne Admin-Rechte können die Systemzeit nicht ändern. Bei Serverkontakt
  vergleicht der Agent seine Uhr mit dem Server; weicht sie um mehr als 5 Minuten ab,
  meldet er das als Ereignis.

### 6.3 Durchsetzung

Für jedes verwaltete Konto mit begrenztem Budget:

| Restzeit | Aktion |
|---|---|
| 10, 5, 1 min | Benachrichtigung (`critical`, erscheint auch über Vollbild) mit Restzeit und Knopf „Mehr Zeit anfragen“ |
| 0 | Sitzung sperren (`loginctl lock-session`) und eine Benachrichtigung „Zeit abgelaufen“ |
| 0 + 2 min | Sitzung beenden (`loginctl terminate-session`). Damit ist der Anmeldebildschirm frei, und andere Konten können sich anmelden. |

- **Login-Sperre per PAM:** Ein Prüfprogramm `/usr/lib/zeitly/pam-check` wird als
  `account required pam_exec.so …` in alle Anmeldewege eingehängt: GDM mit Passwort,
  GDM ohne Passwort (`nopasswdlogin`), GDM-Autologin, TTY-Login und SSH. Es fragt den Agenten
  lokal (Unix-Socket) und lehnt nur ab, wenn das Konto verwaltet ist und keine Zeit hat oder
  gesperrt ist. Für alle anderen Konten gibt es immer Erfolg zurück. Ist der Agent nicht
  erreichbar, wertet das Programm den zuletzt gespeicherten Zustand in `/var/lib/zeitly/`
  aus. Fehlt auch der, lässt es durch („fail open“), damit ein kaputter Agent niemanden
  aussperrt. root und nicht verwaltete Konten sind nie betroffen. Ein verwaltetes Konto
  mit Admin-Rechten wird ebenfalls durchgesetzt; das UI warnt dann, dass es zeitly umgehen
  kann (siehe Schalter „Kein Admin“).
- Die Ablehnung zeigt einen verständlichen Text, z. B. „Keine Bildschirmzeit mehr für heute.
  Wieder ab 04:00.“ Wie GDM PAM-Meldungen anzeigt, muss der Builder prüfen.
- **Sofort sperren aus dem Web-UI:** Wirkt wie Restzeit 0. Optional mit Endzeit, sonst bis
  zur Freigabe durch die Eltern.
- **Vorrang:** Eine manuelle Sperre aus dem Web-UI geht vor allem anderen. Eine Gutschrift
  hebt sie nicht auf; das geht nur mit „Entsperren“ im UI oder mit Ablauf ihrer Endzeit.
  Während einer manuellen Sperre sind keine Zeitanfragen möglich. Danach folgt die
  Netzwerk-Sperre (6.4), danach das Budget. *(Meine Entscheidung: eine bewusste
  Eltern-Entscheidung soll nicht nebenbei durch eine Freigabe aufgehoben werden.)*
- **Gutschrift bei abgelaufenem Budget:** Hebt die Budget-Sperre beim nächsten Abgleich auf.
  Eine schon beendete Sitzung bleibt beendet.
- Ob der Sperrbildschirm beim Entsperren ebenfalls die PAM-Account-Phase durchläuft, ist
  ungeklärt. Das Beenden nach 2 Minuten macht die Lösung davon unabhängig.

### 6.4 Netzwerkverlust (Variante C)

- Der Agent überwacht die Verbindung des Rechners selbst über NetworkManager per D-Bus,
  Fallback rtnetlink. „Verbindung weg“ heißt: kein aktives Gerät mit Link bzw. kein
  Default-Route. Den Fall „Server nicht erreichbar“ behandelt 6.2.
- Sobald die Verbindung weg ist und ein verwaltetes Konto aktiv ist:
  1. **2 Minuten Gnadenfrist**, ohne Hinweis (Router-Neustart, WLAN-Wackler).
  2. Dann **15-Minuten-Countdown** mit Benachrichtigung („Keine Netzwerkverbindung – Sperre in
     15 Minuten“) und Wiederholungen bei 5 und 1 Minute.
  3. Danach wie Restzeit 0 (Sperren, Beenden). Die PAM-Sperre gilt, bis die Verbindung wieder da ist.
- Kommt die Verbindung zurück, werden Countdown und Sperre aufgehoben; die normale Restzeit
  gilt wieder. Jede Unterbrechung wird mit Dauer als Ereignis gemeldet und im UI angezeigt.
- Gnadenfrist und Countdown sind pro Person einstellbar (Standard 2 und 15 min).
- Gilt nur für Personen mit begrenztem Budget; „kein Limit“ wird nie gesperrt.
- Der Zustand (Beginn des Verbindungsverlusts, Countdown abgelaufen) wird in
  `/var/lib/zeitly/` gespeichert. Ein Neustart setzt ihn nicht zurück: Ist der Countdown
  abgelaufen, bleibt die Anmeldung für betroffene Konten gesperrt, bis die Verbindung wieder
  da ist. Läuft er noch, geht er nach dem Neustart weiter. Damit gibt es keine Schleife
  „neu starten, wieder 15 Minuten“. *(Meine Entscheidung.)*
- Ohne Netz gibt es grundsätzlich keine Gutschrift.

### 6.5 Hilfsprozesse in der Nutzersitzung

Benachrichtigungen und Dialoge laufen in der Sitzung des Kontos. Der Agent startet sie als
dieses Konto mit `DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/<uid>/bus`:
- Benachrichtigungen: `notify-send -u critical -a zeitly -A request="Mehr Zeit anfragen" …`.
  Der Klick wird auf stdout zurückgegeben.
- Anfrage-Dialog: `zenity --forms` mit Auswahl 15/30/60 min und optionalem Grund.
- Statusanzeige: ein `.desktop`-Starter „zeitly“ (vom Sollzustand installiert) zeigt per
  zenity Restzeit und Knopf „Mehr Zeit anfragen“. Er spricht mit dem Agenten über einen
  Unix-Socket, auf den nur verwaltete Konten Zugriff haben. Der Socket erkennt das
  anfragende Konto per `SO_PEERCRED`.
- Nach dem Login einmal eine Benachrichtigung mit der heutigen Restzeit.
- Antwort der Eltern → Benachrichtigung „+30 min genehmigt“ bzw. „Anfrage abgelehnt“.
- Anfragen sind nur online möglich; offline zeigt der Dialog das an.
- Höchstens eine offene Anfrage pro Person.

### 6.6 Sollzustand (Reconciler)

Der Server liefert pro Rechner einen Sollzustand aus Basis-Teilen (immer) und Schaltern
(pro Person bzw. pro Rechner wählbar). Der Agent prüft ihn beim Start, alle 5 Minuten und
über einen pacman-Hook nach jeder Transaktion. Abweichungen stellt er wieder her und meldet
sie als Ereignis „repariert: …“. Wird ein Schalter ausgeschaltet, nimmt der Agent genau
seine eigene Änderung zurück. Alle von zeitly verwalteten Dateien tragen einen Kopfkommentar.

| Teil | Art | Inhalt |
|---|---|---|
| Agent-Unit | Basis | `zeitly-agent.service` aktiviert und läuft |
| Agent-Version | Basis | Weicht die Version vom Server ab, lädt der Agent die neue Binary über die gepinnte Verbindung, prüft den SHA-256 aus der Sync-Antwort und startet neu. Keine separate Offline-Signatur: Der Server hat ohnehin root-SSH-Zugang zu den Rechnern, ein kompromittierter Server ist also auch ohne Agent-Update root. *(Meine Entscheidung, Risiko bewusst akzeptiert.)* |
| PAM-Zeilen | Basis | `pam_exec`-Zeile in allen Anmeldewegen (6.3) |
| pacman-Hook | Basis | `/etc/pacman.d/hooks/zeitly.hook` löst die Prüfung aus |
| Server-SSH-Key | Basis | Public Key des Servers in `authorized_keys` des Provisionierungs-Nutzers (für spätere Deinstallation und Notfälle) |
| Status-Starter | Basis | `.desktop`-Datei für verwaltete Konten |
| **Netzwerk sperren** | Schalter (Person) | polkit-Regel: verwaltete Konten der Person dürfen NetworkManager nicht ändern (ein/aus, Verbindungen bearbeiten); optional dazu aus Gruppe `network` entfernen |
| **Kein Admin** | Schalter (Person) | Konten der Person nicht in `wheel` |
| **Updates erlaubt** | Schalter (Person) | sudoers-Ausnahme `pacman -Syu` (und `--noconfirm`) für die Konten der Person |
| **Automatische Updates** | Schalter (Rechner) | systemd-Timer `pacman -Syu --noconfirm` + `flatpak update --system` täglich, `Persistent=true` |

Gruppenänderungen sind die einzige Änderung am Konto selbst und passieren nur, wenn der
Admin den Schalter wählt. sudoers- und polkit-Dateien werden vor dem Schreiben validiert
(`visudo -cf`, Syntaxprüfung). Schlägt eine Prüfung fehl, wird nichts geschrieben und ein
Fehler gemeldet.

### 6.7 Manipulationsschutz (Annahmen)

- Verwaltete Konten haben keine root-Rechte. Das liefert der Schalter „Kein Admin“; ohne
  ihn warnt das UI deutlich.
- Der Agent läuft als root. Kinder können ihn nicht stoppen, die Uhr nicht stellen und
  Konfigurationsdateien nicht ändern.
- Außerhalb des Rahmens: Live-USB, BIOS, zweites Betriebssystem, fremde Konten. Das UI zeigt
  einen Hinweis (BIOS-Passwort, Bootreihenfolge).

## 7. Server

Go-Binary in einem Docker-Image. Daten in SQLite unter `/data` (Volume), dort auch
SSH-Key, Zertifikat und Agent-Binaries. Konfiguration über Umgebungsvariablen und das UI.

### 7.1 Datenmodell (Skizze)

- `admin` – Eltern-Login (Name, Passwort-Hash argon2id)
- `person` – Name, Reset-Uhrzeit, Schalter (Netzwerk sperren, kein Admin, Updates erlaubt),
  Netz-Gnadenfrist und -Countdown
- `budget_rule` – Person, Art (`daily`; später `weekly`, `weekday`), Minuten oder `null` = kein
  Limit. *(Eine Tabelle statt einer Spalte, damit das Wochenbudget ohne Umbau dazukommt.)*
- `device` – Hostname, SSH-Ziel und -Nutzer, Token-Hash, Agent-Version, zuletzt gesehen,
  Schalter „Automatische Updates“, Status des Sollzustands
- `account` – Rechner, UID, Benutzername, Person (`null` = nicht verwaltet)
- `app` – App-Schlüssel, Anzeigename, Art (steam/flatpak/desktop/rule), optional Symbol
- `app_rule` – Muster für Kindprozesse → App-Schlüssel
- `usage` – Person, Rechner, Konto, Tag, App-Schlüssel (oder `_total`), Minuten. Pro Minute
  ein Upsert, damit wiederholte Lieferungen idempotent sind (Agent sendet Minuten-IDs).
- `grant` – Person, Tag, Minuten, Grund, von wem
- `lock` – Person, von, bis (`null` = bis Freigabe), von wem
- `request` – Person, Rechner, Minuten, Grund, Status, Entscheidung, Zeitstempel
- `event` – Rechner, Art (Netz weg/zurück, Sperre, repariert, Uhr-Abweichung, Agent-Fehler), Daten, Zeit

### 7.2 Web-UI

Serverseitig gerendert (Go-Templates + htmx), mobil nutzbar, Deutsch.

- **Übersicht:** pro Person heute verbraucht/übrig, aktueller Rechner und laufende App, Status
  (aktiv / gesperrt / offline / Netz-Countdown); Knöpfe „Sperren“, „+15/+30/+60“. Offene
  Anfragen oben.
- **Person:** Verlauf (7/30 Tage, gesamt und pro App), Budget, Reset-Uhrzeit, Schalter,
  zugeordnete Konten, Ereignisse.
- **Rechner:** Liste mit Online-Status, Agent-Version und Sollzustand (ok / repariert / Fehler).
  Assistent „Rechner hinzufügen“, Knopf „Agent entfernen“.
- **Anfragen:** offen und Verlauf.
- **Einstellungen:** Eltern-Logins, ntfy-Ziel, App-Regeln.

### 7.3 Rechner hinzufügen (Provisionierung)

1. Der Server hat seit dem ersten Start ein eigenes SSH-Schlüsselpaar. Das UI zeigt den
   Public Key mit der Anleitung, ihn beim Zielnutzer (root oder sudo-Nutzer) einzutragen.
   Passwörter speichert zeitly nicht. Braucht sudo ein Passwort, wird es einmalig im
   Assistenten eingegeben, nur für diesen Lauf im Speicher gehalten und danach verworfen.
2. Der Server verbindet sich per SSH, prüft die Voraussetzungen (Arch-basiert, systemd,
   GNOME, `notify-send`, `zenity`, Architektur) und listet die Konten (UID ≥ 1000, ohne
   `nologin`).
3. Der Admin ordnet jedem Konto „nicht verwaltet“ oder eine Person zu (oder legt eine neue
   Person an).
4. Der Server kopiert Agent-Binary, Konfiguration (Server-URL, Zertifikats-Pin, Token) und
   systemd-Unit, aktiviert den Dienst und wartet auf den ersten Abgleich. Ab dann stellt der
   Agent den Sollzustand selbst her.
5. **Deinstallation:** Der Agent setzt alle Teile des Sollzustands zurück und entfernt sich
   anschließend selbst (per SSH ausgelöst oder als Befehl beim Abgleich).

Konto-Zuordnungen lassen sich später jederzeit im UI ändern. Neue Konten auf dem Rechner
meldet der Agent; sie sind zunächst „nicht verwaltet“, und das UI weist darauf hin.

### 7.4 Benachrichtigung der Eltern

Per ntfy (selbst gehostet oder ntfy.sh, Topic und Zugangs-Token im UI konfigurierbar; das
UI empfiehlt ein zugriffsgeschütztes Topic). Eine Anfrage erzeugt eine Push-Nachricht mit
Aktionsknöpfen „+15“, „+30“, „Nein“, die per HTTP-Aktion den Server im Heimnetz aufrufen.
Jede Aktions-URL enthält ein zufälliges Einmal-Token (128 Bit), das nur für diese eine
Anfrage gilt und mit ihrer Entscheidung oder nach 12 Stunden verfällt. Wer das Topic
mitliest, kann also höchstens genau diese Anfrage entscheiden. Unterwegs kommt die Nachricht
an, die Knöpfe funktionieren aber erst im Heimnetz (später per VPN). Außerdem enthält die
Nachricht einen Link ins UI. Weitere Ereignisse (Netz weg, Agent
offline > 1 h) lassen sich optional ebenfalls pushen.

### 7.5 Agent-API (Skizze)

- `POST /api/agent/sync` – Agent → Server: Minuten-Nutzung, Ereignisse, Konten, Status des
  Sollzustands, Version. Antwort: Regeln pro Konto (6.2), Sollzustand, App-Regeln, Befehle,
  Antworten auf Anfragen.
- `POST /api/agent/request` – Zeitanfrage
- `GET /api/agent/binary/<version>` – Agent-Update
- Alle mit Bearer-Token und HTTPS (gepinnt).

## 8. Rahmenbedingungen

- Referenzsystem kid-pc: CachyOS, Kernel 7.3, GNOME 51 unter Wayland, systemd/logind,
  NetworkManager, btrfs + snapper + snap-pac, `notify-send` (libnotify 0.8.9, mit
  `--action`), `zenity`, `malcontent` 0.14 (wird nicht verwendet), Root-Login nur per Key.
- Die Login-Shell von root ist fish. Die Provisionierung muss deshalb ausdrücklich `bash` bzw.
  `sh -c` verwenden.
- Server: läuft als Docker-Container im LAN, auch auf einem der verwalteten Rechner. Ist der
  Server-Rechner aus, gilt 6.2.

## 9. Dem Builder überlassen

- Paketstruktur, Bibliotheken (SSH, SQLite-Treiber, D-Bus), Build und Release der Agent-Binary.
- Wie die PAM-Zeile in die Anmeldewege kommt (eigene Datei per `include` oder direkte Zeile)
  – Hauptsache, sie übersteht Updates bzw. der Reconciler repariert sie.
- Exakte Erkennung „Verbindung weg“ (NetworkManager-State vs. Carrier vs. Default-Route).
- Aufbewahrungsdauer der Minutendaten (Vorschlag: Minuten 30 Tage, danach Tagessummen).
- Gestaltung des UI im Rahmen von 7.2.

## 10. Abnahme (Szenarien auf einer Test-VM mit CachyOS/GNOME)

1. Rechner hinzufügen, zwei Konten: eines verwaltet (Budget 20 min), eines nicht verwaltet.
2. Im verwalteten Konto ein Steam-Spiel und Minecraft starten → UI zeigt beide mit Namen
   und Minuten; Gesamtzeit zählt nur bei aktiver, nicht untätiger Sitzung.
3. Warnungen bei 10/5/1 min, Anfrage über die Benachrichtigung → ntfy-Push → „+15“ →
   Restzeit steigt, Kind bekommt die Bestätigung.
4. Zeit läuft ab → Sperre → nach 2 min Sitzung beendet → Login des verwalteten Kontos wird
   mit Text abgelehnt (GDM mit und ohne Passwort, TTY, SSH) → nicht verwaltetes Konto meldet
   sich normal an.
5. Kabel ziehen → nach 2 min Countdown → nach 15 min Sperre; Kabel vor Ablauf wieder
   einstecken → Countdown endet, Normalbetrieb.
6. Server-Container stoppen → Agent zählt mit letztem Stand weiter, keine Sperre; nach dem
   Start liefert er die gepufferten Minuten nach (keine Doppelzählung).
7. PAM-Datei und polkit-Regel von Hand löschen → innerhalb von 5 min repariert, Ereignis im UI.
   Ein `pacman -Syu`, das `/etc/pam.d/*` überschreibt → sofort repariert.
8. Schalter „Netzwerk sperren“ aus → polkit-Regel entfernt, Gruppe wiederhergestellt.
9. Agent deinstallieren → Rechner ist im Ausgangszustand, keine zeitly-Dateien übrig.
10. Person mit Konten auf zwei Rechnern: Nutzung auf beiden zählt gegen ein Budget;
    gleichzeitige Nutzung in derselben Minute zählt einmal.
11. Manuelle Sperre bis 20:00, dann „+15“ gutschreiben → Anmeldung bleibt bis 20:00 gesperrt.
12. Kabel ziehen, Countdown ablaufen lassen, neu starten → Anmeldung des verwalteten Kontos
    bleibt gesperrt; Kabel einstecken → Anmeldung möglich.
