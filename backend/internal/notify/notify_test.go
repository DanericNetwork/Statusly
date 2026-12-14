package notify

import (
	"strings"
	"testing"
	"time"
)

var at = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func TestRenderText(t *testing.T) {
	api := &Monitor{ID: 7, Name: "API"}
	down := Event{Kind: MonitorDown, At: at, Monitor: api}
	downReason := Event{Kind: MonitorDown, At: at, Monitor: api, Reason: "status 500"}
	up := Event{Kind: MonitorUp, At: at, Monitor: api, DowntimeSeconds: 2*3600 + 5*60}
	test := Event{Kind: Test, At: at}
	work := &Maintenance{ID: 3, Title: "Database upgrade"}
	started := Event{Kind: MaintenanceStarted, At: at, Maintenance: work}
	ended := Event{Kind: MaintenanceEnded, At: at, Maintenance: work}
	from := &Locations{Down: []string{"master", "agent-ams"}, Total: 3}
	downFrom := Event{Kind: MonitorDown, At: at, Monitor: api, Locations: from}
	downFromReason := Event{Kind: MonitorDown, At: at, Monitor: api, Locations: from, Reason: "status 500"}
	seen := Event{Kind: MonitorDown, At: at, Monitor: api, SeenFrom: "agent-ams"}
	seenReason := Event{Kind: MonitorDown, At: at, Monitor: api, SeenFrom: "agent-ams", Reason: "status 500"}
	upSeen := Event{Kind: MonitorUp, At: at, Monitor: api, SeenFrom: "agent-ams", DowntimeSeconds: 300}
	office := &Agent{ID: 2, Name: "Office"}
	offline := Event{Kind: AgentOffline, At: at, Agent: office}
	hostUp := Event{Kind: AgentOfflineHostReachable, At: at, Agent: office}
	hostDown := Event{Kind: AgentOfflineHostUnreachable, At: at, Agent: office}
	hostDownReason := Event{Kind: AgentOfflineHostUnreachable, At: at, Agent: office, Reason: "connection refused"}
	back := Event{Kind: AgentOnline, At: at, Agent: office}
	backAfter := Event{Kind: AgentOnline, At: at, Agent: office, OfflineSeconds: 720, Host: HostReachable}
	backDown := Event{Kind: AgentOnline, At: at, Agent: office, OfflineSeconds: 3600, Host: HostUnreachable}
	exportFailed := Event{Kind: ExportFailed, At: at, Reason: "export_passphrase is not set"}
	web := &Monitor{ID: 9, Name: "Web server"}
	cpu := &Breach{Metric: MetricCPU, Value: 95.4, Threshold: 90}
	cpuAlert := Event{Kind: ServerAlert, At: at, Monitor: web, Breach: cpu, BreachSeconds: 300}
	cpuAtOnce := Event{Kind: ServerAlert, At: at, Monitor: web, Breach: cpu}
	diskAlert := Event{Kind: ServerAlert, At: at, Monitor: web, Breach: &Breach{Metric: MetricDisk, Mount: "/data", Value: 92.6, Threshold: 92.5}}
	loadAlert := Event{Kind: ServerAlert, At: at, Monitor: web, Breach: &Breach{Metric: MetricLoad, Value: 7.2, Threshold: 4}, BreachSeconds: 600}
	cpuBack := Event{Kind: ServerAlertResolved, At: at, Monitor: web, Breach: cpu, BreachSeconds: 720}
	diskBack := Event{Kind: ServerAlertResolved, At: at, Monitor: web, Breach: &Breach{Metric: MetricDisk, Mount: "/", Value: 91, Threshold: 90}, BreachSeconds: 3600}
	rebooted := Event{Kind: ServerRebooted, At: at, Monitor: web, UptimeSeconds: 180}

	tests := []struct {
		language string
		ev       Event
		status   string
		text     string
	}{
		{"en", down, "down", "API is down."},
		{"en", downReason, "down", "API is down: status 500"},
		{"en", up, "up", "API is up again. It was down for 2 hours 5 minutes."},
		{"en", test, "", "This is a test notification from Acme Status. The channel works."},
		{"nl", down, "down", "API heeft een storing."},
		{"nl", downReason, "down", "API heeft een storing: status 500"},
		{"nl", up, "up", "API werkt weer. De storing duurde 2 uur 5 minuten."},
		{"nl", test, "", "Dit is een testmelding van Acme Status. Het kanaal werkt."},
		{"de", down, "down", "API hat eine Störung."},
		{"de", downReason, "down", "API hat eine Störung: status 500"},
		{"de", up, "up", "API ist wieder erreichbar. Die Störung dauerte 2 Stunden 5 Minuten."},
		{"de", test, "", "Dies ist eine Testbenachrichtigung von Acme Status. Der Kanal funktioniert."},
		{"en", started, "", "Maintenance started: Database upgrade."},
		{"en", ended, "", "Maintenance ended: Database upgrade."},
		{"nl", started, "", "Onderhoud begonnen: Database upgrade."},
		{"nl", ended, "", "Onderhoud afgelopen: Database upgrade."},
		{"de", started, "", "Wartung begonnen: Database upgrade."},
		{"de", ended, "", "Wartung beendet: Database upgrade."},
		{"fr", downReason, "down", "API is down: status 500"},
		{"", up, "up", "API is up again. It was down for 2 hours 5 minutes."},
		{"en", downFrom, "down", "API is down from 2 of 3 locations: master, agent-ams."},
		{"en", downFromReason, "down", "API is down from 2 of 3 locations (master, agent-ams): status 500"},
		{"en", seen, "down", "API is down, seen from agent-ams only."},
		{"en", seenReason, "down", "API is down, seen from agent-ams only: status 500"},
		{"en", upSeen, "up", "API is up again, seen from agent-ams only. It was down for 5 minutes."},
		{"nl", downFromReason, "down", "API heeft een storing vanaf 2 van 3 locaties (master, agent-ams): status 500"},
		{"nl", seenReason, "down", "API heeft een storing, alleen gezien vanaf agent-ams: status 500"},
		{"de", downFrom, "down", "API hat eine Störung von 2 von 3 Standorten aus: master, agent-ams."},
		{"de", upSeen, "up", "API ist wieder erreichbar, nur von agent-ams aus gesehen. Die Störung dauerte 5 Minuten."},
		{"en", offline, "", "Agent Office is offline. Its checks don't count until it reports again."},
		{"en", hostUp, "", "Agent Office is offline, but its host is still reachable. The agent process or its outbound network failed."},
		{"en", hostDown, "", "Agent Office is offline and its host is unreachable. The server is probably down."},
		{"en", hostDownReason, "", "Agent Office is offline and its host is unreachable: connection refused. The server is probably down."},
		{"en", back, "", "Agent Office is online again."},
		{"en", backAfter, "", "Agent Office is online again. It was offline for 12 minutes. Its host stayed reachable."},
		{"en", backDown, "", "Agent Office is online again. It was offline for 1 hour. Its host was unreachable."},
		{"nl", hostUp, "", "Agent Office is offline, maar zijn host is nog bereikbaar. Het agentproces of zijn uitgaande verbinding is uitgevallen."},
		{"nl", backAfter, "", "Agent Office is weer online. Hij was 12 minuten offline. Zijn host bleef bereikbaar."},
		{"de", hostDown, "", "Agent Office ist offline und sein Host ist nicht erreichbar. Der Server ist wahrscheinlich ausgefallen."},
		{"de", backDown, "", "Agent Office ist wieder online. Er war 1 Stunde offline. Sein Host war nicht erreichbar."},
		{"en", exportFailed, "", "The scheduled export failed: export_passphrase is not set. Check the transfer page."},
		{"nl", exportFailed, "", "De geplande export is mislukt: export_passphrase is not set. Kijk op de pagina Verhuizen."},
		{"de", exportFailed, "", "Der geplante Export ist fehlgeschlagen: export_passphrase is not set. Siehe die Seite Umzug."},
		{"en", cpuAlert, "", "Web server: CPU is at 95% (threshold 90%). It has been over the threshold for 5 minutes."},
		{"en", cpuAtOnce, "", "Web server: CPU is at 95% (threshold 90%)."},
		{"en", diskAlert, "", "Web server: disk /data is 93% full (threshold 92.5%)."},
		{"en", loadAlert, "", "Web server: load is 7.20 (threshold 4). It has been over the threshold for 10 minutes."},
		{"en", cpuBack, "", "Web server: CPU is back under its threshold of 90%. It was over for 12 minutes."},
		{"en", diskBack, "", "Web server: disk / is back under its threshold of 90%. It was over for 1 hour."},
		{"en", rebooted, "", "Web server: the server restarted. It has been up for 3 minutes."},
		{"nl", cpuAlert, "", "Web server: CPU staat op 95% (drempel 90%). Al 5 minuten boven de drempel."},
		{"nl", diskBack, "", "Web server: schijf / is weer onder de drempel van 90%. Dat duurde 1 uur."},
		{"nl", rebooted, "", "Web server: de server is herstart. Hij draait nu 3 minuten."},
		{"de", loadAlert, "", "Web server: Last ist 7.20 (Schwelle 4). Seit 10 Minuten über der Schwelle."},
		{"de", diskAlert, "", "Web server: Datenträger /data ist zu 93% voll (Schwelle 92.5%)."},
		{"de", cpuBack, "", "Web server: CPU ist wieder unter der Schwelle von 90%. Das dauerte 12 Minuten."},
		{"de", rebooted, "", "Web server: Der Server wurde neu gestartet. Er läuft seit 3 Minuten."},
	}
	for _, tt := range tests {
		t.Run(tt.language+"/"+string(tt.ev.Kind), func(t *testing.T) {
			msg := Render(tt.ev, Site{Name: "Acme Status", Language: tt.language})
			if msg.Text != tt.text {
				t.Errorf("text %q, want %q", msg.Text, tt.text)
			}
			if msg.Status != tt.status {
				t.Errorf("status %q, want %q", msg.Status, tt.status)
			}
			if msg.Event != tt.ev.Kind || msg.Monitor != tt.ev.Monitor || msg.Reason != tt.ev.Reason || !msg.Time.Equal(at) {
				t.Errorf("message %+v doesn't carry event %+v", msg, tt.ev)
			}
			if want := time.Duration(tt.ev.DowntimeSeconds) * time.Second; msg.Downtime != want {
				t.Errorf("downtime %v, want %v", msg.Downtime, want)
			}
		})
	}
}

func TestRenderDowntime(t *testing.T) {
	tests := []struct {
		language string
		seconds  int64
		want     string
	}{
		{"en", 0, "1 second"},
		{"en", 1, "1 second"},
		{"en", 45, "45 seconds"},
		{"en", 90, "1 minute 30 seconds"},
		{"en", 3600, "1 hour"},
		{"en", 3600 + 60 + 1, "1 hour 1 minute"},
		{"en", 2*86400 + 3*3600 + 4*60 + 5, "2 days 3 hours"},
		{"en", 86400 + 3*60, "1 day"},
		{"nl", 3600 + 1, "1 uur"},
		{"nl", 86400 + 2*3600, "1 dag 2 uur"},
		{"nl", 2*86400 + 60, "2 dagen"},
		{"nl", 61, "1 minuut 1 seconde"},
		{"nl", 2*60 + 2, "2 minuten 2 seconden"},
		{"de", 86400 + 3600, "1 Tag 1 Stunde"},
		{"de", 2*86400 + 2*3600, "2 Tage 2 Stunden"},
		{"de", 61, "1 Minute 1 Sekunde"},
		{"de", 2*60 + 2, "2 Minuten 2 Sekunden"},
	}
	for _, tt := range tests {
		ev := Event{Kind: MonitorUp, At: at, Monitor: &Monitor{ID: 1, Name: "API"}, DowntimeSeconds: tt.seconds}
		msg := Render(ev, Site{Language: tt.language})
		if !strings.HasSuffix(msg.Text, " "+tt.want+".") {
			t.Errorf("%s, %d s: %q, want it to end in %q", tt.language, tt.seconds, msg.Text, tt.want+".")
		}
		if !strings.HasSuffix(msg.DowntimeText, ": "+tt.want) {
			t.Errorf("%s, %d s: downtime %q, want it to end in %q", tt.language, tt.seconds, msg.DowntimeText, ": "+tt.want)
		}
	}
}

func TestRenderURL(t *testing.T) {
	api := &Monitor{ID: 7, Name: "API"}
	tests := []struct {
		name      string
		publicURL string
		monitor   *Monitor
		// maintenance names a maintenance window instead of a monitor.
		maintenance bool
		want        string
		// linkText labels the link; only a monitor's page gets one.
		linkText string
	}{
		{"monitor", "https://status.example.com", api, false, "https://status.example.com/monitors/7", "Open the monitor"},
		{"monitor, trailing slash", "https://status.example.com/", api, false, "https://status.example.com/monitors/7", "Open the monitor"},
		{"monitor, sub path", "https://example.com/status/", api, false, "https://example.com/status/monitors/7", "Open the monitor"},
		{"monitor, no public URL", "", api, false, "", ""},
		{"test event", "https://status.example.com/", nil, false, "https://status.example.com/", ""},
		{"test event, no public URL", "", nil, false, "", ""},
		{"maintenance", "https://example.com/status/", nil, true, "https://example.com/status/maintenance", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ev := Event{Kind: MonitorDown, At: at, Monitor: tt.monitor}
			switch {
			case tt.maintenance:
				ev.Kind, ev.Maintenance = MaintenanceStarted, &Maintenance{ID: 3, Title: "Work"}
			case tt.monitor == nil:
				ev.Kind = Test
			}
			kind := ev.Kind
			msg := Render(ev, Site{Name: "Acme", Language: "en", PublicURL: tt.publicURL})
			if msg.URL != tt.want {
				t.Errorf("URL %q, want %q", msg.URL, tt.want)
			}
			if msg.LinkText != tt.linkText {
				t.Errorf("LinkText %q, want %q", msg.LinkText, tt.linkText)
			}
			if msg.DowntimeText != "" {
				t.Errorf("DowntimeText %q on a %s event", msg.DowntimeText, kind)
			}
		})
	}
}
