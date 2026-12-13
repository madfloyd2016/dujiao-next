package adminuserhttp

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"

	"github.com/dujiao-next/internal/platform/http/response"
	"github.com/gin-gonic/gin"
)

type oauthIdentityUnbinderStub struct {
	googleErr    error
	googleUserID uint
}

func (s *oauthIdentityUnbinderStub) UnbindTelegram(uint) error {
	return nil
}

func (s *oauthIdentityUnbinderStub) UnbindGoogle(userID uint) error {
	s.googleUserID = userID
	return s.googleErr
}

func TestUnbindAdminUserGoogle(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		name        string
		id          string
		serviceErr  error
		wantCode    int
		wantMessage string
		wantUserID  uint
	}{
		{name: "success", id: "42", wantCode: response.CodeOK, wantMessage: "success", wantUserID: 42},
		{name: "invalid user id", id: "bad", wantCode: response.CodeBadRequest, wantMessage: "Invalid user ID"},
		{name: "user not found", id: "42", serviceErr: ErrNotFound, wantCode: response.CodeNotFound, wantMessage: "User not found", wantUserID: 42},
		{name: "user disabled", id: "42", serviceErr: ErrUserDisabled, wantCode: response.CodeBadRequest, wantMessage: "Account disabled", wantUserID: 42},
		{name: "google not bound", id: "42", serviceErr: ErrUserOAuthNotBound, wantCode: response.CodeBadRequest, wantMessage: "Current account is not bound to Google", wantUserID: 42},
		{name: "would lock account", id: "42", serviceErr: ErrGoogleUnbindLocked, wantCode: response.CodeBadRequest, wantMessage: "Set a local password or bind another usable login method before unbinding Google", wantUserID: 42},
		{name: "unexpected failure", id: "42", serviceErr: errors.New("database unavailable"), wantCode: response.CodeInternal, wantMessage: "Failed to update user profile", wantUserID: 42},
	}

	for _, item := range tests {
		t.Run(item.name, func(t *testing.T) {
			unbinder := &oauthIdentityUnbinderStub{googleErr: item.serviceErr}
			handler := &AdminHandler{oauthUnbinder: unbinder}
			router := gin.New()
			RegisterAdminRoutes(router.Group("/admin"), handler)
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodDelete, "/admin/users/"+item.id+"/oauth/google", nil)
			request.Header.Set("Accept-Language", "en-US")

			router.ServeHTTP(recorder, request)

			if recorder.Code != http.StatusOK {
				t.Fatalf("http status = %d, want %d", recorder.Code, http.StatusOK)
			}
			var body response.Response
			if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if body.StatusCode != item.wantCode {
				t.Fatalf("status_code = %d, want %d; body=%s", body.StatusCode, item.wantCode, recorder.Body.String())
			}
			if body.Msg != item.wantMessage {
				t.Fatalf("msg = %q, want %q", body.Msg, item.wantMessage)
			}
			if unbinder.googleUserID != item.wantUserID {
				t.Fatalf("UnbindGoogle userID = %d, want %d", unbinder.googleUserID, item.wantUserID)
			}
		})
	}
}

type updateUserDirectoryStub struct {
	UserDirectory
	saved *userdomain.User
}

func (s *updateUserDirectoryStub) GetByID(id uint) (*userdomain.User, error) {
	return &userdomain.User{ID: id, Email: "original@example.org"}, nil
}

func (s *updateUserDirectoryStub) GetByEmail(string) (*userdomain.User, error) { return nil, nil }
func (s *updateUserDirectoryStub) NormalizeEmail(email string) (string, error) {
	return strings.ToLower(email), nil
}
func (s *updateUserDirectoryStub) Update(user *userdomain.User) error { s.saved = user; return nil }

func TestCustomerProfileEditingSeparatesCredentials(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name, body string
		super      bool
		want       int
	}{
		{"ordinary support edit", `{"admin_note":"reviewed","email":"ORIGINAL@example.org","email_verified":false,"password":""}`, false, response.CodeOK},
		{"support password change", `{"password":"example-only","admin_note":"reviewed"}`, false, response.CodeForbidden},
		{"support email change", `{"email":"replacement@example.org"}`, false, response.CodeForbidden},
		{"support email verification", `{"email_verified":true,"admin_note":"reviewed"}`, false, response.CodeForbidden},
		{"super email change", `{"email":"replacement@example.org"}`, true, response.CodeOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			directory := &updateUserDirectoryStub{}
			handler := &AdminHandler{users: directory, emails: directory}
			router := gin.New()
			router.PUT("/users/:id", func(c *gin.Context) { c.Set("admin_is_super", tc.super) }, handler.UpdateAdminUser)
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPut, "/users/15", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(rec, req)
			var result response.Response
			if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if result.StatusCode != tc.want || (directory.saved != nil) != (tc.want == response.CodeOK) {
				t.Fatalf("status code %d, want %d, saved=%t", result.StatusCode, tc.want, directory.saved != nil)
			}
			if tc.super && (directory.saved.TokenVersion != 1 || directory.saved.TokenInvalidBefore == nil) {
				t.Fatal("changing the email must revoke existing sessions")
			}
		})
	}
}
