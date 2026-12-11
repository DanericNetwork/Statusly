package statuspage

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"image/png"
	"io"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// MaxImageSize bounds an uploaded logo or favicon: 512 KB.
const MaxImageSize = 512 << 10

// imageKind is which of a page's images: its logo or its favicon. Both are
// stored, checked and served the same way.
type imageKind string

const (
	kindLogo    imageKind = "logo"
	kindFavicon imageKind = "favicon"
)

// Image is what the API says about a page's logo or favicon. URL serves it
// to signed-in users; its ?v= changes with every upload, so a browser never
// shows an old one.
type Image struct {
	URL         string    `json:"url"`
	ContentType string    `json:"content_type"`
	Size        int       `json:"size"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func imageFrom(row store.ListStatusPageImageInfoRow) Image {
	return Image{
		URL:         fmt.Sprintf("/api/status-pages/%d/%s?v=%d", row.StatusPageID, row.Kind, row.UpdatedAt.UnixMilli()),
		ContentType: row.ContentType,
		Size:        int(row.Size),
		UpdatedAt:   row.UpdatedAt,
	}
}

// errNoImage means the page has no image of the kind asked for.
var errNoImage = errors.New("statuspage: no image")

// The image types a page accepts.
const (
	typePNG  = "image/png"
	typeSVG  = "image/svg+xml"
	typeWebP = "image/webp"
)

// imageType tells what an uploaded file is from its content, never from
// the Content-Type it was sent with: PNG, SVG or WebP. It returns "" and
// what is wrong when the file is none of them, or an SVG that could run
// code.
func imageType(data []byte) (contentType, problem string) {
	switch {
	case len(data) == 0:
		return "", "Choose an image."
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		if _, err := png.DecodeConfig(bytes.NewReader(data)); err != nil {
			return "", "This PNG image is damaged."
		}
		return typePNG, ""
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return typeWebP, ""
	}
	switch err := checkSVG(data); {
	case err == nil:
		return typeSVG, ""
	case errors.Is(err, errActiveSVG):
		return "", "This SVG image contains scripts or links to run them, which aren't allowed."
	default:
		return "", "Use a PNG, SVG or WebP image."
	}
}

// errActiveSVG is an SVG with scripts, event handlers or javascript: links.
var errActiveSVG = errors.New("statuspage: svg can run code")

// checkSVG checks that data is a well-formed XML document with an <svg>
// root, and refuses one that could run code when opened on its own:
// <script>, <foreignObject>, on* event attributes and javascript: links.
// The image route also serves SVGs with a sandboxing Content-Security-
// Policy; this keeps such files from being stored at all.
func checkSVG(data []byte) error {
	dec := xml.NewDecoder(bytes.NewReader(data))
	root := false
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			if !root {
				return errors.New("statuspage: no svg element")
			}
			return nil
		}
		if err != nil {
			return err
		}
		el, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if !root {
			if el.Name.Local != "svg" {
				return errors.New("statuspage: root is not svg")
			}
			root = true
		}
		switch strings.ToLower(el.Name.Local) {
		case "script", "foreignobject":
			return errActiveSVG
		}
		for _, attr := range el.Attr {
			name := strings.ToLower(attr.Name.Local)
			value := strings.ToLower(strings.Join(strings.Fields(attr.Value), ""))
			if strings.HasPrefix(name, "on") || (name == "href" && strings.HasPrefix(value, "javascript:")) {
				return errActiveSVG
			}
		}
	}
}

// setImage stores a page's logo or favicon, replacing the one it had.
// contentType comes from imageType.
func (s *Service) setImage(ctx context.Context, id int64, kind imageKind, contentType string, data []byte) (store.StatusPage, error) {
	var row store.StatusPage
	err := s.inTx(ctx, func(q *store.Queries) error {
		if _, err := lock(ctx, q, id); err != nil {
			return err
		}
		now := s.now()
		err := q.SetStatusPageImage(ctx, store.SetStatusPageImageParams{
			StatusPageID: id, Kind: string(kind), ContentType: contentType, Data: data, Now: now,
		})
		if err != nil {
			return err
		}
		row, err = q.TouchStatusPage(ctx, store.TouchStatusPageParams{ID: id, Now: now})
		return err
	})
	return row, err
}

// removeImage deletes a page's logo or favicon. A page without one stays
// as it is.
func (s *Service) removeImage(ctx context.Context, id int64, kind imageKind) (store.StatusPage, error) {
	var row store.StatusPage
	err := s.inTx(ctx, func(q *store.Queries) error {
		var err error
		if row, err = lock(ctx, q, id); err != nil {
			return err
		}
		n, err := q.DeleteStatusPageImage(ctx, store.DeleteStatusPageImageParams{StatusPageID: id, Kind: string(kind)})
		if err != nil || n == 0 {
			return err
		}
		row, err = q.TouchStatusPage(ctx, store.TouchStatusPageParams{ID: id, Now: s.now()})
		return err
	})
	return row, err
}

// image reads a page's logo or favicon. A page that doesn't exist is
// errNotFound, one without that image errNoImage.
func (s *Service) image(ctx context.Context, id int64, kind imageKind) (store.GetStatusPageImageRow, error) {
	img, err := s.q.GetStatusPageImage(ctx, store.GetStatusPageImageParams{StatusPageID: id, Kind: string(kind)})
	if !errors.Is(err, pgx.ErrNoRows) {
		return img, err
	}
	if _, err := s.q.GetStatusPage(ctx, id); errors.Is(err, pgx.ErrNoRows) {
		return img, errNotFound
	} else if err != nil {
		return img, err
	}
	return img, errNoImage
}
