package kuma

import (
	"encoding/json"
	"fmt"
	"math"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/DanericNetwork/statusly/backend/internal/configdoc"
	"github.com/DanericNetwork/statusly/backend/internal/monitor"
	"github.com/DanericNetwork/statusly/backend/internal/statuspage"
)

// Options are the choices the admin makes for an import.
type Options struct {
	// DockerAgent is the agent, by name, that runs the Docker monitors.
	// Without one they are left out: only an agent can check a container.
	DockerAgent string
	// Today is the date a recurring window without a start date starts on.
	Today time.Time
	// Unavailable returns why Statusly refuses a new channel of a type
	// now, such as email before the mail settings are filled in, or "".
	// Such channels are left out, not refused with the whole file.
	Unavailable func(typ string) string
}

// Result is a Kuma file as a config file, with what it left out.
type Result struct {
	Doc configdoc.Document
	// Skipped are the objects left out, each with the reason.
	Skipped []Skipped
	// Notes are changes made on the way in that the admin should know of.
	Notes []Note
	// Push are the refs of the push monitors, which get a new URL.
	Push []string
}

// Skipped is an object of the Kuma file left out of the import.
type Skipped struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// Note is a change made to an object on the way in.
type Note struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Message string `json:"message"`
}

// Kinds the Result names, beside configdoc's. A Kuma notification becomes
// a channel, so it is named as one.
const (
	KindChannel     = configdoc.KindChannel
	KindMonitor     = configdoc.KindMonitor
	KindStatusPage  = configdoc.KindStatusPage
	KindMaintenance = configdoc.KindMaintenanceWindow
)

type converter struct {
	opts Options
	res  Result
	// channelRef and monitorRef are the refs of what was converted, by
	// Kuma id.
	channelRef map[int64]string
	monitorRef map[int64]string
	// monitorName names every Kuma monitor, converted or not.
	monitorName map[int64]string
}

// Convert turns src into a config file.
func Convert(src Source, opts Options) Result {
	if opts.Today.IsZero() {
		opts.Today = time.Now()
	}
	c := &converter{
		opts: opts,
		res: Result{
			Doc: configdoc.Document{
				Format: configdoc.Format, Monitors: []configdoc.Monitor{}, StatusPages: []configdoc.StatusPage{},
				Channels: []configdoc.Channel{}, MaintenanceWindows: []configdoc.MaintenanceWindow{},
			},
			Skipped: []Skipped{}, Notes: []Note{}, Push: []string{},
		},
		channelRef: map[int64]string{}, monitorRef: map[int64]string{}, monitorName: map[int64]string{},
	}
	c.channels(src.Notifications)
	c.monitors(src.Monitors)
	c.pages(src.Pages)
	c.windows(src.Maintenance)
	return c.res
}

func (c *converter) skip(kind, name, reason string) {
	c.res.Skipped = append(c.res.Skipped, Skipped{Kind: kind, Name: name, Reason: reason})
}

func (c *converter) note(kind, name, msg string) {
	c.res.Notes = append(c.res.Notes, Note{Kind: kind, Name: name, Message: msg})
}

func ptr[T any](v T) *T { return &v }

// clip shortens s to max characters.
func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

func raw(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // only maps and structs of plain values come here
	}
	return b
}

// ---- Channels ----

// channelTypes are the Kuma notification types the import takes.
var channelTypes = map[string]bool{
	"discord": true, "slack": true, "telegram": true, "webhook": true, "ntfy": true, "gotify": true, "smtp": true,
}

func (c *converter) channels(list []Notification) {
	type pending struct {
		n   Notification
		typ string
		cfg map[string]any
	}
	var keep []pending
	for _, n := range list {
		name := n.Name
		if name == "" {
			name = "Notification " + strconv.FormatInt(n.ID, 10)
		}
		n.Name = clip(name, 100)
		if !channelTypes[n.Type] {
			reason := "Statusly has no channel of this type."
			if n.Type != "" {
				reason = fmt.Sprintf("Statusly has no %s channel.", n.Type)
			}
			c.skip(KindChannel, n.Name, reason)
			continue
		}
		typ, cfg := c.channelConfig(n)
		if c.opts.Unavailable != nil {
			if why := c.opts.Unavailable(typ); why != "" {
				c.skip(KindChannel, n.Name, why+" Set it up in Statusly's settings, then import again.")
				continue
			}
		}
		keep = append(keep, pending{n: n, typ: typ, cfg: cfg})
	}
	names := make([]string, len(keep))
	for i, p := range keep {
		names[i] = p.n.Name
	}
	for i, ref := range configdoc.Refs(names, configdoc.ChannelFallback) {
		p := keep[i]
		c.channelRef[p.n.ID] = ref
		c.res.Doc.Channels = append(c.res.Doc.Channels, configdoc.Channel{
			Ref: ref, Name: p.n.Name, Type: p.typ, Config: raw(p.cfg),
			IsDefault: ptr(p.n.IsDefault), Enabled: ptr(p.n.Active),
		})
	}
}

// channelConfig maps a notification's settings to a channel's. Secrets go
// in as plain values; the import stores them encrypted.
func (c *converter) channelConfig(n Notification) (string, map[string]any) {
	k := n.Config
	set := func(cfg map[string]any, key string, v string) {
		if v = strings.TrimSpace(v); v != "" {
			cfg[key] = v
		}
	}
	switch n.Type {
	case "discord":
		cfg := map[string]any{"url": strings.TrimSpace(str(k, "discordWebhookUrl"))}
		set(cfg, "username", str(k, "discordUsername"))
		if prefix := strings.TrimSpace(str(k, "discordPrefixMessage")); prefix != "" {
			if mention, ok := discordMention(prefix); ok {
				cfg["mention"] = mention
			} else {
				c.note(KindChannel, n.Name, "The prefix message isn't carried over; only @here or a role mention is.")
			}
		}
		return "discord", cfg
	case "slack":
		if str(k, "slackchannel") != "" || str(k, "slackusername") != "" {
			c.note(KindChannel, n.Name, "The channel and user name overrides aren't carried over; messages go where the webhook points.")
		}
		return "slack", map[string]any{"url": strings.TrimSpace(str(k, "slackwebhookURL"))}
	case "telegram":
		cfg := map[string]any{
			"bot_token": strings.TrimSpace(str(k, "telegramBotToken")),
			"chat_id":   strings.TrimSpace(str(k, "telegramChatID")),
			"silent":    truthy(k["telegramSendSilently"]),
		}
		if thread, err := strconv.ParseInt(strings.TrimSpace(str(k, "telegramMessageThreadID")), 10, 64); err == nil && thread > 0 {
			cfg["message_thread_id"] = thread
		}
		return "telegram", cfg
	case "webhook":
		cfg := map[string]any{"url": strings.TrimSpace(str(k, "webhookURL"))}
		if h := str(k, "webhookAdditionalHeaders"); strings.TrimSpace(h) != "" {
			if headers, ok := headerMap(h); ok {
				cfg["headers"] = headers
			} else {
				c.note(KindChannel, n.Name, "The extra headers aren't valid JSON, so they're left out.")
			}
		}
		if ct := str(k, "webhookContentType"); ct != "" && ct != "json" {
			c.note(KindChannel, n.Name, "Statusly sends its own JSON body; the "+ct+" body isn't carried over.")
		}
		return "webhook", cfg
	case "ntfy":
		cfg := map[string]any{"topic": strings.TrimSpace(str(k, "ntfytopic"))}
		if server := strings.TrimSpace(str(k, "ntfyserverurl")); server != "" && server != "https://ntfy.sh" {
			cfg["server"] = server
		}
		if p := num(k, "ntfyPriority"); p >= 1 && p <= 5 {
			cfg["down_priority"] = p
		}
		switch method := str(k, "ntfyAuthenticationMethod"); {
		case method == "accessToken":
			set(cfg, "token", str(k, "ntfyaccesstoken"))
		case method == "usernamePassword" || (method == "" && str(k, "ntfyusername") != ""):
			set(cfg, "username", str(k, "ntfyusername"))
			set(cfg, "password", str(k, "ntfypassword"))
		}
		return "ntfy", cfg
	case "gotify":
		cfg := map[string]any{
			"server": strings.TrimSpace(str(k, "gotifyserverurl")),
			"token":  strings.TrimSpace(str(k, "gotifyapplicationToken")),
		}
		if p, ok := k["gotifyPriority"]; ok && p != nil {
			if v := num(k, "gotifyPriority"); v >= 0 && v <= 10 {
				cfg["down_priority"] = v
			}
		}
		return "gotify", cfg
	default: // smtp
		var to []string
		for _, a := range strings.Split(str(k, "smtpTo"), ",") {
			if a = strings.TrimSpace(a); a != "" {
				to = append(to, a)
			}
		}
		msg := "Mail goes out through the mail server in Statusly's settings"
		if host := str(k, "smtpHost"); host != "" {
			msg += ", not " + host
		}
		msg += "."
		if str(k, "smtpCC") != "" || str(k, "smtpBCC") != "" {
			msg += " CC and BCC addresses aren't carried over."
		}
		c.note(KindChannel, n.Name, msg)
		if to == nil {
			to = []string{}
		}
		return "email", map[string]any{"to": to}
	}
}

var roleMention = regexp.MustCompile(`^<@&(\d+)>$`)

// discordMention reads a Kuma prefix message as a Statusly mention: @here,
// or a role as <@&id>.
func discordMention(prefix string) (string, bool) {
	if prefix == "@here" {
		return prefix, true
	}
	if m := roleMention.FindStringSubmatch(prefix); m != nil {
		return m[1], true
	}
	return "", false
}

// headerMap reads headers as Kuma keeps them: a JSON object as text.
func headerMap(text string) (map[string]string, bool) {
	var obj map[string]any
	if err := json.Unmarshal([]byte(text), &obj); err != nil {
		return nil, false
	}
	out := make(map[string]string, len(obj))
	for k, v := range obj {
		if s, ok := v.(string); ok {
			out[k] = s
		} else {
			out[k] = strings.TrimSpace(string(raw(v)))
		}
	}
	return out, true
}

// ---- Monitors ----

func (c *converter) monitors(list []Monitor) {
	type pending struct {
		k Monitor
		m configdoc.Monitor
	}
	var keep []pending
	for _, k := range list {
		if k.Name == "" {
			k.Name = "Monitor " + strconv.FormatInt(k.ID, 10)
		}
		k.Name = clip(k.Name, monitor.MaxNameLength)
		c.monitorName[k.ID] = k.Name
		m, ok := c.monitor(k)
		if ok {
			keep = append(keep, pending{k: k, m: m})
		}
	}
	names := make([]string, len(keep))
	for i, p := range keep {
		names[i] = p.k.Name
	}
	for i, ref := range configdoc.Refs(names, configdoc.MonitorFallback) {
		p := keep[i]
		p.m.Ref = ref
		c.monitorRef[p.k.ID] = ref
		if p.m.Type == "push" {
			c.res.Push = append(c.res.Push, ref)
		}
		c.res.Doc.Monitors = append(c.res.Doc.Monitors, p.m)
	}
}

// monitor maps a Kuma monitor, or skips it.
func (c *converter) monitor(k Monitor) (configdoc.Monitor, bool) {
	m := configdoc.Monitor{Name: k.Name, Paused: ptr(!k.Active)}
	var cfg map[string]any
	switch k.Type {
	case "http", "keyword", "json-query":
		m.Type, cfg = "http", c.httpConfig(k)
	case "port":
		m.Type, cfg = "tcp", map[string]any{"host": strings.TrimSpace(k.Hostname), "port": k.Port}
	case "ping":
		m.Type, cfg = "ping", map[string]any{"host": strings.TrimSpace(k.Hostname)}
	case "dns":
		var ok bool
		if cfg, ok = c.dnsConfig(k); !ok {
			return m, false
		}
		m.Type = "dns"
	case "push":
		m.Type, cfg = "push", map[string]any{}
	case "docker":
		if c.opts.DockerAgent == "" {
			c.skip(KindMonitor, k.Name, "Choose an agent for the Docker monitors to import them: only an agent can check a container.")
			return m, false
		}
		m.Type, cfg = "docker", map[string]any{"container": strings.TrimSpace(k.DockerContainer)}
		m.Master, m.Agents = ptr(false), &[]string{c.opts.DockerAgent}
		c.note(KindMonitor, k.Name, "Runs on the agent "+c.opts.DockerAgent+"; check that it sees the container.")
	case "group":
		c.skip(KindMonitor, k.Name, "Statusly has no monitor groups; the monitors in it are imported on their own.")
		return m, false
	default:
		c.skip(KindMonitor, k.Name, fmt.Sprintf("Statusly has no %s monitor.", k.Type))
		return m, false
	}
	m.Config = raw(cfg)

	interval := k.Interval
	if interval < monitor.MinInterval || interval > monitor.MaxInterval {
		interval = min(max(interval, monitor.MinInterval), monitor.MaxInterval)
		c.note(KindMonitor, k.Name, fmt.Sprintf("Checks every %d seconds: Statusly checks every %d seconds to a day.", interval, monitor.MinInterval))
	}
	m.IntervalSeconds = ptr(int32(interval))
	// Kuma's push monitors have no timeout, and 0 elsewhere means its
	// default; both take Statusly's.
	if k.Timeout > 0 && k.Type != "push" {
		timeout := min(max(int32(min(math.Ceil(k.Timeout), monitor.MaxInterval)), 1), int32(interval)-1)
		m.TimeoutSeconds = ptr(timeout)
	}
	retries := k.Retries
	if retries > monitor.MaxRetries {
		retries = monitor.MaxRetries
		c.note(KindMonitor, k.Name, fmt.Sprintf("Retries %d times, Statusly's most.", retries))
	}
	m.Retries = ptr(int32(max(retries, 0)))
	m.Tags = ptr(tags(k.Tags))
	if k.UpsideDown {
		m.Paused = ptr(true)
		c.note(KindMonitor, k.Name, "Statusly has no upside down mode, so it's paused: it would report the opposite.")
	}

	channels := []string{}
	for _, id := range k.Notifications {
		if ref, ok := c.channelRef[id]; ok && !slices.Contains(channels, ref) {
			channels = append(channels, ref)
		}
	}
	m.Channels = &channels
	return m, true
}

// tags turns Kuma's tags, a name with an optional value, into Statusly's
// plain tags: "name" or "name:value".
func tags(list []Tag) []string {
	out := []string{}
	for _, t := range list {
		tag := strings.TrimSpace(t.Name)
		if v := strings.TrimSpace(t.Value); v != "" {
			tag += ":" + v
		}
		tag = clip(tag, monitor.MaxTagLength)
		if tag != "" && !slices.Contains(out, tag) && len(out) < monitor.MaxTags {
			out = append(out, tag)
		}
	}
	return out
}

// simplePath is a JSONata expression that is only a path, such as
// data.items[0].status, which Statusly's JSON check reads the same.
var simplePath = regexp.MustCompile(`^(\$\.)?[A-Za-z_][\w-]*(\.[A-Za-z_][\w-]*|\.\d+|\[\d+\])*$`)

// contentTypes are the bodies Kuma sends, with the header it adds.
var contentTypes = map[string]string{"json": "application/json", "form": "application/x-www-form-urlencoded", "xml": "application/xml"}

func (c *converter) httpConfig(k Monitor) map[string]any {
	cfg := map[string]any{"url": strings.TrimSpace(k.URL)}
	if method := strings.ToUpper(strings.TrimSpace(k.Method)); method != "" && method != "GET" {
		cfg["method"] = method
	}
	headers := map[string]string{}
	if strings.TrimSpace(k.Headers) != "" {
		if h, ok := headerMap(k.Headers); ok {
			headers = h
		} else {
			c.note(KindMonitor, k.Name, "The headers aren't valid JSON, so they're left out.")
		}
	}
	if body := k.Body; strings.TrimSpace(body) != "" {
		cfg["body"] = body
		if ct, ok := contentTypes[k.BodyEncoding]; ok && !hasHeader(headers, "Content-Type") {
			headers["Content-Type"] = ct
		}
	}
	if len(headers) > 0 {
		cfg["headers"] = headers
	}
	if k.MaxRedirects == 0 {
		cfg["follow_redirects"] = false
	}
	if len(k.Accepted) > 1 || (len(k.Accepted) == 1 && k.Accepted[0] != "200-299") {
		cfg["accepted_statuses"] = k.Accepted
	}
	if k.IgnoreTLS {
		cfg["ignore_tls_errors"] = true
	}
	switch k.AuthMethod {
	case "basic", "":
		if k.BasicUser != "" || k.BasicPass != "" {
			cfg["basic_auth"] = map[string]any{"username": k.BasicUser, "password": k.BasicPass}
		}
	default:
		c.note(KindMonitor, k.Name, "Statusly signs in with basic auth only; set the "+k.AuthMethod+" sign-in up again another way.")
	}
	switch k.Type {
	case "keyword":
		cfg["keyword"] = map[string]any{"value": k.Keyword, "absent": k.InvertKeyword}
	case "json-query":
		op := map[string]string{"": "equals", "==": "equals", "contains": "contains"}[strings.TrimSpace(k.JSONOperator)]
		path := strings.TrimSpace(k.JSONPath)
		if op != "" && simplePath.MatchString(path) {
			cfg["json"] = map[string]any{"path": path, "op": op, "value": k.Expected}
		} else {
			c.note(KindMonitor, k.Name, "The JSON query "+path+" can't be carried over, so only the status code is checked. Add a JSON check in Statusly.")
		}
	}
	return cfg
}

func hasHeader(headers map[string]string, name string) bool {
	for k := range headers {
		if strings.EqualFold(k, name) {
			return true
		}
	}
	return false
}

// dnsTypes are the record types Statusly asks for.
var dnsTypes = []string{"A", "AAAA", "CNAME", "MX", "TXT", "NS", "SRV"}

func (c *converter) dnsConfig(k Monitor) (map[string]any, bool) {
	typ := strings.ToUpper(strings.TrimSpace(k.DNSType))
	if typ == "" {
		typ = "A"
	}
	if !slices.Contains(dnsTypes, typ) {
		c.skip(KindMonitor, k.Name, "Statusly doesn't ask for "+typ+" records.")
		return nil, false
	}
	cfg := map[string]any{"hostname": strings.TrimSpace(k.Hostname), "record_type": typ}
	// 2.x takes several servers, comma separated; Statusly asks one.
	server := strings.TrimSpace(strings.Split(k.DNSServer, ",")[0])
	if server != "" {
		if addr, err := netip.ParseAddr(server); err == nil {
			if k.Port > 0 && k.Port != 53 && k.Port < 65536 {
				cfg["resolver"] = netip.AddrPortFrom(addr, uint16(k.Port)).String()
			} else {
				cfg["resolver"] = addr.String()
			}
		} else {
			c.note(KindMonitor, k.Name, "Asks the system's resolver: "+server+" isn't an IP address.")
		}
	}
	return cfg, true
}

// ---- Status pages ----

func (c *converter) pages(list []Page) {
	used := map[string]bool{}
	for _, p := range list {
		slug := strings.ToLower(strings.TrimSpace(p.Slug))
		title := clip(p.Title, statuspage.MaxTitleLength)
		if title == "" {
			title = slug
		}
		if !statuspage.SlugAllowed(slug) || used[slug] {
			was := slug
			slug = freeSlug(slug, used)
			c.note(KindStatusPage, title, fmt.Sprintf("Its address is /%s: /%s is taken by Statusly.", slug, was))
		}
		used[slug] = true

		groups := []configdoc.Group{}
		for _, g := range p.Groups {
			group := configdoc.Group{Name: g.Name, Monitors: []configdoc.PageMonitor{}}
			for _, id := range g.Monitors {
				if ref, ok := c.monitorRef[id]; ok {
					group.Monitors = append(group.Monitors, configdoc.PageMonitor{Monitor: ref})
				} else if name, known := c.monitorName[id]; known {
					c.note(KindStatusPage, title, "Shows "+name+" no more: it isn't imported.")
				}
			}
			groups = append(groups, group)
		}
		theme := p.Theme
		if theme != "light" && theme != "dark" {
			theme = "auto"
		}
		page := configdoc.StatusPage{
			Ref: slug, Title: title, Description: ptr(clip(p.Description, statuspage.MaxDescriptionLength)),
			Theme: ptr(theme), Published: ptr(p.Published), Noindex: ptr(!p.SearchIndex), Groups: &groups,
		}
		if p.FooterText != "" {
			// Kuma renders it as Markdown; Statusly shows it as text.
			page.FooterText = ptr(p.FooterText)
		}
		if strings.TrimSpace(p.CustomCSS) != "" {
			page.CustomCSS = ptr(p.CustomCSS)
			c.note(KindStatusPage, title, "The custom CSS is copied as it is. Its selectors are Uptime Kuma's: change them to the sl- classes of Statusly's pages.")
		}
		if p.Analytics {
			c.note(KindStatusPage, title, "The analytics tag isn't carried over.")
		}
		c.res.Doc.StatusPages = append(c.res.Doc.StatusPages, page)
	}
}

// freeSlug returns an address for a page whose slug Statusly refuses or
// another page of the file has.
func freeSlug(slug string, used map[string]bool) string {
	base := configdoc.Ref(slug, "status")
	if len(base) > statuspage.MaxSlugLength-8 {
		base = strings.TrimRight(base[:statuspage.MaxSlugLength-8], "-")
	}
	for i := 0; ; i++ {
		s := base + "-page"
		if i > 0 {
			s += "-" + strconv.Itoa(i+1)
		}
		if statuspage.SlugAllowed(s) && !used[s] {
			return s
		}
	}
}

// ---- Maintenance windows ----

// dateLayouts are the ways Kuma writes a start or end date.
var dateLayouts = []string{"2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02T15:04:05Z07:00", "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02"}

func parseDate(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, l := range dateLayouts {
		if t, err := time.Parse(l, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// clock reads HH:MM, or HH:MM:SS, as minutes after midnight.
func clock(s string) (int, bool) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) < 2 {
		return 0, false
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

const wallClock = "2006-01-02T15:04"

func (c *converter) windows(list []Maintenance) {
	type pending struct {
		k Maintenance
		w configdoc.MaintenanceWindow
	}
	var keep []pending
	for _, k := range list {
		if k.Title == "" {
			k.Title = "Maintenance " + strconv.FormatInt(k.ID, 10)
		}
		for _, w := range c.window(k) {
			keep = append(keep, pending{k: k, w: w})
		}
	}
	names := make([]string, len(keep))
	for i, p := range keep {
		names[i] = p.w.Title
	}
	for i, ref := range configdoc.Refs(names, configdoc.WindowFallback) {
		p := keep[i]
		p.w.Ref = ref
		c.res.Doc.MaintenanceWindows = append(c.res.Doc.MaintenanceWindows, p.w)
	}
}

// window maps a Kuma window to Statusly's; a window on several days of the
// month becomes one per day.
func (c *converter) window(k Maintenance) []configdoc.MaintenanceWindow {
	title := clip(k.Title, 100)
	w := configdoc.MaintenanceWindow{
		Title: title, Description: ptr(clip(k.Description, 1000)), Enabled: ptr(k.Active), Master: ptr(false),
	}
	monitors := []string{}
	for _, id := range k.Monitors {
		if ref, ok := c.monitorRef[id]; ok {
			monitors = append(monitors, ref)
		}
	}
	w.Monitors = &monitors
	if len(monitors) == 0 {
		c.note(KindMaintenance, title, "Covers no monitors: none of its monitors are imported.")
	}
	switch tz := strings.TrimSpace(k.TimeZone); tz {
	case "", "SAME_AS_SERVER":
	default:
		if _, err := time.LoadLocation(tz); err == nil {
			w.TimeZone = ptr(tz)
		} else {
			c.note(KindMaintenance, title, "Uses Statusly's time zone: "+tz+" isn't one Statusly knows.")
		}
	}

	start, hasStart := parseDate(k.StartDate)
	if !hasStart {
		start = c.opts.Today
	}
	startMin, hasClock := clock(k.StartTime)
	duration := k.Duration / 60
	if duration <= 0 {
		if endMin, ok := clock(k.EndTime); ok && hasClock {
			duration = int64((endMin - startMin + 24*60) % (24 * 60))
		}
	}
	at := func(minutes int) string {
		d := time.Date(start.Year(), start.Month(), start.Day(), 0, minutes, 0, 0, time.UTC)
		return d.Format(wallClock)
	}

	switch k.Strategy {
	case "single":
		end, ok := parseDate(k.EndDate)
		if !hasStart || !ok || !end.After(start) {
			c.skip(KindMaintenance, title, "Its start or end date is missing.")
			return nil
		}
		w.Recurrence = ptr("once")
		w.StartsAt = start.Format(wallClock)
		w.DurationMinutes = ptr(int(end.Sub(start).Minutes()))
		return []configdoc.MaintenanceWindow{w}
	case "recurring-interval":
		if k.IntervalDay > 1 {
			c.skip(KindMaintenance, title, fmt.Sprintf("Statusly has no window every %d days; add it as a weekly or monthly one.", k.IntervalDay))
			return nil
		}
		w.Recurrence = ptr("daily")
	case "recurring-weekday":
		if len(k.Weekdays) == 0 {
			c.skip(KindMaintenance, title, "It runs on no weekdays.")
			return nil
		}
		w.Recurrence = ptr("weekly")
		w.Weekdays = ptr(slices.Clone(k.Weekdays))
	case "recurring-day-of-month":
		if len(k.DaysOfMonth) == 0 {
			c.skip(KindMaintenance, title, "It runs on no days of the month, or only on the last days, which Statusly can't.")
			return nil
		}
	case "manual":
		c.skip(KindMaintenance, title, "Statusly has no windows switched on by hand; plan one when it's needed.")
		return nil
	case "cron":
		c.skip(KindMaintenance, title, "Statusly has no cron windows; add it as a daily, weekly or monthly one.")
		return nil
	default:
		c.skip(KindMaintenance, title, "Statusly doesn't know its schedule ("+k.Strategy+").")
		return nil
	}
	if !hasClock || duration <= 0 {
		c.skip(KindMaintenance, title, "Its time of day or length is missing.")
		return nil
	}
	w.StartsAt = at(startMin)
	w.DurationMinutes = ptr(int(duration))
	if k.Strategy != "recurring-day-of-month" {
		return []configdoc.MaintenanceWindow{w}
	}
	var out []configdoc.MaintenanceWindow
	for _, day := range k.DaysOfMonth {
		if day < 1 || day > 31 {
			continue
		}
		d := w
		d.Recurrence = ptr("monthly")
		d.DayOfMonth = ptr(day)
		if len(k.DaysOfMonth) > 1 {
			d.Title = clip(fmt.Sprintf("%s (day %d)", k.Title, day), 100)
		}
		out = append(out, d)
	}
	return out
}
