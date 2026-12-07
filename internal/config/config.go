package config

import (
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/joho/godotenv"
)

type Config struct {
	AppEnv, Port, DatabaseURL, JWTSecret, WebOrigin                 string
	StripeSecretKey, StripeWebhookSecret                            string
	PlaidClientID, PlaidSecret, PlaidEncryptionKey, PlaidWebhookURL string
	DBMaxConns, DBMinConns                                          int32
	DBMaxConnLifetime, DBHealthTimeout                              time.Duration
	ReconciliationToleranceCents, ReconciliationToleranceDays       int64
}

func Load() (Config, error) {
	_ = godotenv.Load()
	c := Config{AppEnv: get("APP_ENV", "development"), Port: get("PORT", "8080"), DatabaseURL: os.Getenv("DATABASE_URL"), JWTSecret: os.Getenv("JWT_SECRET"), WebOrigin: get("WEB_ORIGIN", "http://localhost:3000"), StripeSecretKey: os.Getenv("STRIPE_SECRET_KEY"), StripeWebhookSecret: os.Getenv("STRIPE_WEBHOOK_SECRET"), PlaidClientID: os.Getenv("PLAID_CLIENT_ID"), PlaidSecret: os.Getenv("PLAID_SECRET"), PlaidEncryptionKey: os.Getenv("PLAID_ENCRYPTION_KEY"), PlaidWebhookURL: os.Getenv("PLAID_WEBHOOK_URL"), DBMaxConns: 10, DBMinConns: 2, DBMaxConnLifetime: 30 * time.Minute, DBHealthTimeout: 3 * time.Second}
	if c.DatabaseURL == "" {
		return c, fmt.Errorf("DATABASE_URL is required")
	}
	if len(c.JWTSecret) < 32 {
		return c, fmt.Errorf("JWT_SECRET must be at least 32 characters")
	}
	var e error
	if c.DBMaxConns, e = intEnv("DB_MAX_CONNS", c.DBMaxConns); e != nil {
		return c, e
	}
	if c.DBMinConns, e = intEnv("DB_MIN_CONNS", c.DBMinConns); e != nil {
		return c, e
	}
	if c.DBMaxConnLifetime, e = durEnv("DB_MAX_CONN_LIFETIME", c.DBMaxConnLifetime); e != nil {
		return c, e
	}
	if c.DBHealthTimeout, e = durEnv("DB_HEALTH_TIMEOUT", c.DBHealthTimeout); e != nil {
		return c, e
	}
	if c.DBMaxConns < 1 || c.DBMinConns < 0 || c.DBMinConns > c.DBMaxConns {
		return c, fmt.Errorf("invalid database pool limits")
	}
	var ie error
	if c.ReconciliationToleranceCents, ie = int64Env("RECONCILIATION_TOLERANCE_CENTS", 1); ie != nil {
		return c, ie
	}
	if c.ReconciliationToleranceDays, ie = int64Env("RECONCILIATION_TOLERANCE_DAYS", 1); ie != nil {
		return c, ie
	}
	if c.ReconciliationToleranceCents < 0 || c.ReconciliationToleranceCents > 100 {
		return c, fmt.Errorf("RECONCILIATION_TOLERANCE_CENTS must be between 0 and 100")
	}
	if c.ReconciliationToleranceDays < 0 || c.ReconciliationToleranceDays > 30 {
		return c, fmt.Errorf("RECONCILIATION_TOLERANCE_DAYS must be between 0 and 30")
	}
	return c, nil
}
func get(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
func intEnv(k string, d int32) (int32, error) {
	v := os.Getenv(k)
	if v == "" {
		return d, nil
	}
	n, e := strconv.ParseInt(v, 10, 32)
	if e != nil {
		return 0, fmt.Errorf("%s: %w", k, e)
	}
	return int32(n), nil
}
func int64Env(k string, d int64) (int64, error) {
	v := os.Getenv(k)
	if v == "" {
		return d, nil
	}
	n, e := strconv.ParseInt(v, 10, 64)
	if e != nil {
		return 0, fmt.Errorf("%s: %w", k, e)
	}
	return n, nil
}
func durEnv(k string, d time.Duration) (time.Duration, error) {
	v := os.Getenv(k)
	if v == "" {
		return d, nil
	}
	n, e := time.ParseDuration(v)
	if e != nil {
		return 0, fmt.Errorf("%s: %w", k, e)
	}
	return n, nil
}
