package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/luo303/mindos/backend/internal/platform/oauth"
)

func TestGitHubIndependentLoginIntegration(t *testing.T) {
	svc, db := setupAuthService(t, true)
	ctx := t.Context()
	local, err := svc.Register(ctx, RegisterInput{Email: "person@example.com", Password: "local-fixture-password"})
	if err != nil {
		t.Fatal(err)
	}
	provider := newGitHubFixture(t)
	router := githubFixtureRouter(NewHandler(svc, true).WithGitHub(provider.client,
		oauth.NewStore(db, newGitHubStoreCipher(t)), githubFixtureConfig()))
	login := func() *httptest.ResponseRecorder {
		t.Helper()
		params, cookies := startGitHubFixture(t, router)
		scope := ""
		if svc.registrationOpen {
			scope = "user:email"
		}
		provider.setAuthorization(t, params, scope)
		return finishGitHubFixture(router, params.Get("state"), findGitHubTestCookie(t, cookies, githubBrowserCookie))
	}
	assertFailure := func(res *httptest.ResponseRecorder, location string) {
		t.Helper()
		if res.Code != http.StatusSeeOther || res.Header().Get("Location") != location {
			t.Fatalf("callback status = %d, location = %q, want %q", res.Code, res.Header().Get("Location"), location)
		}
		for _, cookie := range res.Result().Cookies() {
			if cookie.Name == CookieName {
				t.Fatal("failed GitHub callback issued a session")
			}
		}
	}
	requireSession := func(res *httptest.ResponseRecorder) Principal {
		t.Helper()
		if res.Code != http.StatusSeeOther || res.Header().Get("Location") != "/" {
			t.Fatalf("GitHub callback status = %d, location = %q", res.Code, res.Header().Get("Location"))
		}
		session := findGitHubTestCookie(t, res.Result().Cookies(), CookieName)
		principal, err := svc.Authenticate(ctx, session.Value)
		if err != nil {
			t.Fatal(err)
		}
		return principal
	}

	svc.registrationOpen = false
	assertFailure(login(), "/login?github=registration_closed")
	if provider.emailRequests != 0 {
		t.Fatal("closed registration queried the email API")
	}

	svc.registrationOpen = true
	verifiedEmails := provider.emails
	provider.emails = `[{"email":"person@example.com","primary":true,"verified":false}]`
	assertFailure(login(), "/login?github=failed")
	provider.emails = verifiedEmails
	github := requireSession(login())
	if github.UserID == local.User.ID || github.Email != local.User.Email {
		t.Fatalf("provider session has the wrong account or email: %+v", github)
	}
	if err := svc.ChangePassword(ctx, github.UserID, github.SessionID, "", "some-new-password"); !errors.Is(err, ErrPasswordMismatch) {
		t.Fatalf("GitHub-only password change: %v", err)
	}

	svc.registrationOpen = false
	emailRequests := provider.emailRequests
	provider.profile = `{"id":42,"login":"renamed-at-github","email":"different@example.com"}`
	if again := requireSession(login()); again.UserID != github.UserID || provider.emailRequests != emailRequests {
		t.Fatalf("subsequent login did not use the stable GitHub ID: %+v", again)
	}

	for _, check := range []struct {
		updates map[string]any
		want    error
	}{
		{map[string]any{"locked_until": time.Now().Add(time.Hour)}, ErrAccountLocked},
		{map[string]any{"status": StatusDisabled, "locked_until": nil}, ErrAccountDisabled},
	} {
		if err := db.Model(&User{}).Where("id = ?", github.UserID).Updates(check.updates).Error; err != nil {
			t.Fatal(err)
		}
		if _, err := svc.githubSignIn(ctx, 42, "", ""); !errors.Is(err, check.want) {
			t.Fatalf("GitHub login error = %v, want %v", err, check.want)
		}
	}
}

func TestGitHubAndPasswordAccountsShareEmailIntegration(t *testing.T) {
	svc, db := setupAuthService(t, true)
	ctx := t.Context()
	for _, fixture := range []struct {
		email       string
		githubID    int64
		githubFirst bool
	}{
		{"password-first@example.test", 101, false},
		{"github-first@example.test", 102, true},
	} {
		const password = "local-fixture-password"
		var local, github *SessionResult
		registerLocal := func() {
			var err error
			local, err = svc.Register(ctx, RegisterInput{Email: fixture.email, Password: password})
			if err != nil {
				t.Fatal(err)
			}
		}
		if !fixture.githubFirst {
			registerLocal()
		}
		github, err := svc.githubRegister(ctx, fixture.githubID, fixture.email, "", "")
		if err != nil {
			t.Fatal(err)
		}
		if fixture.githubFirst {
			if _, err := svc.Login(ctx, LoginInput{Email: fixture.email, Password: githubOnlyPasswordHash}); !errors.Is(err, ErrInvalidCredentials) {
				t.Fatalf("GitHub-only password login: %v", err)
			}
			registerLocal()
		}
		if local.User.ID == github.User.ID {
			t.Fatal("same email shared an account")
		}
		again, err := svc.Login(ctx, LoginInput{Email: fixture.email, Password: password})
		if err != nil || again.User.ID != local.User.ID {
			t.Fatalf("password login did not select the local account: %v", err)
		}
		principal, err := svc.Authenticate(ctx, github.Token)
		if err != nil || principal.UserID != github.User.ID {
			t.Fatalf("GitHub session owner=%d, err=%v", principal.UserID, err)
		}
		if _, err := svc.Register(ctx, RegisterInput{Email: fixture.email, Password: password}); !errors.Is(err, ErrEmailTaken) {
			t.Fatalf("duplicate password signup: %v", err)
		}
	}
	var count int64
	if err := db.Model(&User{}).Count(&count).Error; err != nil || count != 4 {
		t.Fatalf("users=%d, err=%v", count, err)
	}
}

func TestGitHubConcurrentProvisioningIntegration(t *testing.T) {
	svc, db := setupAuthService(t, true)
	ctx := t.Context()
	type outcome struct {
		session *SessionResult
		err     error
	}
	start := make(chan struct{})
	results := make(chan outcome, 2)
	for _, email := range []string{"first@example.com", "second@example.com"} {
		go func() {
			<-start
			res, err := svc.githubRegister(ctx, 42, email, "", "")
			results <- outcome{res, err}
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first.err != nil || second.err != nil {
		t.Fatalf("parallel GitHub provisioning: %v, %v", first.err, second.err)
	}
	if first.session.User.ID != second.session.User.ID || first.session.Token == second.session.Token {
		t.Fatal("parallel GitHub provisioning must create one account and two fresh sessions")
	}
	var users int64
	if err := db.Model(&User{}).Count(&users).Error; err != nil || users != 1 {
		t.Fatalf("users after parallel provisioning = %d, err = %v", users, err)
	}
}

type githubStoreCipher struct{ cipher.AEAD }

func newGitHubStoreCipher(t *testing.T) githubStoreCipher {
	t.Helper()
	block, err := aes.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		t.Fatal(err)
	}
	return githubStoreCipher{aead}
}

func (c githubStoreCipher) Encrypt(value string, aad []byte) ([]byte, error) {
	return c.Seal(nil, nil, []byte(value), aad), nil
}

func (c githubStoreCipher) Decrypt(data, aad []byte) (string, error) {
	plain, err := c.Open(nil, nil, data, aad)
	return string(plain), err
}
