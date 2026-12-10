package http

// Oxide SSO (PocketBase at auth.oxideteam.pp.ua) sign-in exchange.
//
// The native client cannot hold a PocketBase session directly: PocketBase
// tokens rotate through auth-refresh and every other Oxide service expects a
// Bearer token of its own. So the flow mirrors GoogleAuth exactly — the
// client completes the portal login in a browser (loopback on the client
// side), hands the resulting PocketBase token to POST /auth/sso, and this
// handler introspects it against the SSO server, resolves the local account,
// and returns the usual film token pair. Sync, watch-party tickets and
// RequireVerifiedEmail then keep working unchanged.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/edhases/kadrbox-server/internal/auth"
	"github.com/edhases/kadrbox-server/internal/domain"
	"github.com/edhases/kadrbox-server/internal/repository/postgres"
)

// SetSSO configures the Oxide SSO base URL (no trailing slash). An empty URL
// leaves /auth/sso answering 503 rather than trusting an unset endpoint.
func (h *AuthHandler) SetSSO(ssoURL string) {
	h.ssoURL = strings.TrimRight(strings.TrimSpace(ssoURL), "/")
}

type ssoRecord struct {
	ID         string `json:"id"`
	Email      string `json:"email"`
	Name       string `json:"name"`
	Verified   bool   `json:"verified"`
	TelegramID string `json:"telegram_id"`
	Avatar     string `json:"avatar"`
	Role       string `json:"role"`
}

type ssoRefreshResponse struct {
	Token  string    `json:"token"`
	Record ssoRecord `json:"record"`
}

// introspectSSOToken asks PocketBase whether the token is a live user token.
// auth-refresh is the documented introspection endpoint: it 401s for revoked,
// expired or blocked accounts and returns the fresh record on success, so a
// banned SSO user cannot trade a just-revoked token here.
func (h *AuthHandler) introspectSSOToken(ctx context.Context, token string) (*ssoRecord, error) {
	reqHTTP, err := http.NewRequestWithContext(ctx, http.MethodPost,
		h.ssoURL+"/api/collections/users/auth-refresh", nil)
	if err != nil {
		return nil, fmt.Errorf("build sso request: %w", err)
	}
	reqHTTP.Header.Set("Authorization", "Bearer "+token)

	resp, err := http.DefaultClient.Do(reqHTTP)
	if err != nil {
		return nil, fmt.Errorf("contact sso: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, errInvalidSSOToken
	}

	var out ssoRefreshResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, errInvalidSSOToken
	}
	if out.Record.ID == "" || out.Record.Email == "" {
		return nil, errInvalidSSOToken
	}
	return &out.Record, nil
}

var errInvalidSSOToken = errors.New("invalid oxide sso token")

// SSOAuth — POST /api/v1/auth/sso {token, link_token?}
//
// link_token, when present, is a current film access token: the SSO identity
// is attached to that account instead of resolving by oxide_id/email. That is
// the "link Oxide SSO to my existing Kadrbox account" path, and it must never
// silently move the identity onto a different account.
func (h *AuthHandler) SSOAuth(w http.ResponseWriter, r *http.Request) {
	if h.ssoURL == "" {
		jsonError(w, "oxide sso is not configured", http.StatusServiceUnavailable)
		return
	}

	var req struct {
		Token     string `json:"token"`
		LinkToken string `json:"link_token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "token is required", http.StatusBadRequest)
		return
	}
	token := strings.TrimSpace(req.Token)
	if token == "" {
		jsonError(w, "token is required", http.StatusBadRequest)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	record, err := h.introspectSSOToken(ctx, token)
	if err != nil {
		if errors.Is(err, errInvalidSSOToken) {
			jsonError(w, "invalid oxide sso token", http.StatusUnauthorized)
			return
		}
		log.Printf("[SSO] introspection failed: %v", err)
		jsonError(w, "failed to contact oxide sso", http.StatusBadGateway)
		return
	}

	user, status, msg := h.resolveSSOUser(r.Context(), record, strings.TrimSpace(req.LinkToken))
	if user == nil {
		jsonError(w, msg, status)
		return
	}
	h.respondWithTokens(w, r, user)
}

// resolveSSOUser maps a verified PocketBase record onto a local account:
// linked oxide_id first, then the (unique, normalised) email, then a fresh
// account. Returns (nil, httpStatus, clientMessage) on failure.
func (h *AuthHandler) resolveSSOUser(ctx context.Context, record *ssoRecord, linkToken string) (*domain.User, int, string) {
	if linkToken != "" {
		claims, err := auth.ValidateAccessToken(linkToken, h.jwtSecret)
		if err != nil {
			return nil, http.StatusUnauthorized, "invalid link token"
		}
		user, err := h.userRepo.GetUserByID(ctx, claims.UserID)
		if err != nil {
			return nil, http.StatusUnauthorized, "invalid link token"
		}
		if err := h.attachSSOIdentity(ctx, user, record); err != nil {
			return nil, http.StatusConflict, "oxide account is already linked to another account"
		}
		return user, 0, ""
	}

	if user, err := h.userRepo.GetUserByOxideID(ctx, record.ID); err == nil {
		h.syncSSOProfile(ctx, user, record)
		return user, 0, ""
	} else if !errors.Is(err, postgres.ErrUserNotFound) {
		log.Printf("[SSO] lookup by oxide_id failed: %v", err)
		return nil, http.StatusInternalServerError, "database error"
	}

	if user, err := h.userRepo.GetUserByEmail(ctx, record.Email); err == nil {
		if err := h.attachSSOIdentity(ctx, user, record); err != nil {
			return nil, http.StatusConflict, "oxide account is already linked to another account"
		}
		return user, 0, ""
	} else if !errors.Is(err, postgres.ErrUserNotFound) {
		log.Printf("[SSO] lookup by email failed: %v", err)
		return nil, http.StatusInternalServerError, "database error"
	}

	// First SSO sign-in for this person: create the local account with an
	// unusable random password (the SSO token is the credential), then link.
	randomPass, _ := generateToken()
	hash, err := auth.HashPassword(randomPass)
	if err != nil {
		return nil, http.StatusInternalServerError, "failed to create account"
	}
	username := record.Name
	if username == "" {
		username = strings.Split(record.Email, "@")[0]
	}
	user, err := h.userRepo.CreateUser(ctx, record.Email, hash, username)
	if err != nil {
		return nil, http.StatusInternalServerError, "failed to create account"
	}
	if err := h.userRepo.LinkOxideID(ctx, user.ID, record.ID); err != nil {
		return nil, http.StatusInternalServerError, "failed to link oxide sso account"
	}
	oid := record.ID
	user.OxideID = &oid
	h.syncSSOProfile(ctx, user, record)
	return user, 0, ""
}

// attachSSOIdentity links the PocketBase id to an existing local account,
// refusing to steal an identity already linked elsewhere.
func (h *AuthHandler) attachSSOIdentity(ctx context.Context, user *domain.User, record *ssoRecord) error {
	if user.OxideID != nil && *user.OxideID == record.ID {
		h.syncSSOProfile(ctx, user, record)
		return nil
	}
	if other, err := h.userRepo.GetUserByOxideID(ctx, record.ID); err == nil && other.ID != user.ID {
		return postgres.ErrOxideTaken
	}
	if err := h.userRepo.LinkOxideID(ctx, user.ID, record.ID); err != nil {
		return err
	}
	oid := record.ID
	user.OxideID = &oid
	h.syncSSOProfile(ctx, user, record)
	return nil
}

// syncSSOProfile applies what PocketBase just asserted about this user:
// a verified PocketBase email verifies the local row (the same checked write
// GoogleAuth makes, so RequireVerifiedEmail cannot 403 a user the API just
// signed in), an empty avatar is filled from the SSO profile, and a
// PocketBase telegram_id is linked when the local account has none yet.
func (h *AuthHandler) syncSSOProfile(ctx context.Context, user *domain.User, record *ssoRecord) {
	if record.Verified && !user.IsVerified {
		if err := h.userRepo.MarkEmailVerified(ctx, user.ID); err != nil {
			log.Printf("[SSO] failed to record verification for %s: %v", user.ID, err)
		} else {
			user.IsVerified = true
		}
	}
	if user.AvatarURL == "" && record.Avatar != "" {
		avatarURL := fmt.Sprintf("%s/api/files/users/%s/%s", h.ssoURL, record.ID, record.Avatar)
		if updated, err := h.userRepo.UpdateProfile(ctx, user.ID, "", "", avatarURL); err == nil && updated != nil {
			user.AvatarURL = updated.AvatarURL
		}
	}
	if user.TelegramID == nil && record.TelegramID != "" {
		if tgID, err := strconv.ParseInt(strings.TrimSpace(record.TelegramID), 10, 64); err == nil && tgID != 0 {
			if err := h.userRepo.LinkTelegram(ctx, user.ID, tgID); err == nil {
				user.TelegramID = &tgID
			}
		}
	}
}
