# zeitly – Mehr Zeit anfragen und Restzeit sehen

Stand: 2026-12-01 · Status: entschieden (Abschnitt 10) · Ergänzt [zeitly-design](2026-12-01-zeitly-design.md) (Spec 6.3, 6.5)

## 1. Worum es geht

Ein Kind soll jederzeit sehen, wie viel Bildschirmzeit es heute noch hat, und rechtzeitig
mehr Zeit anfragen können, ohne dass es zeitly suchen muss. Eltern sollen Anfragen schnell
und bequem entscheiden, ohne dass Anfragen zur Dauerbelästigung werden.

Heute (Stand main, 84123f0) gibt es dafür:

- Warnungen bei 10, 5 und 1 Minute als kritische Benachrichtigung mit Knopf „Mehr Zeit
  anfragen“, danach ein zenity-Dialog (15/30/60 Minuten, Grund).
- Einmal nach dem Login „Heute noch N Minuten Bildschirmzeit“.
- Den Starter „zeitly“ im App-Menü: zeigt die Restzeit und bietet die Anfrage an.
- Eltern entscheiden im Web-UI oder per ntfy-Push mit „+15 / +30 / Nein“.
- Höchstens eine offene Anfrage pro Person, Anfragen verfallen nach 12 Stunden.

Was fehlt: eine **ständig sichtbare Restzeit** (kein Tray-Icon), ein Weg zur Anfrage
**nach der Sperre**, Schutz gegen **Anfrage-Spam** und eine **schnellere Rückmeldung**.

## 2. Was wir heute auf testbox gelernt haben

Diese Punkte schränken die Lösung ein und sind auf CachyOS mit GNOME 51 unter Wayland
geprüft (Abnahme Runde 2, `docs/acceptance.md`):

1. **Benachrichtigungen verschwinden still**, wenn der Absendername zu einer .desktop-Datei
   passt, der Absender aber nicht zu dieser App gehört. „zeitly“ passte zu
   `zeitly.desktop` und wurde verworfen. Heute heißt der Absender „Bildschirmzeit
   (zeitly)“. Jede neue Oberfläche muss das berücksichtigen.
2. **Kritische Benachrichtigungen bleiben stehen**, bis man sie wegklickt. Weitere warten
   dahinter. Wer die 10-Minuten-Warnung ignoriert, sieht die 5-Minuten-Warnung erst nach
   dem Wegklicken.
3. **Der Sperrbildschirm und GDM zeigen keine eigene Oberfläche.** Nur Text über PAM, und
   auch das nur als Fehlermeldung (`pam_nologin`). Knöpfe oder Eingaben sind dort nicht
   möglich.
4. **Entsperren läuft durch die PAM-Account-Phase**, GNOME lässt aber trotzdem in die
   Sitzung. Deshalb beendet zeitly die Sitzung 2 Minuten nach der Sperre.
5. **GNOME hat kein Tray.** Ohne Erweiterung gibt es keine Symbole in der oberen Leiste.
   Auf testbox ist nur dash-to-dock installiert; `gnome-shell-extension-appindicator`
   (Version 66) liegt in `extra`.
6. Entscheidungen erreichen den Rechner beim nächsten Abgleich, also **bis zu 60 Sekunden**
   später. Im Test fühlte sich das träge an.

## 3. Personen und Ziele

**Kind** (verwaltetes Konto, kein Admin): Will wissen, wie lange es noch spielen darf,
will eine Runde fertig spielen können und will nicht überrascht werden.

**Eltern** (Web-UI, ntfy am Handy): Wollen die Kontrolle behalten, schnell entscheiden
und nicht zehnmal am Abend dieselbe Frage bekommen.

**Ziele**

- Restzeit ist in der Sitzung ohne Klick sichtbar.
- Mehr Zeit anfragen geht mit höchstens zwei Klicks, auch kurz nach der Sperre.
- Eltern können die Zahl der Anfragen pro Person begrenzen, wenn sie wollen.
- Die Rückmeldung kommt in wenigen Sekunden.

**Nicht-Ziele**

- Anfragen am Anmeldebildschirm oder Sperrbildschirm (technisch nicht möglich, siehe 2.3).
- Eine eigene Kinder-App am Handy (später möglich, siehe Entscheidung E4).
- Verhandeln im Dialog („20 statt 30?“). Eltern wählen aus festen Knöpfen.

## 4. User Stories

### Kind

| # | Story | Akzeptanz |
|---|---|---|
| K1 | Als Kind sehe ich jederzeit oben im Bildschirm, wie viel Zeit ich heute noch habe. | Anzeige „1:25“ bzw. „25 min“ in der oberen Leiste, aktualisiert jede Minute; bei „kein Limit“ keine Zahl, nur Symbol. |
| K2 | Als Kind bekomme ich bei 10, 5 und 1 Minute eine Warnung, die ich nicht übersehen kann. | Warnung erscheint auch über Vollbild; eine neue Warnung ersetzt die vorige statt sich dahinter einzureihen. |
| K3 | Als Kind kann ich direkt aus der Warnung oder aus der Anzeige oben mehr Zeit anfragen. | Klick → Auswahl 15/30/60 + optional Grund → Bestätigung „Anfrage ist unterwegs“. |
| K4 | Als Kind erfahre ich innerhalb weniger Sekunden, ob meine Eltern Ja oder Nein gesagt haben. | Bei Entscheidung im UI oder per ntfy: Meldung in der Sitzung in ≤ 10 s. |
| K5 | Als Kind sehe ich, wenn eine Anfrage gerade nicht geht, und warum. | Klare Sätze: „Ohne Netzwerk …“, „Es gibt schon eine offene Anfrage“, „Du hast heute schon 3 Anfragen gestellt“, „Bitte warte noch 8 Minuten“, „Von deinen Eltern gesperrt“. |
| K6 | Als Kind kann ich in den ersten Minuten nach der Sperre noch mehr Zeit anfragen. | In der Sperr-Benachrichtigung „Zeit abgelaufen“ steht ebenfalls „Mehr Zeit anfragen“; wird die Anfrage genehmigt, bevor die Sitzung beendet ist, bleibt die Sitzung bestehen. |
| K7 | Als Kind, dessen Sitzung beendet wurde, weiß ich, wie es weitergeht. | Am Anmeldebildschirm: „Keine Bildschirmzeit mehr für heute. Wieder ab 04:00.“ (vorhanden). |

### Eltern

| # | Story | Akzeptanz |
|---|---|---|
| E1 | Als Elternteil bekomme ich eine Anfrage als Push und entscheide mit einem Tipp. | ntfy mit „+15 / +30 / Nein“ (vorhanden). |
| E2 | Als Elternteil sehe ich in der Anfrage, wie viel das Kind heute schon hatte. | Push-Text: „Alex möchte 30 Minuten mehr. Heute 2 h 10 min genutzt, davon 40 min Minecraft.“ |
| E3 | Als Elternteil kann ich pro Person festlegen, wie oft angefragt werden darf. | Optionale Einstellungen „Anfragen pro Tag“ und „Pause nach Ablehnung“, standardmäßig aus (unbegrenzt). |
| E4 | Als Elternteil kann ich Anfragen für heute abschalten. | Knopf „Heute keine Anfragen mehr“ in Übersicht und im Push nach einer Ablehnung. |
| E5 | Als Elternteil sehe ich, dass mein Kind die Restzeit sehen kann. | Rechner-Seite zeigt „Statusanzeige: aktiv / nicht installiert / ausgeschaltet“. |

## 5. Wo die Restzeit angezeigt wird

| Variante | Wie | Für | Gegen |
|---|---|---|---|
| **A. AppIndicator** | Agent installiert `gnome-shell-extension-appindicator` und schaltet sie systemweit ein; ein kleiner Prozess pro Sitzung (`zeitly-agent indicator`, Autostart über `/etc/xdg/autostart`) zeigt Symbol mit Restzeit und Menü „Mehr Zeit anfragen“. | Bewährte Erweiterung, auch KDE-tauglich (StatusNotifierItem); unser Code bleibt Go. | Text neben dem Symbol ist bei AppIndicator eingeschränkt (nur Label, je nach Version); Kind kann die Erweiterung in „Erweiterungen“ ausschalten, falls nicht gesperrt. |
| **B. Eigene GNOME-Shell-Erweiterung** | `zeitly@zeitly` zeigt „1:25“ direkt in der Leiste, Menü mit Anfrage; spricht mit dem Agenten über den vorhandenen Socket. | Schönste Darstellung, Zeit direkt sichtbar, kann auch Warnungen selbst groß zeigen. | Bricht potenziell mit jeder GNOME-Version (alle 6 Monate); JavaScript statt Go; Pflegeaufwand. |
| **C. Nur Benachrichtigungen** | Wie heute, plus Warnungen ersetzen sich, plus Bestätigungen. | Kein neuer Code im Shell-Prozess. | Restzeit nicht ständig sichtbar (K1 nicht erfüllt). |

**Empfehlung: A**, mit C als Grundlage (Benachrichtigungen bleiben der Hauptkanal). Die
Erweiterung wird über dconf für verwaltete Konten **eingeschaltet und gesperrt**
(`/etc/dconf/db/local.d/` plus `locks`), damit ein Kind sie nicht abschalten kann. Ist die
Erweiterung trotzdem aus, funktioniert alles weiter, nur ohne Anzeige; der Agent meldet
das (E5). B bleibt eine Option für später, falls das Label von A nicht reicht.

Der Indicator-Prozess ist ein Teil des Sollzustands wie die anderen (Spec 6.6): Paket
`gnome-shell-extension-appindicator`, dconf-Datei und Sperre, Autostart-Datei. „Entfernen“
nimmt alles zurück.

## 6. Abläufe

### 6.1 Normal

1. Restzeit läuft, Anzeige oben zeigt sie.
2. Bei 10 min: kritische Benachrichtigung „Noch 10 Minuten“ mit „Mehr Zeit anfragen“.
   Bei 5 und 1 min **ersetzt** die neue Warnung die alte (gleiche Benachrichtigungs-ID über
   `notify-send -r` bzw. `replaces_id`), damit nichts in der Warteschlange hängt (2.2).
3. Klick → Dialog → Anfrage an den Server. Bestätigung „Anfrage über 30 Minuten ist
   unterwegs“. Die Anzeige oben zeigt „Anfrage offen“.
4. Eltern entscheiden. Der Server weckt den Agenten (siehe 6.6), der zeigt in ≤ 10 s
   „+30 Minuten genehmigt“ bzw. „Anfrage abgelehnt“.

### 6.2 Nach der Sperre (Gnadenphase)

- Bei 0 wird gesperrt; die Benachrichtigung „Zeit abgelaufen“ enthält ebenfalls
  „Mehr Zeit anfragen“. Weil der Sperrbildschirm sie verdeckt, sieht das Kind sie nach dem
  Entsperren (GNOME lässt ja zurück in die Sitzung, siehe 2.4).
- Wird die Anfrage **vor** dem Beenden genehmigt (2 Minuten), bleibt die Sitzung bestehen.
- Neu: Ist eine Anfrage offen, verlängert sich die Frist bis zum Beenden auf **5 Minuten**
  (Entscheidung E2), damit Eltern Zeit zum Reagieren haben. Die Sitzung bleibt gesperrt.

### 6.3 Nach dem Beenden

- Am Anmeldebildschirm steht der Grund (vorhanden). Eine Anfrage ist von dort nicht
  möglich. Das Kind fragt persönlich oder auf anderem Weg (Entscheidung E4).
- Eltern können jederzeit gutschreiben; die Anmeldung geht beim nächsten Abgleich wieder.

### 6.4 Offline

- **Server weg, Netz da:** Restzeit läuft weiter mit dem letzten Stand (vorhanden).
  Anfragen sind nicht möglich: „zeitly ist gerade nicht erreichbar. Frag deine Eltern
  direkt.“ Die Anzeige zeigt ein kleines Offline-Zeichen.
- **Netz weg:** Countdown wie bisher; die Anzeige zeigt „Kein Netz – Sperre in 12 min“.
  Anfragen gehen nicht. Ohne Netz gibt es grundsätzlich keine Gutschrift (Spec 6.4).
- Es werden keine Anfragen offline gepuffert und später verschickt: Eine Anfrage von vor
  einer Stunde ist für Eltern wertlos und für das Kind verwirrend.

### 6.5 Manuelle Sperre

Während einer manuellen Sperre gibt es keine Anfragen (vorhanden). Die Anzeige zeigt
„Gesperrt bis 20:00“ bzw. „Gesperrt“.

### 6.6 Schnellere Rückmeldung

Heute holt der Agent Entscheidungen beim minütlichen Abgleich ab. Neu: **Solange eine
Anfrage offen ist, gleicht der Agent alle 5 Sekunden ab** (nur der leichte Teil: Regeln
und Entscheidungen, keine Minuten), höchstens 12 Stunden lang. Das ist einfacher und
robuster als eine dauerhafte Verbindung vom Server zum Agenten und passt zum Pull-Modell
(Spec 5).

## 7. Grenzen gegen Spam

Kinder sollen anfragen können (Entscheidung E3): Standardmäßig gibt es außer „eine offene
Anfrage gleichzeitig“ keine Grenze. Eltern können pro Person Grenzen einschalten.
Serverseitig durchgesetzt, der Agent zeigt nur den Grund an:

| Regel | Standard | Einstellbar |
|---|---|---|
| Offene Anfragen gleichzeitig | 1 | nein |
| Anfragen pro Tag | unbegrenzt | ja, optional 1–20 |
| Pause nach Ablehnung | keine | ja, optional in Minuten |
| Pause nach Genehmigung | 0 | nein |
| Minuten pro Anfrage | 15, 30 oder 60 | Auswahl einstellbar |
| Grund | optional, max. 200 Zeichen | – |
| „Heute keine Anfragen mehr“ | aus | Knopf für Eltern, gilt bis zum Tageswechsel |
| Offene Anfrage verfällt | nach 12 h | – (Token-Laufzeit) |

Abgelaufene Anfragen zählen nicht gegen das Tageslimit; abgelehnte schon.

## 8. Texte (Auswahl)

- Warnung: „Noch 10 Minuten Bildschirmzeit“ / „Danach wird die Sitzung gesperrt.“
- Gesperrt: „Bildschirmzeit für heute aufgebraucht“ / „Du kannst noch mehr Zeit anfragen.“
- Bestätigt: „Anfrage über 30 Minuten ist unterwegs. Du bekommst gleich Bescheid.“
- Ja: „+30 Minuten genehmigt“ · Nein: „Anfrage abgelehnt“
- Limit: „Du hast heute schon 3 Anfragen gestellt.“
- Pause: „Bitte warte noch 8 Minuten, bevor du wieder fragst.“
- Abgeschaltet: „Heute sind keine Anfragen mehr möglich.“

Absendername aller Benachrichtigungen: „Bildschirmzeit (zeitly)“ (siehe 2.1).

## 9. Umsetzung in Schritten

1. **Warnungen ersetzen sich** (`replaces_id`), Sperr-Meldung mit Anfrage-Knopf,
   Frist 5 Minuten bei offener Anfrage. Klein, nur Agent.
2. **Spam-Grenzen** im Server (Datenbank, API-Antworten mit Grund, Einstellungen in der
   Personen-Seite, „Heute keine Anfragen mehr“). Push-Text mit Tagesnutzung (E2).
3. **Schnelle Rückmeldung** (5-Sekunden-Abgleich bei offener Anfrage).
4. **Statusanzeige** über AppIndicator als Sollzustand-Teil, inklusive dconf-Sperre,
   Meldung an den Server (E5) und Abnahme auf testbox.

Jeder Schritt ist für sich nutzbar und wird auf testbox geprüft.

## 10. Entscheidungen (Maintainer, 2026-12-01)

| # | Frage | Entscheidung |
|---|---|---|
| E1 | Statusanzeige über AppIndicator (A) oder eigene Shell-Erweiterung (B)? | **AppIndicator** |
| E2 | Frist bis zum Beenden bei offener Anfrage verlängern (2 → 5 min)? | **Ja** |
| E3 | Standard-Grenzen gegen Spam? | **Nein.** Kinder sollen anfragen können; Grenzen nur als Option pro Person in der Verwaltung |
| E4 | Anfragen ohne Rechner (Web-Seite am Handy)? | **Nein** |
| E5 | Paket `gnome-shell-extension-appindicator` installieren und für verwaltete Konten fest einschalten? | **Ja** |
| E6 | Anzeige auch für nicht verwaltete Konten? | **Nein** |
