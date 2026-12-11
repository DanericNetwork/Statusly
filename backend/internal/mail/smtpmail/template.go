package smtpmail

import (
	"bytes"
	"embed"
	"fmt"
	htmltemplate "html/template"
	"io/fs"
	"strings"
	texttemplate "text/template"
)

// templateFS holds the mail templates. Each mail is one file per language,
// <name>.<lang>.tmpl, that defines "subject", "text" and "html" (the HTML
// body only). layout.<lang>.tmpl defines each language's "footer", and
// layout.tmpl the HTML page around every mail.
//
//go:embed templates/*.tmpl
var templateFS embed.FS

// fallbackLanguage is used when a mail has no file in the site's language.
const fallbackLanguage = "en"

// site is what every template sees as .Site.
type site struct {
	Name string
	URL  string
}

// templateData is the dot of every template: .Site, and the mail's own
// values as .Data.
type templateData struct {
	Site site
	Data any
}

type template struct {
	text *texttemplate.Template
	html *htmltemplate.Template
}

// templates are parsed once, by "<name>.<lang>". A template that doesn't
// parse panics at start, which every test run catches.
var templates = parseTemplates()

func parseTemplates() map[string]template {
	files, err := fs.Glob(templateFS, "templates/*.tmpl")
	if err != nil {
		panic(err)
	}
	out := map[string]template{}
	for _, file := range files {
		base := strings.TrimSuffix(strings.TrimPrefix(file, "templates/"), ".tmpl")
		name, lang, ok := strings.Cut(base, ".")
		if !ok || name == "layout" {
			continue
		}
		set := []string{"templates/layout.tmpl", "templates/layout." + lang + ".tmpl", file}
		out[base] = template{
			text: texttemplate.Must(texttemplate.New(base).ParseFS(templateFS, set...)),
			html: htmltemplate.Must(htmltemplate.New(base).ParseFS(templateFS, set...)),
		}
	}
	return out
}

// render renders the mail name in lang, or in English when it has no file
// in lang. The text part ends with the footer; the HTML part is the body
// inside the layout.
func render(name, lang string, s site, data any) (Content, error) {
	t, ok := templates[name+"."+lang]
	if !ok {
		if t, ok = templates[name+"."+fallbackLanguage]; !ok {
			return Content{}, fmt.Errorf("mail: no template %q", name)
		}
	}
	dot := templateData{Site: s, Data: data}
	var subject, text, footer, html bytes.Buffer
	for _, step := range []struct {
		buf  *bytes.Buffer
		name string
	}{{&subject, "subject"}, {&text, "text"}, {&footer, "footer"}} {
		if err := t.text.ExecuteTemplate(step.buf, step.name, dot); err != nil {
			return Content{}, fmt.Errorf("mail: render %s %s: %w", name, step.name, err)
		}
	}
	if err := t.html.ExecuteTemplate(&html, "layout", dot); err != nil {
		return Content{}, fmt.Errorf("mail: render %s html: %w", name, err)
	}
	if s.URL != "" {
		footer.WriteString("\n" + s.URL)
	}
	return Content{
		Subject: oneLine(subject.String()),
		Text:    strings.TrimSpace(text.String()) + "\n\n-- \n" + strings.TrimSpace(footer.String()) + "\n",
		HTML:    html.String(),
	}, nil
}
