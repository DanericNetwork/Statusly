package statuspage

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/clientip"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Password protection. A page with password_protected shows a visitor only
// its password prompt (LockedPage) until they give one of its passwords,
// typed in or in a shared link (/status/<slug>?password=…, which the web app
// turns into an unlock). An unlock sets an access cookie for the page that
// names the password; it counts while that password is one of the page's,
// so deleting a password ends every visit it unlocked. Protection is its own
// setting: a protected page without passwords opens for nobody.
//
// The passwords are kept encrypted, not hashed, so the editor can show them
// again to copy a share link. They are shared access codes, not accounts.

// Password limits.
const (
	MaxPasswords           = 50
	MaxPasswordLabelLength = 100
	MinPasswordLength      = 6
	MaxPasswordLength      = 128
)

// PasswordContext binds a stored password to its column.
const PasswordContext = "status_page_password"

// accessContext binds an access cookie's value to its use.
const accessContext = "status_page_access"

// accessTTL is how long an unlock lasts.
const accessTTL = 30 * 24 * time.Hour

// AccessCookiePrefix starts the name of a page's access cookie, followed by
// the page's id; over https it gets the __Host- prefix too. The web app
// forwards these cookies, and only these, when it reads a page.
const AccessCookiePrefix = "statusly_status_"

// The unlock rate limit per client IP: a few tries, then one every 6
// seconds, so passwords can't be guessed quickly.
const (
	unlockEveryIP = 6 * time.Second
	unlockBurstIP = 10
)

// Password is a page's password as the editor shows it. LastUsedAt is when
// it last unlocked the page, null before that.
type Password struct {
	ID         int64      `json:"id"`
	Label      string     `json:"label"`
	Password   string     `json:"password"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

// LockedPage is what a protected page's password prompt shows: its name and
// looks, nothing about its monitors or incidents.
type LockedPage struct {
	Title       string  `json:"title"`
	Theme       string  `json:"theme"`
	AccentColor *string `json:"accent_color"`
	LogoURL     *string `json:"logo_url"`
	FaviconURL  *string `json:"favicon_url"`
}

// errTooManyPasswords means a page has MaxPasswords passwords already.
var errTooManyPasswords = errors.New("statuspage: too many passwords")

// checkNewPassword returns what is wrong with a new password per field, or
// nil. label is trimmed already; the password is taken as it is.
func checkNewPassword(label, password string) map[string]string {
	fields := map[string]string{}
	checkText(fields, "label", label, MaxPasswordLabelLength, "Enter a label.")
	switch n := utf8.RuneCountInString(password); {
	case password == "":
		fields["password"] = "Enter a password."
	case n < MinPasswordLength:
		fields["password"] = fmt.Sprintf("Use at least %d characters.", MinPasswordLength)
	case n > MaxPasswordLength:
		fields["password"] = fmt.Sprintf("Use at most %d characters.", MaxPasswordLength)
	case !utf8.ValidString(password):
		fields["password"] = "Use valid text."
	case strings.TrimFunc(password, unicode.IsSpace) != password:
		fields["password"] = "Don't start or end the password with a space."
	}
	if len(fields) == 0 {
		return nil
	}
	return fields
}

// sealPassword encrypts a password for its column.
func (s *Service) sealPassword(password string) (string, error) {
	sealed, err := s.box.Encrypt([]byte(password), PasswordContext)
	if err != nil {
		return "", fmt.Errorf("seal status page password: %w", err)
	}
	return sealed, nil
}

// openPassword decrypts a stored password.
func (s *Service) openPassword(row store.StatusPagePassword) (string, error) {
	plain, err := s.box.Decrypt(row.Password, PasswordContext)
	if err != nil {
		return "", fmt.Errorf("status page password %d: %w", row.ID, err)
	}
	return string(plain), nil
}

func (s *Service) passwordFrom(row store.StatusPagePassword) (Password, error) {
	plain, err := s.openPassword(row)
	if err != nil {
		return Password{}, err
	}
	return Password{ID: row.ID, Label: row.Label, Password: plain, CreatedAt: row.CreatedAt, LastUsedAt: row.LastUsedAt}, nil
}

// passwords reads a page's passwords, the oldest first. An unknown page is
// errNotFound.
func (s *Service) passwords(ctx context.Context, pageID int64) ([]Password, error) {
	if _, err := s.q.GetStatusPage(ctx, pageID); err != nil {
		return nil, notFound(err)
	}
	rows, err := s.q.ListStatusPagePasswords(ctx, pageID)
	if err != nil {
		return nil, fmt.Errorf("list status page passwords: %w", err)
	}
	out := make([]Password, len(rows))
	for i, row := range rows {
		if out[i], err = s.passwordFrom(row); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// createPassword adds a password to a page. A problem with the label or the
// password, such as one the page has already, is an *invalidError.
func (s *Service) createPassword(ctx context.Context, pageID int64, label, password string) (Password, error) {
	label = strings.TrimSpace(label)
	if fields := checkNewPassword(label, password); fields != nil {
		return Password{}, &invalidError{fields: fields}
	}
	sealed, err := s.sealPassword(password)
	if err != nil {
		return Password{}, err
	}
	var out Password
	err = s.inTx(ctx, func(q *store.Queries) error {
		// Locked, so two at once can't pass the limit or add the same
		// password together.
		if _, err := lock(ctx, q, pageID); err != nil {
			return err
		}
		rows, err := q.ListStatusPagePasswords(ctx, pageID)
		if err != nil {
			return err
		}
		if len(rows) >= MaxPasswords {
			return errTooManyPasswords
		}
		for _, row := range rows {
			plain, err := s.openPassword(row)
			if err != nil {
				return err
			}
			if plain == password {
				return &invalidError{fields: map[string]string{"password": "This page has this password already."}} //nolint:gosec // a message, not a credential
			}
		}
		row, err := q.CreateStatusPagePassword(ctx, store.CreateStatusPagePasswordParams{
			StatusPageID: pageID, Label: label, Password: sealed, Now: s.now(),
		})
		if err != nil {
			return err
		}
		out = Password{ID: row.ID, Label: row.Label, Password: password, CreatedAt: row.CreatedAt, LastUsedAt: row.LastUsedAt}
		return nil
	})
	return out, err
}

// deletePassword removes a page's password, which ends every visit it
// unlocked.
func (s *Service) deletePassword(ctx context.Context, pageID, passwordID int64) error {
	n, err := s.q.DeleteStatusPagePassword(ctx, store.DeleteStatusPagePasswordParams{ID: passwordID, StatusPageID: pageID})
	if err != nil {
		return err
	}
	if n == 0 {
		return errNotFound
	}
	return nil
}

func (s *Service) servePasswords(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	list, err := s.passwords(r.Context(), id)
	if s.writeFailure(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string][]Password{"passwords": list})
}

func (s *Service) serveCreatePassword(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in struct {
		Label    string `json:"label"`
		Password string `json:"password"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	pw, err := s.createPassword(r.Context(), id, in.Label, in.Password)
	if errors.Is(err, errTooManyPasswords) {
		writeError(w, http.StatusConflict, apiError{
			Error: fmt.Sprintf("A status page can have at most %d passwords. Delete one first.", MaxPasswords),
			Code:  "too_many_passwords",
		})
		return
	}
	if s.writeFailure(w, r, err) {
		return
	}
	writeJSON(w, http.StatusCreated, map[string]Password{"password": pw})
}

func (s *Service) serveDeletePassword(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	passwordID, err := strconv.ParseInt(r.PathValue("password"), 10, 64)
	if err != nil || passwordID <= 0 {
		writePasswordNotFound(w)
		return
	}
	err = s.deletePassword(r.Context(), id, passwordID)
	if errors.Is(err, errNotFound) {
		writePasswordNotFound(w)
		return
	}
	if s.writeFailure(w, r, err) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func writePasswordNotFound(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, apiError{Error: "This password doesn't exist."})
}

// access is what an access cookie holds, encrypted: the page, the password
// that unlocked it and when, in Unix seconds.
type access struct {
	Page     int64 `json:"p"`
	Password int64 `json:"k"`
	At       int64 `json:"t"`
}

// accessCookieName is the name of a page's access cookie.
func (s *Service) accessCookieName(pageID int64) string {
	name := AccessCookiePrefix + strconv.FormatInt(pageID, 10)
	if s.secure() {
		return "__Host-" + name
	}
	return name
}

// setAccessCookie gives the visitor access to a page through a password.
func (s *Service) setAccessCookie(w http.ResponseWriter, pageID, passwordID int64) error {
	raw, err := json.Marshal(access{Page: pageID, Password: passwordID, At: s.now().Unix()})
	if err != nil {
		return err
	}
	sealed, err := s.box.Encrypt(raw, accessContext)
	if err != nil {
		return fmt.Errorf("seal status page access: %w", err)
	}
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // Secure is on whenever the site runs on https; plain http (dev) can't use it
		Name:     s.accessCookieName(pageID),
		Value:    sealed,
		Path:     "/",
		MaxAge:   int(accessTTL / time.Second),
		Expires:  s.now().Add(accessTTL),
		HttpOnly: true,
		Secure:   s.secure(),
		SameSite: http.SameSiteLaxMode,
	})
	return nil
}

// hasAccess reports whether the request may read a page: always for a page
// without protection, else with an access cookie for the page that is no
// older than accessTTL and whose password is still one of the page's.
func (s *Service) hasAccess(r *http.Request, row store.StatusPage) (bool, error) {
	if !row.PasswordProtected {
		return true, nil
	}
	c, err := r.Cookie(s.accessCookieName(row.ID))
	if err != nil {
		return false, nil
	}
	plain, err := s.box.Decrypt(c.Value, accessContext)
	if err != nil {
		return false, nil
	}
	var a access
	if err := json.Unmarshal(plain, &a); err != nil || a.Page != row.ID {
		return false, nil
	}
	if age := s.now().Sub(time.Unix(a.At, 0)); age < -time.Minute || age > accessTTL {
		return false, nil
	}
	ok, err := s.q.StatusPagePasswordExists(r.Context(), store.StatusPagePasswordExistsParams{ID: a.Password, StatusPageID: row.ID})
	if err != nil {
		return false, fmt.Errorf("check status page access: %w", err)
	}
	return ok, nil
}

// unlocked reports whether the request may read the page row. When it may
// not, it answers 401 with what the password prompt shows and returns false.
func (s *Service) unlocked(w http.ResponseWriter, r *http.Request, row store.StatusPage) bool {
	ok, err := s.hasAccess(r, row)
	if err != nil {
		s.internalError(w, r, err)
		return false
	}
	if ok {
		return true
	}
	images, err := s.q.ListStatusPageImageInfo(r.Context(), &row.ID)
	if err != nil {
		s.internalError(w, r, fmt.Errorf("list status page images: %w", err))
		return false
	}
	locked := LockedPage{Title: row.Title, Theme: row.Theme, AccentColor: row.AccentColor}
	locked.LogoURL, locked.FaviconURL = publicImageURLs(row.Slug, images)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusUnauthorized, struct {
		apiError
		StatusPage LockedPage `json:"status_page"`
	}{apiError{Error: "This status page needs a password.", Code: "password_required"}, locked})
	return false
}

// dataCacheControl is the Cache-Control of a page's public data: a shared
// cache may keep an open page's, never a protected one's.
func dataCacheControl(row store.StatusPage) string {
	if row.PasswordProtected {
		return "private, no-store"
	}
	return publicCacheControl
}

// passwordDigest makes passwords of any length comparable in constant time.
func passwordDigest(password string) []byte {
	sum := sha256.Sum256([]byte(password))
	return sum[:]
}

// serveUnlock checks a password for a published page and, when it is one of
// the page's, sets the page's access cookie. A page without protection
// needs none. Attempts are limited per client IP.
func (s *Service) serveUnlock(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if ip, ok := clientip.From(r); ok {
		if allowed, wait := s.unlockByIP.Allow(ip.String()); !allowed {
			secs := int64((wait + time.Second - 1) / time.Second)
			w.Header().Set("Retry-After", strconv.FormatInt(max(secs, 1), 10))
			writeError(w, http.StatusTooManyRequests, apiError{
				Error: "Too many attempts. Wait a moment and try again.",
				Code:  "too_many_attempts",
			})
			return
		}
	}
	var in struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	row, ok := s.published(w, r)
	if !ok {
		return
	}
	if !row.PasswordProtected {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	rows, err := s.q.ListStatusPagePasswords(r.Context(), row.ID)
	if err != nil {
		s.internalError(w, r, fmt.Errorf("list status page passwords: %w", err))
		return
	}
	given := passwordDigest(in.Password)
	var match *store.StatusPagePassword
	for i := range rows {
		plain, err := s.openPassword(rows[i])
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		// Every password is compared, so the time taken doesn't tell
		// which one matched.
		if subtle.ConstantTimeCompare(given, passwordDigest(plain)) == 1 && match == nil {
			match = &rows[i]
		}
	}
	if match == nil || in.Password == "" {
		writeError(w, http.StatusUnprocessableEntity, apiError{
			Error:  "That password isn't right.",
			Code:   "wrong_password",
			Fields: map[string]string{"password": "That password isn't right."},
		})
		return
	}
	if err := s.q.TouchStatusPagePassword(r.Context(), store.TouchStatusPagePasswordParams{ID: match.ID, Now: s.now()}); err != nil {
		// The page still opens; only the password's last use is out of
		// date.
		s.log.WarnContext(r.Context(), "can't record a status page password's use", "password_id", match.ID, "error", err)
	}
	if err := s.setAccessCookie(w, row.ID, match.ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
