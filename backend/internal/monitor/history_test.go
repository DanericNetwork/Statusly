package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/check"
)

// resultsPage is the answer of GET /api/monitors/{id}/results.
type resultsPage struct {
	Results []Result `json:"results"`
	Next    *string  `json:"next"`
}

// outagesPage is the answer of GET /api/monitors/{id}/outages.
type outagesPage struct {
	Outages []Outage `json:"outages"`
	Next    *string  `json:"next"`
}

func decodeAs[T any](t *testing.T, a answer) T {
	t.Helper()
	raw, _ := json.Marshal(a.body)
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return v
}

// The results come newest first, a page at a time; results checked at the
// same moment come in id order, none twice and none skipped.
func TestResultsPages(t *testing.T) {
	e := newEnv(t) // 12:00
	e.signIn()
	m := e.monitorWith("paged", nil)
	other := e.monitorWith("other", nil)
	at := func(minutes int) time.Time { return e.now.Add(time.Duration(minutes) * time.Minute) }
	e.seed(m.ID, at(-5), "up", 10)
	e.seed(m.ID, at(-4), "down", -1)
	e.seed(m.ID, at(-3), "up", 30) // these two at the same moment
	e.seed(m.ID, at(-3), "up", 31)
	e.seed(m.ID, at(-1), "up", 50)
	e.seed(other.ID, at(-2), "up", 99)

	var latencies []any
	next := ""
	for pages := 0; ; pages++ {
		url := path(m, "/results?limit=2")
		if next != "" {
			url += "&before=" + next
		}
		got := e.do(http.MethodGet, url, nil)
		want(t, got, http.StatusOK)
		p := decodeAs[resultsPage](t, got)
		for _, r := range p.Results {
			if r.LatencyMs == nil {
				latencies = append(latencies, nil)
			} else {
				latencies = append(latencies, *r.LatencyMs)
			}
		}
		if p.Next == nil {
			if pages != 2 || len(p.Results) != 1 {
				t.Errorf("page %d has %d results and no next; want the third with one", pages+1, len(p.Results))
			}
			break
		}
		if pages == 3 {
			t.Fatal("more than 3 pages")
		}
		next = *p.Next
	}
	if got, want := jsonOf(latencies), "[50,31,30,null,10]"; got != want {
		t.Errorf("latencies %s, want %s", got, want)
	}

	// The default page holds all of them, with every field.
	p := decodeAs[resultsPage](t, e.do(http.MethodGet, path(m, "/results"), nil))
	if len(p.Results) != 5 || p.Next != nil {
		t.Fatalf("default page %+v", p)
	}
	if r := p.Results[3]; !r.CheckedAt.Equal(at(-4)) || r.Status != "down" || r.LatencyMs != nil || r.Source != LocationMaster || r.ID == 0 {
		t.Errorf("result %+v", r)
	}
}

// An outage runs from the event that took the monitor down to the next
// event, whatever it changed to; one still going has no end.
func TestOutages(t *testing.T) {
	e := newEnv(t) // 12:00
	e.signIn()
	m := e.monitorWith("outages", nil)
	down := func(msg string) func(context.Context, string) check.Result {
		return func(context.Context, string) check.Result { return check.Result{Status: check.Down, Message: msg} }
	}
	up := func(context.Context, string) check.Result {
		return check.Result{Status: check.Up, Message: "status 200"}
	}
	start := e.now
	at := func(minutes int) time.Time { return start.Add(time.Duration(minutes) * time.Minute) }
	steps := []struct {
		answer func(context.Context, string) check.Result
		action string // a route to call instead of checking
	}{
		{answer: up},                   // 0: pending > up
		{answer: down("status 503")},   // 1: up > down
		{answer: down("status 503")},   // 2
		{answer: up},                   // 3: down > up
		{answer: down("timed out")},    // 4: up > down
		{action: "/pause"},             // 5: down > paused
		{action: "/resume"},            // 6: paused > pending
		{answer: down("DNS: no host")}, // 7: pending > down
		{answer: down("DNS: no host")}, // 8
	}
	for i, st := range steps {
		e.now = at(i)
		if st.action != "" {
			want(t, e.do(http.MethodPost, path(m, st.action), nil), http.StatusOK)
			continue
		}
		e.checker.answer = st.answer
		e.drain()
	}
	e.now = at(9)

	type outage struct {
		start, end int // minutes after start; end -1 while it lasts
		message    string
	}
	wantAll := []outage{{7, -1, "DNS: no host"}, {4, 5, "timed out"}, {1, 3, "status 503"}}
	var all []outage
	next := ""
	for range 3 {
		url := path(m, "/outages?limit=2")
		if next != "" {
			url += "&before=" + next
		}
		got := e.do(http.MethodGet, url, nil)
		want(t, got, http.StatusOK)
		p := decodeAs[outagesPage](t, got)
		for _, o := range p.Outages {
			end := -1
			if o.EndedAt != nil {
				end = int(o.EndedAt.Sub(start) / time.Minute)
			}
			all = append(all, outage{int(o.StartedAt.Sub(start) / time.Minute), end, o.Message})
			if o.ID == 0 {
				t.Errorf("outage without an id: %+v", o)
			}
		}
		if p.Next == nil {
			break
		}
		next = *p.Next
	}
	if fmt.Sprint(all) != fmt.Sprint(wantAll) {
		t.Errorf("outages %+v, want %+v", all, wantAll)
	}
}

func TestHistoryRequests(t *testing.T) {
	e := newEnv(t)
	want(t, e.do(http.MethodGet, "/api/monitors/1/results", nil), http.StatusUnauthorized)
	e.signIn()
	m := e.monitorWith("requests", nil)

	for _, route := range []string{"/results", "/outages"} {
		p := decodeAs[outagesPage](t, e.do(http.MethodGet, path(m, route), nil))
		if p.Next != nil {
			t.Errorf("%s: next %q without rows", route, *p.Next)
		}
		for query, field := range map[string]string{
			"?limit=0":       "limit",
			"?limit=101":     "limit",
			"?limit=ten":     "limit",
			"?before=abc":    "before",
			"?before=12":     "before",
			"?before=12-abc": "before",
		} {
			got := e.do(http.MethodGet, path(m, route+query), nil)
			want(t, got, http.StatusBadRequest)
			if fields, _ := got.body["fields"].(map[string]any); fields[field] == nil {
				t.Errorf("%s%s: %v, want fields.%s", route, query, got.body, field)
			}
		}
		want(t, e.do(http.MethodGet, "/api/monitors/999"+route, nil), http.StatusNotFound)
		want(t, e.do(http.MethodGet, "/api/monitors/x"+route, nil), http.StatusNotFound)
	}
}

func jsonOf(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}
