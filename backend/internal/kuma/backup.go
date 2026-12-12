package kuma

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// readBackup reads the JSON backup of Kuma 1.x: its version, notificationList
// and monitorList, written by Settings → Backup → Export. It holds no status
// pages or maintenance windows; a kuma.db does.
func readBackup(raw []byte) (Source, error) {
	var doc map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		return Source{}, fmt.Errorf("%w: %w", ErrNotKuma, err)
	}
	monitors, okM := doc["monitorList"].([]any)
	notifications, okN := doc["notificationList"].([]any)
	if !okM && !okN {
		// Kuma 2.x's data/db-config.json, picked by mistake: it names
		// where the data is.
		if typ := str(doc, "type"); strings.Contains(typ, "mariadb") {
			return Source{}, ErrMariaDB
		}
		return Source{}, ErrNotKuma
	}
	src := Source{Format: FormatBackup, Version: str(doc, "version")}
	for _, v := range notifications {
		row, ok := v.(map[string]any)
		if !ok {
			continue
		}
		src.Notifications = append(src.Notifications, notificationFrom(row, str(row, "config")))
	}
	for _, v := range monitors {
		row, ok := v.(map[string]any)
		if !ok {
			continue
		}
		m := monitorFrom(row)
		if list, ok := row["tags"].([]any); ok {
			for _, t := range list {
				if tag, ok := t.(map[string]any); ok {
					m.Tags = append(m.Tags, Tag{Name: str(tag, "name"), Value: str(tag, "value")})
				}
			}
		}
		if ids, ok := row["notificationIDList"].(map[string]any); ok {
			for id, on := range ids {
				n, err := strconv.ParseInt(id, 10, 64)
				if err == nil && truthy(on) {
					m.Notifications = append(m.Notifications, n)
				}
			}
			sort.Slice(m.Notifications, func(i, j int) bool { return m.Notifications[i] < m.Notifications[j] })
		}
		src.Monitors = append(src.Monitors, m)
	}
	sort.SliceStable(src.Monitors, func(i, j int) bool { return src.Monitors[i].ID < src.Monitors[j].ID })
	return src, nil
}

// monitorFrom reads a monitor from a backup's object or a kuma.db row: the
// backup writes most names in camelCase, the database in snake_case.
func monitorFrom(row map[string]any) Monitor {
	m := Monitor{
		ID:         num(row, "id"),
		Name:       strings.TrimSpace(str(row, "name")),
		Type:       str(row, "type"),
		Active:     truthy(row["active"]),
		Interval:   num(row, "interval"),
		Retries:    num(row, "maxretries"),
		Timeout:    float(row, "timeout"),
		UpsideDown: truthy(first(row, "upsideDown", "upside_down")),

		URL:          str(row, "url"),
		Method:       str(row, "method"),
		Headers:      str(row, "headers"),
		Body:         str(row, "body"),
		BodyEncoding: str(row, "httpBodyEncoding", "http_body_encoding"),
		AuthMethod:   str(row, "authMethod", "auth_method"),
		BasicUser:    str(row, "basic_auth_user"),
		BasicPass:    str(row, "basic_auth_pass"),
		IgnoreTLS:    truthy(first(row, "ignoreTls", "ignore_tls")),
		MaxRedirects: num(row, "maxredirects"),

		Keyword:       str(row, "keyword"),
		InvertKeyword: truthy(first(row, "invertKeyword", "invert_keyword")),
		JSONPath:      str(row, "jsonPath", "json_path"),
		JSONOperator:  str(row, "jsonPathOperator", "json_path_operator"),
		Expected:      str(row, "expectedValue", "expected_value"),

		Hostname:  str(row, "hostname"),
		Port:      num(row, "port"),
		DNSType:   str(row, "dns_resolve_type"),
		DNSServer: str(row, "dns_resolve_server"),

		DockerContainer: str(row, "docker_container"),
	}
	switch codes := first(row, "accepted_statuscodes", "accepted_statuscodes_json").(type) {
	case []any:
		for _, c := range codes {
			m.Accepted = append(m.Accepted, fmt.Sprint(c))
		}
	case string:
		_ = json.Unmarshal([]byte(codes), &m.Accepted)
	}
	return m
}

// notificationFrom reads a notification; config is its settings as JSON.
// A config that doesn't parse leaves the type empty, so the notification
// is skipped as unknown.
func notificationFrom(row map[string]any, config string) Notification {
	n := Notification{
		ID:        num(row, "id"),
		Name:      strings.TrimSpace(str(row, "name")),
		Active:    truthy(row["active"]),
		IsDefault: truthy(first(row, "isDefault", "is_default")),
		Config:    map[string]any{},
	}
	dec := json.NewDecoder(strings.NewReader(config))
	dec.UseNumber()
	if err := dec.Decode(&n.Config); err == nil {
		n.Type = str(n.Config, "type")
	}
	if n.Name == "" {
		n.Name = str(n.Config, "name")
	}
	return n
}

// first returns the first of keys that row has a value for.
func first(row map[string]any, keys ...string) any {
	for _, k := range keys {
		if v, ok := row[k]; ok && v != nil {
			return v
		}
	}
	return nil
}

// str returns the first of keys that row has as text; a number or a
// boolean reads as its text, as Kuma isn't strict about either.
func str(row map[string]any, keys ...string) string {
	switch v := first(row, keys...).(type) {
	case string:
		return v
	case []byte:
		return string(v)
	case json.Number:
		return v.String()
	case int64:
		return strconv.FormatInt(v, 10)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	case time.Time:
		// The driver reads a DATETIME column as a time in UTC; its clock
		// is the wall clock Kuma wrote.
		return v.Format("2006-01-02 15:04:05")
	}
	return ""
}

// float returns the first of keys as a number, or 0.
func float(row map[string]any, keys ...string) float64 {
	switch v := first(row, keys...).(type) {
	case json.Number:
		f, _ := v.Float64()
		return f
	case int64:
		return float64(v)
	case float64:
		return v
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(v), 64)
		return f
	case []byte:
		f, _ := strconv.ParseFloat(strings.TrimSpace(string(v)), 64)
		return f
	}
	return 0
}

// num returns the first of keys as a whole number, or 0.
func num(row map[string]any, keys ...string) int64 {
	f := float(row, keys...)
	if math.IsNaN(f) || f > math.MaxInt64 || f < math.MinInt64 {
		return 0
	}
	return int64(math.Round(f))
}

// truthy reads Kuma's booleans: true, 1 or "1" in the database.
func truthy(v any) bool {
	switch v := v.(type) {
	case bool:
		return v
	case int64:
		return v != 0
	case float64:
		return v != 0
	case json.Number:
		f, _ := v.Float64()
		return f != 0
	case string:
		return v == "1" || strings.EqualFold(v, "true")
	}
	return false
}
