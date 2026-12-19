# Gemeinsame Fernansicht

MJPEG zeigt farbige Mauspositionen anderer Sitzungen automatisch für drei Sekunden. Eine Windows-Sitzung hat weiterhin einen gemeinsamen Systemzeiger. Die Anzeige identifiziert keine Personen. Keine Änderung der lokalen Monitorauflösung.

GET /api/remote/stream?width=1920&height=1080 (view/admin, kein Body) liefert MJPEG in der gewünschten Größe bis 3840 × 2160 Pixel insgesamt. Bisherige scale-Aufrufe bleiben unverändert. Für Vollbild die Maße des sichtbaren Bereichs verwenden und Mauspositionen proportional auf die Desktopmaße umrechnen.

POST /api/remote/annotation (admin, Origin und CSRF) akzeptiert {"tool":"pen","x":100,"y":200,"toX":1200,"toY":1800}, {"tool":"laser","x":5000,"y":5000} und {"tool":"clear"}. Normierte Koordinaten 0 bis 10000. Antwort {"ok":true}. Maximal 512 Linien, zehn Minuten sichtbar, Laser drei Sekunden. Die Markierungen sind in den Streams dieses Agenten für alle Zuschauer sichtbar. Keine Speicherung von Koordinaten im Audit. Tests zu Rollen, CSRF, Farbwahl, Ablauf und Bildisolierung.
