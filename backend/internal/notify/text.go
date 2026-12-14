package notify

import (
	"strconv"
	"strings"
	"time"
)

// texts are the message texts of one language. The verbs take the
// monitor's name first; test takes the site's name; downtime takes how
// long a monitor was down; the maintenance texts take the window's title;
// the agent texts take the agent's name (agentOnlineAfter also how long
// it was offline; hostUnreachableReason also the check's message, and the
// hostStayed texts nothing: they end agentOnline's). downFrom takes how many locations
// are down, of how many, and their names; the seenFrom texts take the
// agent's name after the monitor's. exportFailed takes why the scheduled
// export failed. The server texts take the monitor's name first:
// serverValue (by metric) the value and the threshold, serverDisk the
// mount and then those; serverOver, which ends either, how long the value
// has been past its threshold; serverBack the metric's name (serverNames,
// a disk's with its mount), the threshold and how long it was past it;
// serverRebooted how long the server has been up.
type texts struct {
	down, downReason, up, test           string
	downFrom, downFromReason             string
	downSeenFrom, downSeenFromReason     string
	upSeenFrom                           string
	maintenanceStarted, maintenanceEnded string
	agentOffline, agentOnline            string
	agentOnlineAfter                     string
	hostReachable, hostUnreachable       string
	hostUnreachableReason                string
	hostStayedReachable                  string
	hostWasUnreachable                   string
	masterUnreachable, masterReachable   string
	exportFailed                         string
	serverValue                          map[string]string
	serverDisk, serverOver, serverBack   string
	serverNames                          map[string]string
	serverRebooted                       string
	// downtime and openMonitor label the parts of a message that channels
	// with a layout, such as Slack, show on their own.
	downtime, openMonitor string
	// units name a day, an hour, a minute and a second: singular, plural.
	units [4][2]string
}

// languages holds the site languages. English is the fallback.
var languages = map[string]texts{
	"en": {
		down:                  "%s is down.",
		downReason:            "%s is down: %s",
		up:                    "%s is up again. It was down for %s.",
		downFrom:              "%s is down from %d of %d locations: %s.",
		downFromReason:        "%s is down from %d of %d locations (%s): %s",
		downSeenFrom:          "%s is down, seen from %s only.",
		downSeenFromReason:    "%s is down, seen from %s only: %s",
		upSeenFrom:            "%s is up again, seen from %s only. It was down for %s.",
		test:                  "This is a test notification from %s. The channel works.",
		maintenanceStarted:    "Maintenance started: %s.",
		maintenanceEnded:      "Maintenance ended: %s.",
		agentOffline:          "Agent %s is offline. Its checks don't count until it reports again.",
		agentOnline:           "Agent %s is online again.",
		agentOnlineAfter:      "Agent %s is online again. It was offline for %s.",
		hostReachable:         "Agent %s is offline, but its host is still reachable. The agent process or its outbound network failed.",
		hostUnreachable:       "Agent %s is offline and its host is unreachable. The server is probably down.",
		hostUnreachableReason: "Agent %s is offline and its host is unreachable: %s. The server is probably down.",
		hostStayedReachable:   "Its host stayed reachable.",
		hostWasUnreachable:    "Its host was unreachable.",
		masterUnreachable:     "Agent %s can't reach the Statusly server. It sends the alerts of its monitors itself until it can.",
		masterReachable:       "Agent %s reaches the Statusly server again.",
		exportFailed:          "The scheduled export failed: %s. Check the transfer page.",
		serverValue: map[string]string{
			MetricCPU:    "%s: CPU is at %s (threshold %s).",
			MetricMemory: "%s: memory is at %s (threshold %s).",
			MetricSwap:   "%s: swap is at %s (threshold %s).",
			MetricLoad:   "%s: load is %s (threshold %s).",
		},
		serverDisk: "%s: disk %s is %s full (threshold %s).",
		serverOver: "It has been over the threshold for %s.",
		serverBack: "%s: %s is back under its threshold of %s. It was over for %s.",
		serverNames: map[string]string{
			MetricCPU: "CPU", MetricMemory: "memory", MetricSwap: "swap", MetricLoad: "load", MetricDisk: "disk %s",
		},
		serverRebooted: "%s: the server restarted. It has been up for %s.",
		downtime:       "Downtime: %s",
		openMonitor:    "Open the monitor",
		units:          [4][2]string{{"day", "days"}, {"hour", "hours"}, {"minute", "minutes"}, {"second", "seconds"}},
	},
	"nl": {
		down:                  "%s heeft een storing.",
		downReason:            "%s heeft een storing: %s",
		up:                    "%s werkt weer. De storing duurde %s.",
		downFrom:              "%s heeft een storing vanaf %d van %d locaties: %s.",
		downFromReason:        "%s heeft een storing vanaf %d van %d locaties (%s): %s",
		downSeenFrom:          "%s heeft een storing, alleen gezien vanaf %s.",
		downSeenFromReason:    "%s heeft een storing, alleen gezien vanaf %s: %s",
		upSeenFrom:            "%s werkt weer, alleen gezien vanaf %s. De storing duurde %s.",
		test:                  "Dit is een testmelding van %s. Het kanaal werkt.",
		maintenanceStarted:    "Onderhoud begonnen: %s.",
		maintenanceEnded:      "Onderhoud afgelopen: %s.",
		agentOffline:          "Agent %s is offline. Zijn checks tellen niet mee tot hij weer meldt.",
		agentOnline:           "Agent %s is weer online.",
		agentOnlineAfter:      "Agent %s is weer online. Hij was %s offline.",
		hostReachable:         "Agent %s is offline, maar zijn host is nog bereikbaar. Het agentproces of zijn uitgaande verbinding is uitgevallen.",
		hostUnreachable:       "Agent %s is offline en zijn host is onbereikbaar. De server ligt waarschijnlijk plat.",
		hostUnreachableReason: "Agent %s is offline en zijn host is onbereikbaar: %s. De server ligt waarschijnlijk plat.",
		hostStayedReachable:   "Zijn host bleef bereikbaar.",
		hostWasUnreachable:    "Zijn host was onbereikbaar.",
		masterUnreachable:     "Agent %s kan de Statusly-server niet bereiken. Hij verstuurt de meldingen van zijn monitors zelf tot dat weer lukt.",
		masterReachable:       "Agent %s bereikt de Statusly-server weer.",
		exportFailed:          "De geplande export is mislukt: %s. Kijk op de pagina Verhuizen.",
		serverValue: map[string]string{
			MetricCPU:    "%s: CPU staat op %s (drempel %s).",
			MetricMemory: "%s: geheugen staat op %s (drempel %s).",
			MetricSwap:   "%s: swap staat op %s (drempel %s).",
			MetricLoad:   "%s: load is %s (drempel %s).",
		},
		serverDisk: "%s: schijf %s is %s vol (drempel %s).",
		serverOver: "Al %s boven de drempel.",
		serverBack: "%s: %s is weer onder de drempel van %s. Dat duurde %s.",
		serverNames: map[string]string{
			MetricCPU: "CPU", MetricMemory: "geheugen", MetricSwap: "swap", MetricLoad: "load", MetricDisk: "schijf %s",
		},
		serverRebooted: "%s: de server is herstart. Hij draait nu %s.",
		downtime:       "Storingsduur: %s",
		openMonitor:    "Monitor openen",
		units:          [4][2]string{{"dag", "dagen"}, {"uur", "uur"}, {"minuut", "minuten"}, {"seconde", "seconden"}},
	},
	"de": {
		down:                  "%s hat eine Störung.",
		downReason:            "%s hat eine Störung: %s",
		up:                    "%s ist wieder erreichbar. Die Störung dauerte %s.",
		downFrom:              "%s hat eine Störung von %d von %d Standorten aus: %s.",
		downFromReason:        "%s hat eine Störung von %d von %d Standorten aus (%s): %s",
		downSeenFrom:          "%s hat eine Störung, nur von %s aus gesehen.",
		downSeenFromReason:    "%s hat eine Störung, nur von %s aus gesehen: %s",
		upSeenFrom:            "%s ist wieder erreichbar, nur von %s aus gesehen. Die Störung dauerte %s.",
		test:                  "Dies ist eine Testbenachrichtigung von %s. Der Kanal funktioniert.",
		maintenanceStarted:    "Wartung begonnen: %s.",
		maintenanceEnded:      "Wartung beendet: %s.",
		agentOffline:          "Agent %s ist offline. Seine Prüfungen zählen nicht, bis er sich wieder meldet.",
		agentOnline:           "Agent %s ist wieder online.",
		agentOnlineAfter:      "Agent %s ist wieder online. Er war %s offline.",
		hostReachable:         "Agent %s ist offline, aber sein Host ist noch erreichbar. Der Agent-Prozess oder seine ausgehende Verbindung ist ausgefallen.",
		hostUnreachable:       "Agent %s ist offline und sein Host ist nicht erreichbar. Der Server ist wahrscheinlich ausgefallen.",
		hostUnreachableReason: "Agent %s ist offline und sein Host ist nicht erreichbar: %s. Der Server ist wahrscheinlich ausgefallen.",
		hostStayedReachable:   "Sein Host blieb erreichbar.",
		hostWasUnreachable:    "Sein Host war nicht erreichbar.",
		masterUnreachable:     "Agent %s erreicht den Statusly-Server nicht. Er sendet die Benachrichtigungen seiner Monitore selbst, bis es wieder klappt.",
		masterReachable:       "Agent %s erreicht den Statusly-Server wieder.",
		exportFailed:          "Der geplante Export ist fehlgeschlagen: %s. Siehe die Seite Umzug.",
		serverValue: map[string]string{
			MetricCPU:    "%s: CPU liegt bei %s (Schwelle %s).",
			MetricMemory: "%s: Arbeitsspeicher liegt bei %s (Schwelle %s).",
			MetricSwap:   "%s: Swap liegt bei %s (Schwelle %s).",
			MetricLoad:   "%s: Last ist %s (Schwelle %s).",
		},
		serverDisk: "%s: Datenträger %s ist zu %s voll (Schwelle %s).",
		serverOver: "Seit %s über der Schwelle.",
		serverBack: "%s: %s ist wieder unter der Schwelle von %s. Das dauerte %s.",
		serverNames: map[string]string{
			MetricCPU: "CPU", MetricMemory: "Arbeitsspeicher", MetricSwap: "Swap", MetricLoad: "Last", MetricDisk: "Datenträger %s",
		},
		serverRebooted: "%s: Der Server wurde neu gestartet. Er läuft seit %s.",
		downtime:       "Ausfallzeit: %s",
		openMonitor:    "Monitor öffnen",
		units:          [4][2]string{{"Tag", "Tage"}, {"Stunde", "Stunden"}, {"Minute", "Minuten"}, {"Sekunde", "Sekunden"}},
	},
}

func textsFor(language string) texts {
	if t, ok := languages[language]; ok {
		return t
	}
	return languages["en"]
}

// duration says how long d is in its two largest units, such as "2 hours
// 5 minutes", rounded to the second and at least one second.
func (t texts) duration(d time.Duration) string {
	secs := int64(max(d.Round(time.Second), time.Second) / time.Second)
	amounts := [4]int64{secs / 86400, secs % 86400 / 3600, secs % 3600 / 60, secs % 60}
	var parts []string
	for i, n := range amounts {
		if n == 0 {
			if len(parts) > 0 {
				break // "1 day", not "1 day 0 hours 3 minutes"
			}
			continue
		}
		unit := t.units[i][1]
		if n == 1 {
			unit = t.units[i][0]
		}
		parts = append(parts, strconv.FormatInt(n, 10)+" "+unit)
		if len(parts) == 2 {
			break
		}
	}
	return strings.Join(parts, " ")
}
