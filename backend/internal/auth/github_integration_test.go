package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/luo303/mindos/backend/internal/platform/oauth"
)

func TestGitHubProvisioningAndExplicitLinkIntegration(t *testing.T) {
	svc, db := setupAuthService(t, true)
	ctx := t.Context()
	local, err := svc.Register(ctx, RegisterInput{Email: "person@example.com", Password: "local-fixture-password"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.Login(ctx, LoginInput{Email: local.User.Email, Password: "local-fixture-password"})
	if err != nil {
		t.Fatal(err)
	}
	localCookie := &http.Cookie{Name: CookieName, Value: local.Token}
	otherSession := &http.Cookie{Name: CookieName, Value: second.Token}
	provider := newGitHubFixture(t)
	router := githubFixtureRouter(NewHandler(svc, true).WithGitHub(provider.client,
		oauth.NewStore(db, newGitHubStoreCipher(t)), githubFixtureConfig()))
	login := func() *httptest.ResponseRecorder {
		t.Helper()
		params, cookies := startGitHubFixture(t, router, "/auth/github/start", nil)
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
	assertFailure(login(), "/login?github=email_taken")
	if linked, err := svc.githubLinked(ctx, local.User.ID); err != nil || linked {
		t.Fatalf("email collision left an identity: linked = %t, err = %v", linked, err)
	}
	svc.registrationOpen = false
	assertFailure(login(), "/login?github=registration_closed")
	if provider.emailRequests != 1 {
		t.Fatal("closed registration queried the email API")
	}

	link, _ := startGitHubFixture(t, router, "/auth/github/link", localCookie)
	provider.setAuthorization(t, link, "")
	assertFailure(finishGitHubFixture(router, link.Get("state"), otherSession), "/settings?github=failed")
	assertFailure(finishGitHubFixture(router, link.Get("state"), localCookie), "/settings?github=linked")
	assertFailure(finishGitHubFixture(router, link.Get("state"), localCookie), "/settings?github=failed")
	req := httptest.NewRequest(http.MethodGet, "/auth/github/link", nil)
	req.AddCookie(localCookie)
	linkStatus := httptest.NewRecorder()
	router.ServeHTTP(linkStatus, req)
	if linkStatus.Code != http.StatusOK || !strings.Contains(linkStatus.Body.String(), `"linked":true`) {
		t.Fatalf("linked account status = %d, body = %s", linkStatus.Code, linkStatus.Body.String())
	}
	provider.profile = `{"id":42,"login":"renamed-at-github","email":"different@example.com"}`
	res := login()
	if res.Header().Get("Location") != "/" || provider.emailRequests != 1 {
		t.Fatal("linked login did not use the numeric ID without requesting email")
	}
	session := findGitHubTestCookie(t, res.Result().Cookies(), CookieName)
	p, err := svc.Authenticate(ctx, session.Value)
	if err != nil || p.UserID != local.User.ID {
		t.Fatalf("linked login user = %d, err = %v", p.UserID, err)
	}

	svc.registrationOpen = true
	provider.profile = `{"id":43,"email":"different@example.com"}`
	provider.emails = `[{"email":"different@example.com","verified":true},{"email":"primary@example.com","primary":true,"verified":false}]`
	assertFailure(login(), "/login?github=failed")
	provider.emails = `[{"email":"New@example.com","primary":true,"verified":true}]`
	res = login()
	if res.Header().Get("Location") != "/" {
		t.Fatalf("first GitHub signup redirected to %q", res.Header().Get("Location"))
	}
	session = findGitHubTestCookie(t, res.Result().Cookies(), CookieName)
	p, err = svc.Authenticate(ctx, session.Value)
	if err != nil || p.UserID == local.User.ID || p.Email != "new@example.com" {
		t.Fatalf("provisioned session = %+v, err = %v", p, err)
	}
	user, err := svc.repo.GetUserByID(ctx, p.UserID)
	if err != nil || user.PasswordHash != githubOnlyPasswordHash {
		t.Fatal("provisioned user lacks the disabled password sentinel")
	}
	if _, err := svc.Login(ctx, LoginInput{Email: p.Email, Password: githubOnlyPasswordHash}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("GitHub-only password login = %v", err)
	}
	if err := svc.ChangePassword(ctx, p.UserID, p.SessionID, "", "some-new-password"); !errors.Is(err, ErrPasswordMismatch) {
		t.Fatalf("GitHub-only password change bypassed current password: %v", err)
	}
	if err := svc.githubLink(ctx, p, 42); !errors.Is(err, errGitHubIdentityConflict) {
		t.Fatalf("another account bound an existing GitHub identity: %v", err)
	}
	if err := svc.Logout(ctx, p.SessionID); err != nil {
		t.Fatal(err)
	}
	if err := svc.githubLink(ctx, p, 43); !errors.Is(err, ErrSessionInvalid) {
		t.Fatalf("a revoked session could bind a GitHub identity: %v", err)
	}
	for _, check := range []struct {
		updates map[string]any
		want    error
	}{
		{map[string]any{"locked_until": time.Now().Add(time.Hour)}, ErrAccountLocked},
		{map[string]any{"status": StatusDisabled, "locked_until": nil}, ErrAccountDisabled},
	} {
		if err := db.Model(&User{}).Where("id = ?", p.UserID).Updates(check.updates).Error; err != nil {
			t.Fatal(err)
		}
		if _, err := svc.githubSignIn(ctx, 43, "", ""); !errors.Is(err, check.want) {
			t.Fatalf("GitHub login error = %v, want %v", err, check.want)
		}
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
