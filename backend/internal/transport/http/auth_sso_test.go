package http_test

// Oxide SSO exchange: a PocketBase token from auth.oxideteam.pp.ua is
// introspected via auth-refresh and traded for the usual film token pair,
// resolving the local account by oxide_id, then by email, then by creation.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/edhases/kadrbox-server/internal/auth"
	"github.com/edhases/kadrbox-server/internal/domain"
	"github.com/edhases/kadrbox-server/internal/repository/postgres"
	transporthttp "github.com/edhases/kadrbox-server/internal/transport/http"
)

const ssoRefreshKey = "auth.oxideteam.pp.ua/api/collections/users/auth-refresh"

func ssoRig(t *testing.T, status int, body string) {
	t.Helper()
	swapTransport(t, &covScriptedTransport{responses: map[string]covCannedResponse{
		ssoRefreshKey: {status: status, body: body},
	}})
}

func ssoHandler(t *testing.T, users transporthttp.UserStore, sessions *memRefreshStore) *transporthttp.AuthHandler {
	t.Helper()
	h := transporthttp.NewAuthHandler(users, sessions, covNoEmailService(t), covJWTSecret, "")
	h.SetSSO("https://auth.oxideteam.pp.ua")
	return h
}

type ssoNotFoundStore struct {
	*memUserStore
}

func (s *ssoNotFoundStore) GetUserByEmail(ctx context.Context, email string) (*domain.User, error) {
	u, err := s.memUserStore.GetUserByEmail(ctx, email)
	if err != nil && errors.Is(err, ErrNotFound) {
		return nil, postgres.ErrUserNotFound
	}
	return u, err
}

func (s *ssoNotFoundStore) GetUserByOxideID(ctx context.Context, oxideID string) (*domain.User, error) {
	u, err := s.memUserStore.GetUserByOxideID(ctx, oxideID)
	if err != nil && errors.Is(err, ErrNotFound) {
		return nil, postgres.ErrUserNotFound
	}
	return u, err
}

func ssoCall(h *transporthttp.AuthHandler, body any) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/sso", strings.NewReader(jsonBody(body)))
	req.Header.Set("Content-Type", "application/json")
	h.SSOAuth(rec, req)
	return rec
}

func jsonBody(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	raw, _ := json.Marshal(v)
	return string(raw)
}

const ssoOKBody = `{"token":"pb-fresh","record":{"id":"pb-user-1","email":"sso.user@example.com","name":"SSO User","verified":true,"telegram_id":"384918291","avatar":"av.png","role":"user"}}`

func TestSSOAuthCreatesAndLinksANewAccount(t *testing.T) {
	ssoRig(t, http.StatusOK, ssoOKBody)

	users := newMemUserStore()
	sessions := newMemRefreshStore()
	h := ssoHandler(t, &ssoNotFoundStore{memUserStore: users}, sessions)

	rec := ssoCall(h, map[string]string{"token": "pb-token"})
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	if sessions.stores != 1 {
		t.Errorf("%d sessions stored, want 1", sessions.stores)
	}
	created, err := users.GetUserByEmail(t.Context(), "sso.user@example.com")
	if err != nil {
		t.Fatalf("account was not created: %v", err)
	}
	if !created.IsVerified {
		t.Error("a verified PocketBase record produced an unverified local row")
	}
	if created.OxideID == nil || *created.OxideID != "pb-user-1" {
		t.Errorf("oxide_id = %v, want pb-user-1", created.OxideID)
	}
	if created.Username != "SSO User" {
		t.Errorf("username = %q, want the PocketBase display name", created.Username)
	}
	if created.AvatarURL != "https://auth.oxideteam.pp.ua/api/files/users/pb-user-1/av.png" {
		t.Errorf("avatar = %q, want the PocketBase file URL", created.AvatarURL)
	}
	if created.TelegramID == nil || *created.TelegramID != 384918291 {
		t.Errorf("telegram_id = %v, want linked from PocketBase", created.TelegramID)
	}
	var env struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || env.AccessToken == "" || env.RefreshToken == "" {
		t.Errorf("response is not the standard token envelope: %s", rec.Body.String())
	}
}

func TestSSOAuthSignsInByOxideIDWithoutCreatingADuplicate(t *testing.T) {
	ssoRig(t, http.StatusOK, ssoOKBody)

	users := newMemUserStore()
	sessions := newMemRefreshStore()
	existing := covNewUser(t, users, "old-address@example.com", "old")
	if err := users.LinkOxideID(t.Context(), existing.id, "pb-user-1"); err != nil {
		t.Fatalf("seed link: %v", err)
	}
	h := ssoHandler(t, &ssoNotFoundStore{memUserStore: users}, sessions)

	rec := ssoCall(h, map[string]string{"token": "pb-token"})
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	if len(users.byEmail) != 1 {
		t.Errorf("%d accounts, want the pre-existing one only", len(users.byEmail))
	}
}

func TestSSOAuthLinksByEmailToAnExistingAccount(t *testing.T) {
	ssoRig(t, http.StatusOK, ssoOKBody)

	users := newMemUserStore()
	sessions := newMemRefreshStore()
	existing := covNewUser(t, users, "sso.user@example.com", "local-name")
	h := ssoHandler(t, &ssoNotFoundStore{memUserStore: users}, sessions)

	rec := ssoCall(h, map[string]string{"token": "pb-token"})
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	linked, err := users.GetUserByOxideID(t.Context(), "pb-user-1")
	if err != nil {
		t.Fatalf("oxide_id was not linked by email: %v", err)
	}
	if linked.ID != existing.id {
		t.Errorf("linked to %s, want the existing local account %s", linked.ID, existing.id)
	}
	if !linked.IsVerified {
		t.Error("verified PocketBase record did not verify the local row")
	}
}

func TestSSOAuthLinkTokenAttachesToTheCurrentAccount(t *testing.T) {
	ssoRig(t, http.StatusOK, ssoOKBody)

	users := newMemUserStore()
	sessions := newMemRefreshStore()
	existing := covNewUser(t, users, "mine@example.com", "mine")
	h := ssoHandler(t, &ssoNotFoundStore{memUserStore: users}, sessions)

	linkToken, err := auth.GenerateAccessToken(existing.id, existing.email, "user", covJWTSecret, 15*time.Minute)
	if err != nil {
		t.Fatalf("mint link token: %v", err)
	}
	rec := ssoCall(h, map[string]string{"token": "pb-token", "link_token": linkToken})
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	linked, err := users.GetUserByOxideID(t.Context(), "pb-user-1")
	if err != nil || linked.ID != existing.id {
		t.Errorf("link_token flow linked %v (err %v), want account %s", linked, err, existing.id)
	}

	// A second local account must not be able to claim the same SSO identity.
	other := covNewUser(t, users, "other@example.com", "other")
	otherToken, _ := auth.GenerateAccessToken(other.id, other.email, "user", covJWTSecret, 15*time.Minute)
	rec = ssoCall(h, map[string]string{"token": "pb-token", "link_token": otherToken})
	if rec.Code != http.StatusConflict {
		t.Errorf("second claim returned %d, want 409", rec.Code)
	}
}

func TestSSOAuthRejectsBadTokensAndBadBodies(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   int
	}{
		{"pocketbaseRejects", http.StatusUnauthorized, `{"message":"unauthorized"}`, http.StatusUnauthorized},
		{"recordWithoutID", http.StatusOK, `{"record":{"email":"x@example.com"}}`, http.StatusUnauthorized},
		{"notJSON", http.StatusOK, `not json`, http.StatusUnauthorized},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ssoRig(t, tc.status, tc.body)
			users := newMemUserStore()
			sessions := newMemRefreshStore()
			h := ssoHandler(t, &ssoNotFoundStore{memUserStore: users}, sessions)

			rec := ssoCall(h, map[string]string{"token": "bad"})
			if rec.Code != tc.want {
				t.Fatalf("got %d, want %d (body %s)", rec.Code, tc.want, rec.Body.String())
			}
			if len(users.byEmail) != 0 || sessions.stores != 0 {
				t.Error("a rejected SSO token created an account or a session")
			}
		})
	}

	ssoRig(t, http.StatusOK, ssoOKBody)
	users := newMemUserStore()
	sessions := newMemRefreshStore()
	h := ssoHandler(t, &ssoNotFoundStore{memUserStore: users}, sessions)
	for _, body := range []any{`{`, map[string]string{}, map[string]string{"token": "  "}} {
		if rec := ssoCall(h, body); rec.Code != http.StatusBadRequest {
			t.Errorf("body %v returned %d, want 400", body, rec.Code)
		}
	}
}

func TestSSOAuthUnreachableSSOIsBadGatewayAndUnconfiguredIs503(t *testing.T) {
	swapTransport(t, covSilentTransport{})
	users := newMemUserStore()
	sessions := newMemRefreshStore()
	h := ssoHandler(t, &ssoNotFoundStore{memUserStore: users}, sessions)
	if rec := ssoCall(h, map[string]string{"token": "pb-token"}); rec.Code != http.StatusBadGateway {
		t.Errorf("unreachable SSO returned %d, want 502", rec.Code)
	}

	unconfigured := transporthttp.NewAuthHandler(users, sessions, covNoEmailService(t), covJWTSecret, "")
	if rec := ssoCall(unconfigured, map[string]string{"token": "pb-token"}); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("unconfigured SSO returned %d, want 503", rec.Code)
	}
}

