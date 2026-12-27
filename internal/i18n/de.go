package i18n

var de = map[string]string{
	// Command line
	"%d hosts, %d patterns, no problems found.": "%d Hosts, %d Muster, keine Probleme gefunden.",
	"No SSH config found at %s.":                "Keine SSH-Config unter %s gefunden.",
	"error":                                     "Fehler",
	"warning":                                   "Warnung",
	"unknown command %q":                        "unbekannter Befehl %q",
	"try:":                                      "Vorschlag:",
	"NAME\tADDRESS\tJUMP HOST\tSOURCE":          "NAME\tADRESSE\tJUMPHOST\tQUELLE",
	usageEN:                                     usageDE,

	// Problems
	"%q never matches: ssh knows only * and ? in patterns":                       "%q greift nie: ssh kennt in Mustern nur * und ?",
	"Include %s only applies inside %q":                                          "Include %s gilt nur innerhalb von %q",
	"move the Include to the top of the file":                                    "das Include an den Anfang der Datei setzen",
	"Include %s is nested too deeply and is ignored":                             "Include %s ist zu tief verschachtelt und wird ignoriert",
	"cannot read %s: %s":                                                         "%s ist nicht lesbar: %s",
	"%s looks like a backup, but an Include loads it as well":                    "%s sieht nach einem Backup aus, wird aber per Include mitgeladen",
	"move backups to a folder that no Include covers, e.g. ~/.ssh/config.backup": "Backups in einen Ordner legen, den kein Include lädt, z. B. ~/.ssh/config.backup",
	"ssh cannot use %q: %s":                                                      "ssh kann %q nicht verwenden: %s",

	"%s and %s are the same host, but ssh uses different values: %s":                      "%s und %s sind derselbe Host, ssh verwendet aber andere Werte: %s",
	"set these values in the Host block itself, a pattern only matches the name as typed": "diese Werte direkt im Host-Block setzen, ein Muster passt nur auf den eingegebenen Namen",

	// Interface
	"Hosts":                            "Hosts",
	"Patterns":                         "Muster",
	"Check":                            "Prüfung",
	"NAME":                             "NAME",
	"ADDRESS":                          "ADRESSE",
	"JUMP HOST":                        "JUMPHOST",
	"USER":                             "BENUTZER",
	"SOURCE":                           "QUELLE",
	"PATTERN":                          "MUSTER",
	"SETTINGS":                         "EINSTELLUNGEN",
	"PROBLEM":                          "PROBLEM",
	"WHERE":                            "STELLE",
	"direct":                           "direkt",
	"Search: name, address, jump host": "Suchen: Name, Adresse oder Jumphost",
	"%d of %d":                         "%d von %d",
	"Nothing found.":                   "Nichts gefunden.",
	"No problems found.":               "Keine Probleme gefunden.",
	"Connection":                       "Verbindung",
	"Path":                             "Weg",
	"target":                           "Ziel",
	"User":                             "Benutzer",
	"Port":                             "Port",
	"Agent":                            "Agent",
	"forwarded":                        "wird weitergeleitet",
	"Also known as":                    "Weitere Namen",
	"Defined in":                       "Definiert in",
	"Without ssc":                      "Ohne ssc",
	"Suggestion":                       "Vorschlag",
	"reading settings …":               "Einstellungen werden gelesen …",
	"%d problems in your SSH config, details with 3": "%d Probleme in deiner SSH-Config, Details mit 3",
	"1 problem in your SSH config, details with 3":   "1 Problem in deiner SSH-Config, Details mit 3",
	"Connection to %s closed.":                       "Verbindung zu %s beendet.",
	"ssh to %s ended with an error: %v":              "ssh zu %s endete mit einem Fehler: %v",
	"connect":                                        "verbinden",
	"search":                                         "suchen",
	"view":                                           "Ansicht",
	"reload":                                         "neu laden",
	"quit":                                           "beenden",
	"clear":                                          "leeren",
	"Press Enter to return to ssc.":                  "Enter drücken, um zu ssc zurückzukehren.",
	"Config reloaded.":                               "Config neu geladen.",
	"The window is too small.":                       "Das Fenster ist zu klein.",
}

// Usage is the help text of the command line.
const Usage = usageEN

const usageEN = `ssc - SSH Session Console

Usage:
  ssc             open the interface
  ssc check       look for problems in your SSH config
  ssc list        print all hosts
  ssc version     print the version

Options:
  -F file         use this SSH config instead of ~/.ssh/config

The language follows your system; SSC_LANG=en or SSC_LANG=de overrides it.
`

const usageDE = `ssc - SSH Session Console

Aufruf:
  ssc             Oberfläche öffnen
  ssc check       SSH-Config auf Probleme prüfen
  ssc list        alle Hosts ausgeben
  ssc version     Version ausgeben

Optionen:
  -F Datei        diese SSH-Config statt ~/.ssh/config verwenden

Die Sprache folgt dem System, SSC_LANG=en oder SSC_LANG=de legt sie fest.
`
