# Gestaltung der Oberfläche

Dieses Dokument legt fest, wie die Weboberfläche von remotelyOxygen aussieht und warum. Es beruht auf
einer Recherche (Dezember 2026). Gesucht wurde in Fachartikeln und Diskussionen nach Merkmalen, an denen
man KI-generierte Oberflächen erkennt, sowie in Hochschulvorlesungen zu visueller Gestaltung (HCI).
Die Oberfläche soll aussehen wie ein bewusst gestaltetes Windows-Verwaltungswerkzeug in der Tradition
von RemotelyAnywhere, nicht wie eine Vorlage.

**Zuständigkeit:** Das Frontend (`web/`) gestaltet und pflegt ausschließlich Claude (siehe `AGENTS.md`).

## 1. Was KI-generierte Oberflächen verrät – und was wir stattdessen tun

| Typisches KI-Merkmal | Warum es auffällt | Regel für remotelyOxygen |
|---|---|---|
| Farbverläufe (lila/indigo, „Glow“, Verlaufstext) | Häufigster Standard aus Trainingsdaten, signalisiert Beliebigkeit | **Keine Verläufe.** Flächen sind einfarbig. Farbe nur, wo sie etwas bedeutet. |
| Symbol in farbiger, abgerundeter Kachel über bzw. neben jeder Überschrift | Dekoration ohne Funktion, „Feature-Karten-Raster“ | Seitentitel ohne Symbolkachel. Symbole nur in Bedienelementen und Listen, wo sie Dinge unterscheiden (Prozess, Ordner, Laufwerk). |
| Alles in gleich großen, gleich gerundeten Karten mit weichem Schatten | Einheitsbrei ohne Hierarchie | Karten nur für eigenständige, einklappbare Bereiche (wie die RA-Kästen). Tabellen und Formulare stehen ohne Zusatzrahmen. Schatten nur für schwebende Ebenen (Menüs, Dialoge). |
| Einseitige dicke Farbränder (linker Akzentstreifen an Karten, Hinweisen) | Typisches Generator-Muster | Hinweise und Meldungen mit Symbol und Textfarbe, ohne Seitenstreifen. Einzige Ausnahme ist die Auswahlmarke der Navigation, weil Windows 11 sie genau so verwendet. |
| Überall Pillen und Abzeichen | Füllt Leere, verliert Bedeutung | Abzeichen nur für Zustände (läuft/gestoppt, Gast). |
| Alles zentriert, große „Hero“-Flächen, viel Leerraum | Marketing-Optik statt Werkzeug | Linksbündig, dichte Tabellen wie bei RA. Zentriert ist nur die Anmeldung. |
| Gleichförmige Abstände ohne Gliederung | Keine Nähe- und Gruppenbildung | Abstandsskala 4 · 8 · 12 · 16 · 24 · 32 px. Zusammengehöriges steht enger (Nähe), Gruppen haben mehr Abstand. |
| Deko-Diagramme ohne Achsen | Sieht nach Daten aus, sagt nichts | Diagramme nur mit Achse, Einheit und Legende. Die Mini-Anzeige links zeigt echte Werte mit Beschriftung. |
| Glasoptik, Weichzeichner, Neon-Schatten | Effekt statt Inhalt | Keine Weichzeichner- oder Leuchteffekte. |
| Werbesprache („nahtlos“, „mühelos“), Emojis | Platzhalter-Ton | Sachliche Bezeichnungen wie in Windows und RA: „Dienste“, „Neustartoptionen“, „Übernehmen“. |
| Pillenförmige Knöpfe, alles gleich groß | Kein Bezug zur Plattform | Fluent-Maße: Bedienelemente 4 px Radius, Flächen 8 px. Höhe 32 px, kompakt 28 px. |
| Generische Webschrift (Inter, Poppins) | Austauschbar | Systemschrift der Plattform: Segoe UI Variable (Windows), sonst San Francisco bzw. system-ui. |

## 2. Grundsätze aus den Vorlesungen

- **CRAP-Prinzipien** (Kontrast, Wiederholung, Ausrichtung, Nähe), wie sie in Vorlesungen zum Interaktionsdesign
  gelehrt werden:
  - **Kontrast** zeigt die Wichtigkeit an: Hauptknopf blau, alles andere neutral.
  - **Wiederholung:** gleiche Aufgaben sehen überall gleich aus (Tabellenkopf, Werkzeugleiste, Dialogfuß).
  - **Ausrichtung:** Nichts steht zufällig. Alles liegt auf einem gemeinsamen Raster mit einer
    linken Kante je Spalte und rechtsbündigen Zahlen.
  - **Nähe:** Beschriftung steht dicht am Feld, Gruppen sind durch mehr Abstand getrennt.
- **Raster:** Jede Seite nutzt dieselben Ränder (24 px) und Spalten (zwei gleich breite Spalten im
  Dashboard, zwei gleich breite Fenster im Dateitransfer). Symmetrie wird gemessen (E2E-Test).
- **Typografie:** wenige Stufen. Seitentitel 24 px, Kartentitel 15 px, Text 14 px, Tabellen 13 px,
  Hilfstexte 12 px. Zahlen in Tabellen mit gleich breiten Ziffern (`tabular-nums`).
- **Farbe sparsam und mit Bedeutung:**
  - **Hellblau** steht für Handlung und Auswahl sowie für CPU-Werte.
  - **Gelb** steht für Warnung und Speicher; Ordner sind gelb wie im Explorer.
  - **Silber** ist für Flächen und Linien.
  - **Rot** gibt es nur für Fehler und für endgültiges Löschen.
- **Erkennen statt Erinnern:** Tastenkürzel stehen im Menü neben dem Befehl. Zustände sind sichtbar
  (Statuszeile, Zustand von Diensten).
- **Fehler vermeiden:** Gefährliche Aktionen fragen nach und nennen die Folgen. Endgültiges Löschen,
  Neustart, Sperren der eigenen Adresse und Entzug der eigenen Rechte werden abgefangen.

## 3. Konkrete Regeln für den Code

1. Farben nur über die Variablen in `style.css`. Es gibt keine Hex-Werte in JavaScript und keine
   `style`-Attribute (das verbietet ohnehin die Content Security Policy).
2. Abstände nur aus der Skala `--s1 … --s6` (4 · 8 · 12 · 16 · 24 · 32 px).
3. Radien: `--r-c` 4 px (Bedienelemente), `--r` 8 px (Karten, Dialoge, Menüs).
4. Schatten: `--shadow-l` nur für Menüs, Dialoge und Hinweise.
5. Neue Seiten werden mit den Bausteinen aus `web/js/ui.js` gebaut (Seitenkopf, Werkzeugleiste,
   Tabelle, Formular). So sehen alle Seiten gleich aus.
6. Jede Liste hat Sortierung, einen Filter, einen leeren Zustand und eine Zeile mit der Anzahl.
7. Hell- und Dunkelmodus über `data-theme` am `<html>`-Element. Beide sind vollständig, Standard ist
   die Systemeinstellung.
8. Neue Seiten werden in `test/e2e.py` angeklickt, und es wird geprüft, dass keine JavaScript-Fehler auftreten.

## Quellen

Die Sammlungen zu KI-Merkmalen sind Meinungs- und Beobachtungsquellen. Die Vorlesungen sind die
fachliche Grundlage.

- pixelslop – Katalog von „AI-Slop“-Mustern in Weboberflächen (npm-Paket, 2025/26)
- Hacker-News-Diskussionen 2025/26 zu „AI-generated UI looks the same“ (lila Verläufe, Symbolkacheln, Einheitskarten)
- RWTH Aachen, Lehrstuhl Medieninformatik (Prof. Borchers): *Designing Interactive Systems I*, Vorlesung 5 „Visual Design“, WS 2024/25
- University of Washington, CSE 440 *Introduction to HCI*: Vorlesung „Visual Design“ (Ausrichtung, Raster, Nähe)
- MIT 6.813/6.831 *User Interface Design & Implementation*: „Graphic Design“ (Einfachheit, Kontrast, Raster)
- Microsoft Fluent 2 / Windows 11 Design Principles: Abstände, Radien, Typografie (learn.microsoft.com)
