package kuma

import (
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/DanericNetwork/statusly/backend/internal/configdoc"
)

// objectPath is a JSON path into an object of the converted file, with the
// rest of the path after it.
var objectPath = regexp.MustCompile(`^\$\.(monitors|channels|status_pages|maintenance_windows)\[(\d+)\](.*)$`)

// object is an object of the converted file, by its kind and index.
type object struct {
	kind  string
	index int
}

var kindOfList = map[string]string{
	"monitors": KindMonitor, "channels": KindChannel, "status_pages": KindStatusPage, "maintenance_windows": KindMaintenance,
}

var kindTitle = map[string]string{
	KindMonitor: "Monitor", KindChannel: "Channel", KindStatusPage: "Status page", KindMaintenance: "Maintenance window",
}

// at finds the object a JSON path of doc is in, and the rest of the path.
func at(doc configdoc.Document, path string) (object, string, bool) {
	m := objectPath.FindStringSubmatch(path)
	if m == nil {
		return object{}, "", false
	}
	i, err := strconv.Atoi(m[2])
	if err != nil {
		return object{}, "", false
	}
	o := object{kind: kindOfList[m[1]], index: i}
	if i >= count(doc, o.kind) {
		return object{}, "", false
	}
	return o, strings.TrimPrefix(m[3], "."), true
}

func count(doc configdoc.Document, kind string) int {
	switch kind {
	case KindMonitor:
		return len(doc.Monitors)
	case KindChannel:
		return len(doc.Channels)
	case KindStatusPage:
		return len(doc.StatusPages)
	default:
		return len(doc.MaintenanceWindows)
	}
}

func name(doc configdoc.Document, o object) string {
	switch o.kind {
	case KindMonitor:
		return doc.Monitors[o.index].Name
	case KindChannel:
		return doc.Channels[o.index].Name
	case KindStatusPage:
		return doc.StatusPages[o.index].Title
	default:
		return doc.MaintenanceWindows[o.index].Title
	}
}

// label names the object a JSON path of doc is in, with the rest of the
// path after it: "$.monitors[2].config.url" is `Monitor “API” · config.url`.
// A path in no object is left as it is.
func label(doc configdoc.Document, path string) string {
	o, rest, ok := at(doc, path)
	if !ok {
		return path
	}
	l := kindTitle[o.kind] + " “" + name(doc, o) + "”"
	if rest != "" {
		l += " · " + rest
	}
	return l
}

// refused finds the objects that problems are in, with the first problem
// of each as the reason. It answers false when a problem is in no object,
// which leaving objects out can't solve.
func refused(doc configdoc.Document, fields map[string]string) (map[object]string, bool) {
	paths := make([]string, 0, len(fields))
	for p := range fields {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	out := map[object]string{}
	for _, p := range paths {
		o, rest, ok := at(doc, p)
		if !ok {
			return nil, false
		}
		if _, seen := out[o]; !seen {
			reason := fields[p]
			if rest != "" {
				reason = rest + ": " + reason
			}
			out[o] = reason
		}
	}
	return out, len(out) > 0
}

// leaveOut takes the refused objects out of res, lists them as skipped, and
// drops the references to them, so nothing points at what isn't imported.
func (res *Result) leaveOut(objects map[object]string) {
	drop := map[string]map[int]bool{}
	gone := map[string]map[string]bool{KindMonitor: {}, KindChannel: {}}
	keys := make([]object, 0, len(objects))
	for o := range objects {
		keys = append(keys, o)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].kind != keys[j].kind {
			return keys[i].kind < keys[j].kind
		}
		return keys[i].index < keys[j].index
	})
	for _, o := range keys {
		res.Skipped = append(res.Skipped, Skipped{
			Kind: o.kind, Name: name(res.Doc, o), Reason: "Statusly refuses it: " + objects[o],
		})
		if drop[o.kind] == nil {
			drop[o.kind] = map[int]bool{}
		}
		drop[o.kind][o.index] = true
		switch o.kind {
		case KindMonitor:
			gone[KindMonitor][res.Doc.Monitors[o.index].Ref] = true
		case KindChannel:
			gone[KindChannel][res.Doc.Channels[o.index].Ref] = true
		}
	}

	res.Doc.Monitors = without(res.Doc.Monitors, drop[KindMonitor])
	res.Doc.Channels = without(res.Doc.Channels, drop[KindChannel])
	res.Doc.StatusPages = without(res.Doc.StatusPages, drop[KindStatusPage])
	res.Doc.MaintenanceWindows = without(res.Doc.MaintenanceWindows, drop[KindMaintenance])

	monitorGone := func(ref string) bool { return gone[KindMonitor][ref] }
	for i, m := range res.Doc.Monitors {
		if m.Channels != nil {
			kept := slices.DeleteFunc(slices.Clone(*m.Channels), func(ref string) bool { return gone[KindChannel][ref] })
			res.Doc.Monitors[i].Channels = &kept
		}
	}
	for _, p := range res.Doc.StatusPages {
		if p.Groups == nil {
			continue
		}
		for g := range *p.Groups {
			group := &(*p.Groups)[g]
			group.Monitors = slices.DeleteFunc(group.Monitors, func(pm configdoc.PageMonitor) bool { return monitorGone(pm.Monitor) })
		}
	}
	for i, w := range res.Doc.MaintenanceWindows {
		if w.Monitors != nil {
			kept := slices.DeleteFunc(slices.Clone(*w.Monitors), monitorGone)
			res.Doc.MaintenanceWindows[i].Monitors = &kept
		}
	}
	res.Push = slices.DeleteFunc(res.Push, monitorGone)
}

func without[T any](list []T, drop map[int]bool) []T {
	out := make([]T, 0, len(list))
	for i, v := range list {
		if !drop[i] {
			out = append(out, v)
		}
	}
	return out
}
