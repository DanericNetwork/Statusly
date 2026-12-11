package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// ErrAdminExists means an admin account already exists, so the setup
// wizard can't make the first one any more.
var ErrAdminExists = errors.New("auth: an admin account already exists")

// FieldsError holds a message per form field for input that can't be used.
type FieldsError map[string]string

func (e FieldsError) Error() string { return fmt.Sprintf("auth: %d fields are not valid", len(e)) }

// HasAdmin reports whether any admin account exists.
func (a *Auth) HasAdmin(ctx context.Context) (bool, error) {
	ok, err := a.q.AdminExists(ctx)
	if err != nil {
		return false, fmt.Errorf("check for an admin: %w", err)
	}
	return ok, nil
}

// FirstAdmin returns the oldest admin account that is not disabled; ok is
// false when there is none.
func (a *Auth) FirstAdmin(ctx context.Context) (u User, ok bool, err error) {
	row, err := a.q.GetFirstAdmin(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, false, nil
	}
	if err != nil {
		return User{}, false, fmt.Errorf("read the first admin: %w", err)
	}
	return userFrom(row), true, nil
}

// SessionUser returns the user the request is signed in as, for routes
// that work signed in or not; ok is false when it isn't.
func (a *Auth) SessionUser(r *http.Request) (u User, ok bool, err error) {
	s, err := a.currentSession(r)
	if errors.Is(err, errNoSession) {
		return User{}, false, nil
	}
	if err != nil {
		return User{}, false, err
	}
	return s.user, true, nil
}

// CreateFirstAdmin makes the first admin account for the setup wizard and
// signs the browser in with it, as sign-up does. It returns the user and a
// fresh CSRF token. Errors: FieldsError for an unusable email or password,
// ErrAdminExists once any admin exists.
func (a *Auth) CreateFirstAdmin(w http.ResponseWriter, r *http.Request, email, password string) (User, string, error) {
	email, emailErr := normalizeEmail(email)
	fields := FieldsError{}
	if emailErr != "" {
		fields["email"] = emailErr
	}
	if msg := checkPassword(password); msg != "" {
		fields["password"] = msg
	}
	if len(fields) > 0 {
		return User{}, "", fields
	}
	// Answer 409 before spending an argon2 run when the step is done.
	if exists, err := a.HasAdmin(r.Context()); err != nil {
		return User{}, "", err
	} else if exists {
		return User{}, "", ErrAdminExists
	}
	hash, err := a.hash(r.Context(), password)
	if err != nil {
		return User{}, "", err
	}

	var user store.User
	var token string
	err = a.inTx(r.Context(), func(q *store.Queries) error {
		if err := q.LockFirstAdmin(r.Context()); err != nil {
			return fmt.Errorf("lock: %w", err)
		}
		exists, err := q.AdminExists(r.Context())
		if err != nil {
			return fmt.Errorf("check for an admin: %w", err)
		}
		if exists {
			return ErrAdminExists
		}
		user, err = q.CreateUser(r.Context(), store.CreateUserParams{Email: email, PasswordHash: hash, Role: RoleAdmin})
		if err != nil {
			return err
		}
		token, err = a.createSession(r.Context(), q, r, user.ID)
		return err
	})
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23505" {
		return User{}, "", FieldsError{"email": "An account with this email already exists."}
	}
	if err != nil {
		return User{}, "", err
	}
	a.setSessionCookie(w, token)
	return userFrom(user), a.newCSRF(w), nil
}
