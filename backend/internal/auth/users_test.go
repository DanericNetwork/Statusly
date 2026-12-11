package auth

import (
	"errors"
	"fmt"
	"regexp"
	"testing"

	"github.com/DanericNetwork/statusly/backend/internal/store"
)

var temporaryPattern = regexp.MustCompile(`^[a-km-np-z2-9]{4}(-[a-km-np-z2-9]{4}){3}$`)

// signedIn returns a browser signed in as email.
func (e *env) signedIn(email string) *browser {
	e.t.Helper()
	b := e.browser()
	b.fetchCSRF()
	want(e.t, b.login(email, testPassword), 200, "")
	return b
}

func userPath(u store.User) string { return fmt.Sprintf("/api/admin/users/%d", u.ID) }

func TestAdminCreatesUsers(t *testing.T) {
	e := newEnv(t)
	e.createUser("root@example.com", RoleAdmin)
	admin := e.signedIn("root@example.com")

	got := admin.do("POST", "/api/admin/users", map[string]string{"email": " Ada@Example.com "})
	want(t, got, 201, "")
	user := got.body["user"].(map[string]any)
	if user["email"] != "ada@example.com" || user["role"] != RoleMember || user["disabled_at"] != nil {
		t.Errorf("user = %v", user)
	}
	password, _ := got.body["temporary_password"].(string)
	if !temporaryPattern.MatchString(password) {
		t.Fatalf("temporary password %q", password)
	}
	ada := e.browser()
	ada.fetchCSRF()
	want(t, ada.login("ada@example.com", password), 200, "")

	want(t, admin.do("POST", "/api/admin/users", map[string]string{"email": "grace@example.com", "role": RoleAdmin}), 201, "")
	got = admin.do("POST", "/api/admin/users", map[string]string{"email": "ada@example.com"})
	want(t, got, 409, "email_taken")
	got = admin.do("POST", "/api/admin/users", map[string]string{"email": "nope", "role": "owner"})
	want(t, got, 422, "")
	if fields := got.body["fields"].(map[string]any); fields["email"] == nil || fields["role"] == nil {
		t.Errorf("fields = %v", fields)
	}

	got = admin.do("GET", "/api/admin/users", nil)
	want(t, got, 200, "")
	var emails []string
	for _, u := range got.body["users"].([]any) {
		u := u.(map[string]any)
		emails = append(emails, fmt.Sprintf("%s:%s", u["email"], u["role"]))
		if _, ok := u["password_hash"]; ok {
			t.Errorf("the list shows a password hash: %v", u)
		}
	}
	if fmt.Sprint(emails) != "[root@example.com:admin ada@example.com:member grace@example.com:admin]" {
		t.Errorf("users = %v", emails)
	}
}

func TestAdminUsersNeedAnAdminAndCSRF(t *testing.T) {
	e := newEnv(t)
	e.createUser("root@example.com", RoleAdmin)
	member := e.createUser("ada@example.com", RoleMember)

	want(t, e.browser().do("GET", "/api/admin/users", nil), 401, "unauthenticated")
	ada := e.signedIn("ada@example.com")
	want(t, ada.do("GET", "/api/admin/users", nil), 403, "admin_only")
	want(t, ada.do("POST", userPath(member)+"/password", nil), 403, "admin_only")

	admin := e.signedIn("root@example.com")
	admin.csrf = "wrong"
	want(t, admin.do("PATCH", userPath(member), map[string]any{"disabled": true}), 403, "csrf_invalid")
}

// Admins can't demote, disable or reset themselves, so one admin remains.
func TestAdminCantChangeThemselves(t *testing.T) {
	e := newEnv(t)
	root := e.createUser("root@example.com", RoleAdmin)
	admin := e.signedIn("root@example.com")

	want(t, admin.do("PATCH", userPath(root), map[string]any{"role": RoleMember}), 409, "cannot_demote_self")
	want(t, admin.do("PATCH", userPath(root), map[string]any{"disabled": true}), 409, "cannot_disable_self")
	want(t, admin.do("POST", userPath(root)+"/password", nil), 409, "cannot_reset_self")
	want(t, admin.do("GET", "/api/admin/users", nil), 200, "")
	want(t, admin.login("root@example.com", testPassword), 200, "")
}

func TestAdminUpdateRefusals(t *testing.T) {
	e := newEnv(t)
	e.createUser("root@example.com", RoleAdmin)
	member := e.createUser("ada@example.com", RoleMember)
	admin := e.signedIn("root@example.com")

	want(t, admin.do("PATCH", "/api/admin/users/999", map[string]any{"role": RoleAdmin}), 404, "")
	want(t, admin.do("PATCH", "/api/admin/users/abc", map[string]any{"role": RoleAdmin}), 404, "")
	want(t, admin.do("POST", "/api/admin/users/999/password", nil), 404, "")
	want(t, admin.do("PATCH", userPath(member), map[string]any{}), 400, "")
	got := admin.do("PATCH", userPath(member), map[string]any{"role": "owner"})
	want(t, got, 422, "")
	if got.body["fields"].(map[string]any)["role"] == nil {
		t.Errorf("fields = %v", got.body["fields"])
	}
}

func TestRoleChangeAppliesToOpenSessions(t *testing.T) {
	e := newEnv(t)
	e.createUser("root@example.com", RoleAdmin)
	member := e.createUser("ada@example.com", RoleMember)
	admin := e.signedIn("root@example.com")
	ada := e.signedIn("ada@example.com")
	want(t, ada.do("GET", "/api/admin/users", nil), 403, "admin_only")

	got := admin.do("PATCH", userPath(member), map[string]any{"role": RoleAdmin})
	want(t, got, 200, "")
	if got.body["user"].(map[string]any)["role"] != RoleAdmin {
		t.Errorf("user = %v", got.body["user"])
	}
	want(t, ada.do("GET", "/api/admin/users", nil), 200, "")
	if me := ada.do("GET", "/api/auth/me", nil); me.body["user"].(map[string]any)["role"] != RoleAdmin {
		t.Errorf("me = %v", me.body)
	}

	want(t, admin.do("PATCH", userPath(member), map[string]any{"role": RoleMember}), 200, "")
	want(t, ada.do("GET", "/api/admin/users", nil), 403, "admin_only")
}

func TestDisableSignsOutEverywhere(t *testing.T) {
	e := newEnv(t)
	e.createUser("root@example.com", RoleAdmin)
	member := e.createUser("ada@example.com", RoleMember)
	admin := e.signedIn("root@example.com")
	laptop := e.signedIn("ada@example.com")
	phone := e.signedIn("ada@example.com")

	got := admin.do("PATCH", userPath(member), map[string]any{"disabled": true})
	want(t, got, 200, "")
	if got.body["user"].(map[string]any)["disabled_at"] == nil {
		t.Errorf("user = %v", got.body["user"])
	}
	want(t, laptop.do("GET", "/api/auth/me", nil), 401, "unauthenticated")
	want(t, phone.do("GET", "/api/auth/me", nil), 401, "unauthenticated")
	var sessions int
	if err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM sessions WHERE user_id = $1", member.ID).Scan(&sessions); err != nil {
		t.Fatal(err)
	}
	if sessions != 0 {
		t.Errorf("%d sessions left", sessions)
	}
	want(t, laptop.login("ada@example.com", testPassword), 401, "invalid_credentials")

	got = admin.do("PATCH", userPath(member), map[string]any{"disabled": false})
	want(t, got, 200, "")
	if got.body["user"].(map[string]any)["disabled_at"] != nil {
		t.Errorf("user = %v", got.body["user"])
	}
	want(t, laptop.login("ada@example.com", testPassword), 200, "")
}

func TestResetPassword(t *testing.T) {
	e := newEnv(t)
	e.createUser("root@example.com", RoleAdmin)
	member := e.createUser("ada@example.com", RoleMember)
	admin := e.signedIn("root@example.com")
	ada := e.signedIn("ada@example.com")

	got := admin.do("POST", userPath(member)+"/password", nil)
	want(t, got, 200, "")
	password, _ := got.body["temporary_password"].(string)
	if !temporaryPattern.MatchString(password) {
		t.Fatalf("temporary password %q", password)
	}
	want(t, ada.do("GET", "/api/auth/me", nil), 401, "unauthenticated")
	want(t, ada.login("ada@example.com", testPassword), 401, "invalid_credentials")
	want(t, ada.login("ada@example.com", password), 200, "")
}

// An admin demoted while its request waits for the lock can't go on, so
// two admins demoting each other at once can't leave no admin.
func TestAdminTxRechecksTheActor(t *testing.T) {
	e := newEnv(t)
	root := e.createUser("root@example.com", RoleAdmin)
	actor := userFrom(root)
	if err := e.a.adminTx(t.Context(), actor, func(*store.Queries) error { return nil }); err != nil {
		t.Fatalf("active admin: %v", err)
	}
	for _, change := range []string{"role = 'member', disabled_at = NULL", "role = 'admin', disabled_at = now()"} {
		if _, err := e.pool.Exec(t.Context(), "UPDATE users SET "+change+" WHERE id = $1", root.ID); err != nil {
			t.Fatal(err)
		}
		err := e.a.adminTx(t.Context(), actor, func(*store.Queries) error {
			t.Fatal("ran for an actor that is no longer an active admin")
			return nil
		})
		if !errors.Is(err, errNotAdmin) {
			t.Errorf("%s: err = %v, want errNotAdmin", change, err)
		}
	}
}
