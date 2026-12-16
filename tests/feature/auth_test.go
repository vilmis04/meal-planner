package feature_test

import (
	"net/http"
	"testing"

	"go.laravel.com/auth/social"

	"app/tests"
)

func TestSignUpSignsInAndGivesAProfile(t *testing.T) {
	client := tests.New(t)

	client.PostJSON("/register", map[string]string{"email": "Ada@Example.com", "password": "correct horse"}).
		AssertOK()
	client.GetJSON("/data/query").AssertStatus(http.StatusMethodNotAllowed)

	profiles := client.PostJSON("/data/query", map[string]any{"table": "profiles", "select": "id, diet"}).AssertOK().
		JSON[struct {
		Data []struct {
			Diet string `json:"diet"`
		} `json:"data"`
	}]()
	if len(profiles.Data) != 1 || profiles.Data[0].Diet == "" {
		t.Fatalf("profiles after sign-up = %+v, want the new user's", profiles.Data)
	}
}

func TestSignUpRefusesShortPasswordsAndTakenEmails(t *testing.T) {
	client := tests.New(t)

	assertErrorCode(t, client.PostJSON("/register", map[string]string{"email": "ada@example.com", "password": "short"}).
		AssertUnprocessable().JSON[authAnswer](), "weak_password")
	assertErrorCode(t, client.PostJSON("/register", map[string]string{"email": "not-an-email", "password": "correct horse"}).
		AssertBadRequest().JSON[authAnswer](), "email_address_invalid")

	client.PostJSON("/register", map[string]string{"email": "ada@example.com", "password": "correct horse"}).AssertOK()
	client.PostJSON("/logout", nil).AssertOK()
	assertErrorCode(t, client.PostJSON("/register", map[string]string{"email": "ADA@example.com", "password": "correct horse"}).
		AssertUnprocessable().JSON[authAnswer](), "user_already_exists")
}

func TestSignInChecksThePasswordAndLimitsAttempts(t *testing.T) {
	client := tests.New(t)
	client.PostJSON("/register", map[string]string{"email": "ada@example.com", "password": "correct horse"}).AssertOK()
	client.PostJSON("/logout", nil).AssertOK()

	guest := client.NewBrowser()
	guest.Get("/").AssertRedirect("/login")
	guest.Get("/join/abc").AssertRedirect("/login?next=%2Fjoin%2Fabc")
	guest.PostJSON("/data/query", map[string]any{"table": "profiles"}).AssertUnauthorized()

	assertErrorCode(t, guest.PostJSON("/login", map[string]string{"email": "ada@example.com", "password": "wrong"}).
		AssertBadRequest().JSON[authAnswer](), "invalid_credentials")
	guest.PostJSON("/login", map[string]string{"email": " ADA@example.com ", "password": "correct horse"}).AssertOK()
	guest.Get("/login?next=/plans").AssertRedirect("/plans")
	guest.Get("/login?next=//evil.example").AssertRedirect("/")

	attacker := client.NewBrowser()
	for range 5 {
		attacker.PostJSON("/login", map[string]string{"email": "ada@example.com", "password": "wrong"}).AssertBadRequest()
	}
	assertErrorCode(t, attacker.PostJSON("/login", map[string]string{"email": "ada@example.com", "password": "correct horse"}).
		AssertTooManyRequests().JSON[authAnswer](), "over_request_rate_limit")
}

func TestGoogleSignInCreatesOrLinksAnAccountAndKeepsTheInvite(t *testing.T) {
	client := tests.New(t)
	google := client.FakeSocial(social.Google, &social.Profile{ID: "google-1", Email: "ada@example.com", Name: "Ada", EmailVerified: true})

	google.Get("/auth/google/redirect?next=/join/token-1").AssertFound()
	google.Get("/auth/google/callback").AssertRedirect("/join/token-1")
	client.AssertDatabaseCount("auth.users", 1)

	denied := client.NewBrowser().FakeSocialDenied(social.Google)
	denied.Get("/auth/google/redirect?next=/plans").AssertFound()
	denied.Get("/auth/google/callback").AssertRedirect("/login?error=oauth&next=%2Fplans")
}

type authAnswer struct {
	Error *struct {
		Code string `json:"code"`
	} `json:"error"`
}

func assertErrorCode(t *testing.T, answer authAnswer, code string) {
	t.Helper()

	if answer.Error == nil || answer.Error.Code != code {
		t.Fatalf("error = %+v, want code %q", answer.Error, code)
	}
}
