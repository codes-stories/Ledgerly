package middleware

import (
	"context"
	"net/http"
	"strings"

	"github.com/your-github-username/ledgerly/internal/token"
)

type key string

const userKey key = "user_id"
const roleKey key = "role"

func Auth(secret string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := r.Header.Get("Authorization")
			if !strings.HasPrefix(h, "Bearer ") {
				http.Error(w, `{"error":"missing bearer token"}`, 401)
				return
			}
			c, e := token.ParseToken(strings.TrimPrefix(h, "Bearer "), secret)
			if e != nil {
				http.Error(w, `{"error":"invalid or expired token"}`, 401)
				return
			}
			ctx := context.WithValue(r.Context(), userKey, c.UserID)
			ctx = context.WithValue(ctx, roleKey, c.Role)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
func UserID(ctx context.Context) (string, bool) { v, ok := ctx.Value(userKey).(string); return v, ok }
func HasRole(ctx context.Context, role string) bool {
	v, _ := ctx.Value(roleKey).(string)
	return v == role
}

func RequireRole(role string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if got, _ := r.Context().Value(roleKey).(string); got != role {
				http.Error(w, `{"error":"forbidden"}`, http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
