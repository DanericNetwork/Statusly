package agents

import (
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
	"github.com/DanericNetwork/statusly/backend/internal/auth"
)

// addChannel creates a notification channel through its routes, so its
// secrets are stored encrypted, and returns its id.
func (b *browser) addChannel(name, typ string, config map[string]any) int64 {
	b.e.t.Helper()
	got := b.do(http.MethodPost, "/api/notifications/channels", map[string]any{"name": name, "type": typ, "config": config})
	want(b.e.t, got, http.StatusCreated)
	return int64(got.body["channel"].(map[string]any)["id"].(float64))
}

// config fetches an agent's config with extra headers.
func (e *env) config(credential string, header map[string]string) agentapi.Config {
	e.t.Helper()
	got := e.agentWith(credential, header, "")
	want(e.t, got, http.StatusOK)
	return decode[agentapi.Config](e.t, got.body)
}

// An agent with local alerts gets its channels with their secrets in the
// clear, the SMTP settings only with an email channel, and the windows
// that cover its monitors; over plain http to another host than localhost
// the secrets are withheld, and turning local alerts off takes them out.
func TestConfigCarriesLocalAlerts(t *testing.T) {
	e := newEnv(t)
	admin := e.signUp("root@example.com", auth.RoleAdmin)
	a, credential := e.enrolled(admin, "Office")
	loc := strconv.FormatInt(a.ID, 10)
	hook := admin.addChannel("Ops", "webhook", map[string]any{"url": "https://hooks.example.com/ops", "secret": "signing-secret"})
	mail := admin.addChannel("Mail", "email", map[string]any{"to": []string{"ops@example.com"}})
	m := admin.addMonitor("Intranet", loc, hook)
	admin.addMonitor("Website", "master", hook, mail)
	starts := time.Now().UTC().Add(48 * time.Hour).Format("2006-01-02T15:04")
	got := admin.do(http.MethodPost, "/api/maintenance", map[string]any{"title": "Upgrade", "starts_at": starts, "locations": []string{loc}})
	want(t, got, http.StatusCreated)

	cfg := e.config(credential, nil)
	if cfg.LocalAlerts != nil || cfg.LocalAlertsWithheld != "" {
		t.Fatalf("local alerts while they are off: %+v %q", cfg.LocalAlerts, cfg.LocalAlertsWithheld)
	}
	if len(cfg.Maintenance) != 1 || cfg.Maintenance[0].Title != "Upgrade" || len(cfg.Maintenance[0].MonitorIDs) != 1 ||
		cfg.Maintenance[0].MonitorIDs[0] != m.ID || cfg.Maintenance[0].TimeZone != "UTC" {
		t.Fatalf("maintenance %+v", cfg.Maintenance)
	}
	off := cfg.Revision

	want(t, admin.do(http.MethodPatch, agentPath(a.ID, ""), map[string]any{"allow_local_alerts": true, "local_alert_channel_ids": []int64{hook}}), http.StatusOK)
	cfg = e.config(credential, nil)
	la := cfg.LocalAlerts
	if la == nil || cfg.Revision == off {
		t.Fatalf("no local alerts after turning them on: %+v", cfg)
	}
	if la.Agent.Name != "Office" || la.Site.Name != "Statusly" || la.SMTP != nil || la.WebPush != nil || len(la.Channels) != 1 {
		t.Fatalf("local alerts %+v", la)
	}
	c := la.Channels[0]
	if c.ID != hook || c.Type != "webhook" || len(c.MonitorIDs) != 1 || c.MonitorIDs[0] != m.ID ||
		decode[map[string]any](t, c.Config)["secret"] != "signing-secret" {
		t.Errorf("channel %+v %s, want the secret in the clear and only the agent's monitor", c, c.Config)
	}

	want(t, admin.do(http.MethodPatch, agentPath(a.ID, ""), map[string]any{"local_alert_channel_ids": []int64{hook, mail}}), http.StatusOK)
	la = e.config(credential, nil).LocalAlerts
	if la == nil || len(la.Channels) != 2 || la.SMTP == nil || la.SMTP.Password != testSMTP.Password || la.SMTP.Host != testSMTP.Host {
		t.Fatalf("with an email channel: %+v", la)
	}

	plain := e.config(credential, map[string]string{"Host": "status.example.com"})
	if plain.LocalAlerts != nil || plain.LocalAlertsWithheld == "" {
		t.Errorf("over plain http: %+v %q, want them withheld", plain.LocalAlerts, plain.LocalAlertsWithheld)
	}
	proxied := e.config(credential, map[string]string{"Host": "status.example.com", "X-Forwarded-Proto": "https"})
	if proxied.LocalAlerts == nil {
		t.Error("over https through the proxy: no local alerts")
	}

	want(t, admin.do(http.MethodPatch, agentPath(a.ID, ""), map[string]any{"allow_local_alerts": false}), http.StatusOK)
	if cfg := e.config(credential, nil); cfg.LocalAlerts != nil || cfg.Revision != off {
		t.Errorf("after turning them off: %+v, revision %q want %q", cfg.LocalAlerts, cfg.Revision, off)
	}
}

// Changing an agent's local alerts answers its waiting config poll at
// once, so turning them off removes its copy of the secrets without
// waiting for the poll to run out.
func TestLocalAlertsChangeWakesThePoll(t *testing.T) {
	e := newEnv(t)
	admin := e.signUp("root@example.com", auth.RoleAdmin)
	a, credential := e.enrolled(admin, "Office")
	hook := admin.addChannel("Ops", "webhook", map[string]any{"url": "https://hooks.example.com/ops"})
	admin.addMonitor("Intranet", strconv.FormatInt(a.ID, 10), hook)
	ctx := t.Context()
	go e.s.Run(ctx)
	cfg := e.config(credential, nil)

	answered := make(chan answer, 1)
	go func() {
		answered <- e.agentWith(credential, map[string]string{"If-None-Match": `"` + cfg.Revision + `"`}, "?wait=60s")
	}()
	time.Sleep(300 * time.Millisecond) // the poll is waiting
	want(t, admin.do(http.MethodPatch, agentPath(a.ID, ""), map[string]any{"allow_local_alerts": true, "local_alert_channel_ids": []int64{hook}}), http.StatusOK)
	select {
	case got := <-answered:
		want(t, got, http.StatusOK)
		if decode[agentapi.Config](t, got.body).LocalAlerts == nil {
			t.Errorf("the answer has no local alerts: %s", got.raw)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the poll didn't answer the change")
	}
}
