package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// AdminRoutes returns the /api/admin/users routes, where admins create
// accounts and manage them. Sign-up is closed by default, so this is how
// most members get an account. Admins only, with CSRF on writes.
//
// Admins can't demote, disable or reset themselves, so one admin always
// remains.
func (a *Auth) AdminRoutes() map[string]http.Handler {
	admin := func(h func(http.ResponseWriter, *http.Request, User)) http.Handler {
		return a.RequireAdmin(func(w http.ResponseWriter, r *http.Request, u User) {
			a.RequireCSRF(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h(w, r, u) })).ServeHTTP(w, r)
		})
	}
	return map[string]http.Handler{
		"GET /api/admin/users":                admin(a.serveUsers),
		"POST /api/admin/users":               admin(a.serveCreateUser),
		"PATCH /api/admin/users/{id}":         admin(a.serveUpdateUser),
		"POST /api/admin/users/{id}/password": admin(a.serveResetPassword),
	}
}

// adminUser is an account as the admin pages see it: a User plus when it
// was disabled, null while it is active.
type adminUser struct {
	User
	DisabledAt *time.Time `json:"disabled_at"`
}

func adminUserFrom(row store.User) adminUser {
	return adminUser{User: userFrom(row), DisabledAt: row.DisabledAt}
}

// temporaryAnswer carries a temporary password. It is shown to the admin
// once and never stored in plain text.
type temporaryAnswer struct {
	User              adminUser `json:"user"`
	TemporaryPassword string    `json:"temporary_password"`
}

// errNotAdmin means the acting account stopped being an active admin after
// its request was let in, for example because another admin demoted it.
var errNotAdmin = errors.New("auth: the acting account is not an active admin")

// errNoUser means the account in the URL doesn't exist.
var errNoUser = errors.New("auth: no such user")

func (a *Auth) serveUsers(w http.ResponseWriter, r *http.Request, _ User) {
	rows, err := a.q.ListUsers(r.Context())
	if err != nil {
		a.internalError(w, r, fmt.Errorf("list users: %w", err))
		return
	}
	users := make([]adminUser, len(rows))
	for i, row := range rows {
		users[i] = adminUserFrom(row)
	}
	writeJSON(w, http.StatusOK, map[string][]adminUser{"users": users})
}

type newUser struct {
	Email string `json:"email"`
	Role  string `json:"role"`
}

// serveCreateUser makes an account with a temporary password, which the
// answer carries once. The role defaults to member.
func (a *Auth) serveCreateUser(w http.ResponseWriter, r *http.Request, actor User) {
	var in newUser
	if !readJSON(w, r, &in) {
		return
	}
	email, emailErr := normalizeEmail(in.Email)
	fields := map[string]string{}
	if emailErr != "" {
		fields["email"] = emailErr
	}
	if in.Role == "" {
		in.Role = RoleMember
	}
	if !validRole(in.Role) {
		fields["role"] = roleProblem
	}
	if len(fields) > 0 {
		writeError(w, http.StatusUnprocessableEntity, apiError{Error: "Check the highlighted fields.", Fields: fields})
		return
	}
	password, hash, err := a.temporaryPassword(r.Context())
	if err != nil {
		a.internalError(w, r, err)
		return
	}

	var user store.User
	err = a.adminTx(r.Context(), actor, func(q *store.Queries) error {
		var err error
		user, err = q.CreateUser(r.Context(), store.CreateUserParams{Email: email, PasswordHash: hash, Role: in.Role})
		return err
	})
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23505" {
		writeError(w, http.StatusConflict, apiError{
			Error:  "An account with this email already exists.",
			Fields: map[string]string{"email": "An account with this email already exists."},
			Code:   "email_taken",
		})
		return
	}
	if a.writeTxError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusCreated, temporaryAnswer{User: adminUserFrom(user), TemporaryPassword: password})
}

// userChange is a PATCH body. A missing field stays as it is.
type userChange struct {
	Role     *string `json:"role"`
	Disabled *bool   `json:"disabled"`
}

// serveUpdateUser changes an account's role or turns it off and on.
// Sessions read the user on every request, so a role change applies to open
// sessions at once. Disabling also ends every session of the account.
func (a *Auth) serveUpdateUser(w http.ResponseWriter, r *http.Request, actor User) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in userChange
	if !readJSON(w, r, &in) {
		return
	}
	if in.Role == nil && in.Disabled == nil {
		writeError(w, http.StatusBadRequest, apiError{Error: "Send a role or disabled."})
		return
	}
	if in.Role != nil && !validRole(*in.Role) {
		writeError(w, http.StatusUnprocessableEntity, apiError{Error: "Check the highlighted fields.", Fields: map[string]string{"role": roleProblem}})
		return
	}
	if id == actor.ID {
		if in.Role != nil && *in.Role != RoleAdmin {
			writeError(w, http.StatusConflict, apiError{Error: "You can't take away your own admin role.", Code: "cannot_demote_self"})
			return
		}
		if in.Disabled != nil && *in.Disabled {
			writeError(w, http.StatusConflict, apiError{Error: "You can't disable your own account.", Code: "cannot_disable_self"})
			return
		}
	}

	var user store.User
	err := a.adminTx(r.Context(), actor, func(q *store.Queries) error {
		var err error
		user, err = q.UpdateUser(r.Context(), store.UpdateUserParams{Role: in.Role, Disabled: in.Disabled, Now: a.now(), ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoUser
		}
		if err != nil {
			return fmt.Errorf("update user: %w", err)
		}
		if in.Disabled != nil && *in.Disabled {
			if err := q.DeleteUserSessions(r.Context(), id); err != nil {
				return fmt.Errorf("end sessions: %w", err)
			}
		}
		return nil
	})
	if a.writeTxError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]adminUser{"user": adminUserFrom(user)})
}

// serveResetPassword gives an account a new temporary password, which the
// answer carries once, and ends every session of the account, as a password
// change does.
func (a *Auth) serveResetPassword(w http.ResponseWriter, r *http.Request, actor User) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if id == actor.ID {
		writeError(w, http.StatusConflict, apiError{
			Error: "You can't reset your own password here. Change it on your account page.",
			Code:  "cannot_reset_self",
		})
		return
	}
	password, hash, err := a.temporaryPassword(r.Context())
	if err != nil {
		a.internalError(w, r, err)
		return
	}

	var user store.User
	err = a.adminTx(r.Context(), actor, func(q *store.Queries) error {
		var err error
		user, err = q.GetUser(r.Context(), id)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoUser
		}
		if err != nil {
			return fmt.Errorf("read user: %w", err)
		}
		if err := q.SetUserPassword(r.Context(), store.SetUserPasswordParams{ID: id, PasswordHash: hash}); err != nil {
			return fmt.Errorf("set password: %w", err)
		}
		if err := q.DeleteUserSessions(r.Context(), id); err != nil {
			return fmt.Errorf("end sessions: %w", err)
		}
		return nil
	})
	if a.writeTxError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, temporaryAnswer{User: adminUserFrom(user), TemporaryPassword: password})
}

// adminTx runs f in a transaction under the user-changes lock, once it has
// checked that actor is still an active admin. Without the lock, two admins
// who demote each other at the same moment would both pass the check and
// leave no admin.
func (a *Auth) adminTx(ctx context.Context, actor User, f func(q *store.Queries) error) error {
	return a.inTx(ctx, func(q *store.Queries) error {
		if err := q.LockUserChanges(ctx); err != nil {
			return fmt.Errorf("lock: %w", err)
		}
		row, err := q.GetUser(ctx, actor.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotAdmin
		}
		if err != nil {
			return fmt.Errorf("read acting user: %w", err)
		}
		if row.Role != RoleAdmin || row.DisabledAt != nil {
			return errNotAdmin
		}
		return f(q)
	})
}

// writeTxError answers for an error from adminTx and reports whether there
// was one.
func (a *Auth) writeTxError(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, errNotAdmin):
		writeError(w, http.StatusForbidden, apiError{Error: "Only admins can do this.", Code: "admin_only"})
	case errors.Is(err, errNoUser):
		writeError(w, http.StatusNotFound, apiError{Error: "This user doesn't exist."})
	default:
		a.internalError(w, r, err)
	}
	return true
}

// pathID reads the {id} path value, or answers 404 and returns false.
func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusNotFound, apiError{Error: "This user doesn't exist."})
		return 0, false
	}
	return id, true
}

const roleProblem = "Choose admin or member."

func validRole(role string) bool { return role == RoleAdmin || role == RoleMember }

// temporaryAlphabet has 32 characters, so each random byte maps to one
// without bias. It leaves out l and o, which read like 1 and 0.
const temporaryAlphabet = "abcdefghijkmnpqrstuvwxyz23456789"

// temporaryPassword returns a new temporary password and its hash: four
// groups of four characters (80 bits), easy to read out or type.
func (a *Auth) temporaryPassword(ctx context.Context) (password, hash string, err error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", "", fmt.Errorf("random password: %w", err)
	}
	out := make([]byte, 0, 19)
	for i, c := range b {
		if i > 0 && i%4 == 0 {
			out = append(out, '-')
		}
		out = append(out, temporaryAlphabet[c%32])
	}
	password = string(out)
	hash, err = a.hash(ctx, password)
	if err != nil {
		return "", "", err
	}
	return password, hash, nil
}
