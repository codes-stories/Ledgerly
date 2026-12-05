package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/your-github-username/ledgerly/internal/token"
)

func TestAuthAndRoleAuthorization(t *testing.T) {
	const secret = "test-signing-secret-with-enough-entropy"
	ownerToken, err := token.IssueToken("owner-123", "owner", secret, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	opsToken, err := token.IssueToken("ops-123", "ops", secret, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	route := Auth(secret)(RequireRole("ops")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, ok := UserID(r.Context()); !ok || user != "ops-123" {
			t.Errorf("unexpected authenticated user %q", user)
		}
		w.WriteHeader(http.StatusNoContent)
	})))
	for _, tc := range []struct {
		name, authorization string
		want                int
	}{
		{"missing credentials", "", http.StatusUnauthorized},
		{"owner cannot enter operations routes", "Bearer " + ownerToken, http.StatusForbidden},
		{"operations reviewer allowed", "Bearer " + opsToken, http.StatusNoContent},
		{"invalid token rejected", "Bearer invalid", http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/ops/overview", nil)
			if tc.authorization != "" {
				req.Header.Set("Authorization", tc.authorization)
			}
			res := httptest.NewRecorder()
			route.ServeHTTP(res, req)
			if res.Code != tc.want {
				t.Fatalf("expected %d, got %d", tc.want, res.Code)
			}
		})
	}
}
