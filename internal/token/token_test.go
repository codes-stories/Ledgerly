package token

import (
	"testing"
	"time"
)

func TestIssueAndParseToken(t *testing.T) {
	issued, err := IssueToken("user-123", "ops", "a-local-test-secret-with-at-least-32-bytes", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := ParseToken(issued, "a-local-test-secret-with-at-least-32-bytes")
	if err != nil {
		t.Fatal(err)
	}
	if claims.UserID != "user-123" || claims.Role != "ops" {
		t.Fatalf("unexpected claims: user=%q role=%q", claims.UserID, claims.Role)
	}
	if _, err := ParseToken(issued, "wrong-secret"); err == nil {
		t.Fatal("expected invalid signature to be rejected")
	}
}

func TestParseRejectsExpiredToken(t *testing.T) {
	issued, err := IssueToken("user-123", "owner", "a-local-test-secret-with-at-least-32-bytes", -time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseToken(issued, "a-local-test-secret-with-at-least-32-bytes"); err == nil {
		t.Fatal("expected expired token to be rejected")
	}
}
