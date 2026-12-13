package adminauthhttp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dujiao-next/internal/platform/http/response"
	"github.com/gin-gonic/gin"
)

type challengeAuthStub struct{ AuthService }

func (challengeAuthStub) ParseChallengeToken(string) (*ChallengeClaims, error) {
	return &ChallengeClaims{AdminID: 1, JTI: "sample"}, nil
}

type challengeStoreStub struct {
	ChallengeStore
	err error
}

func (s challengeStoreStub) Claim(context.Context, string) (string, error) { return "", s.err }

// An unavailable or consumed challenge must stop before spending a recovery
// code. The embedded stubs panic if either verification or login is reached.
func TestAdminChallengeRequiredBeforeRecoveryCode(t *testing.T) {
	for _, tc := range []struct {
		name  string
		store ChallengeStore
		want  int
	}{
		{"missing", nil, response.CodeInternal},
		{"unavailable", challengeStoreStub{err: errors.New("unavailable")}, response.CodeInternal},
		{"consumed", challengeStoreStub{}, response.CodeUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler := NewAdmin2FAHandler(struct{ TOTPService }{}, challengeAuthStub{}, tc.store, nil)
			out := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(out)
			c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"challenge_token":"sample","recovery_code":"example"}`))
			handler.Verify2FA(c)
			var got response.Response
			if err := json.Unmarshal(out.Body.Bytes(), &got); err != nil || got.StatusCode != tc.want {
				t.Fatalf("unexpected response %s, error=%v", out.Body, err)
			}
		})
	}
}
