package configdoc

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
)

// MaxSize bounds a config file.
const MaxSize = 8 << 20

// Parse reads a config file. What is wrong with it, as far as it can be
// told without the instance, is an *InvalidError keyed by JSON path:
// something that isn't JSON or isn't the format, a field that isn't part
// of it or has the wrong type, and refs that are missing, repeated or
// don't come from the name.
func Parse(raw []byte) (Document, error) {
	var top struct {
		// Schema lets an editor find the JSON Schema; it is ignored.
		Schema             json.RawMessage   `json:"$schema"`
		Format             json.RawMessage   `json:"format"`
		Monitors           []json.RawMessage `json:"monitors"`
		StatusPages        []json.RawMessage `json:"status_pages"`
		Channels           []json.RawMessage `json:"channels"`
		MaintenanceWindows []json.RawMessage `json:"maintenance_windows"`
	}
	fields := map[string]string{}
	if err := strict(raw, &top); err != nil {
		path, msg := problem("$", err)
		return Document{}, &InvalidError{Fields: map[string]string{path: msg}}
	}

	doc := Document{}
	if err := json.Unmarshal(top.Format, &doc.Format); err != nil || doc.Format != Format {
		fields["$.format"] = fmt.Sprintf("Set the format to %q.", Format)
	}
	doc.Monitors = decodeEach[Monitor](top.Monitors, "$.monitors", fields)
	doc.StatusPages = decodeEach[StatusPage](top.StatusPages, "$.status_pages", fields)
	doc.Channels = decodeEach[Channel](top.Channels, "$.channels", fields)
	doc.MaintenanceWindows = decodeEach[MaintenanceWindow](top.MaintenanceWindows, "$.maintenance_windows", fields)

	checkRefs(fields, "$.monitors", "monitor", monitorFallback, len(doc.Monitors), func(i int) (string, string) {
		return doc.Monitors[i].Ref, doc.Monitors[i].Name
	})
	checkRefs(fields, "$.channels", "channel", channelFallback, len(doc.Channels), func(i int) (string, string) {
		return doc.Channels[i].Ref, doc.Channels[i].Name
	})
	checkRefs(fields, "$.maintenance_windows", "window", windowFallback, len(doc.MaintenanceWindows), func(i int) (string, string) {
		return doc.MaintenanceWindows[i].Ref, doc.MaintenanceWindows[i].Title
	})
	seen := map[string]bool{}
	for i, p := range doc.StatusPages {
		at := fmt.Sprintf("$.status_pages[%d].ref", i)
		slug := strings.ToLower(strings.TrimSpace(p.Ref))
		switch {
		case slug == "":
			fields[at] = "Give the page a ref: its address, such as \"status\"."
		case seen[slug]:
			fields[at] = "Another page in the file has this ref."
		}
		seen[slug] = true
	}

	if len(fields) > 0 {
		return Document{}, &InvalidError{Fields: fields}
	}
	return doc, nil
}

// strict decodes one JSON value into v, refusing fields v doesn't have
// and anything after the value.
func strict(raw []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return errTrailing
	}
	return nil
}

var errTrailing = errors.New("configdoc: data after the document")

// decodeEach decodes the objects of a list; a problem goes to fields.
func decodeEach[T any](raws []json.RawMessage, base string, fields map[string]string) []T {
	out := make([]T, 0, len(raws))
	for i, raw := range raws {
		at := fmt.Sprintf("%s[%d]", base, i)
		var v T
		if err := strict(raw, &v); err != nil {
			path, msg := problem(at, err)
			fields[path] = msg
		}
		out = append(out, v)
	}
	return out
}

// problem returns where a decoding error is, under at, and what it says.
func problem(at string, err error) (string, string) {
	var syntax *json.SyntaxError
	var typ *json.UnmarshalTypeError
	switch {
	case errors.As(err, &syntax):
		return at, fmt.Sprintf("This isn't valid JSON (at byte %d).", syntax.Offset)
	case errors.As(err, &typ):
		path := at
		if typ.Field != "" {
			path += "." + typ.Field
		}
		return path, "Write " + describe(typ.Type) + " here."
	case errors.Is(err, errTrailing):
		return at, "Write one JSON object, with nothing after it."
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return at, "The file ends too soon."
	}
	if name, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
		return at + "." + strings.Trim(name, `"`), "This field isn't part of the format."
	}
	return at, err.Error()
}

// describe names a Go type as the file sees it.
func describe(t reflect.Type) string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.String:
		return "text"
	case reflect.Bool:
		return "true or false"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return "a whole number"
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 {
			return "an object"
		}
		return "a list"
	case reflect.Struct, reflect.Map:
		return "an object"
	}
	return "a value of another type"
}

// checkRefs checks the refs of n objects under base: each has one, no two
// share it, and it comes from the name, so importing the file again finds
// the objects it made.
func checkRefs(fields map[string]string, base, what, fallback string, n int, of func(i int) (ref, name string)) {
	seen := map[string]bool{}
	for i := range n {
		ref, name := of(i)
		at := fmt.Sprintf("%s[%d].ref", base, i)
		switch {
		case ref == "":
			fields[at] = fmt.Sprintf("Give the %s a ref, such as %q.", what, Ref(name, fallback))
		case seen[ref]:
			fields[at] = fmt.Sprintf("Another %s in the file has this ref.", what)
		case strings.TrimSpace(name) != "" && !refFits(ref, name, fallback):
			fields[at] = fmt.Sprintf("Use a ref that comes from the name: %q, or %q and so on when names repeat.",
				Ref(name, fallback), Ref(name, fallback)+"-2")
		}
		seen[ref] = true
	}
}
