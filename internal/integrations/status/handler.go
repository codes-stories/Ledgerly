package status

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
)

// Handler reports provider readiness without exposing credentials or secret values.
func Handler(stripeSecret, stripeWebhook, plaidClientID, plaidSecret, plaidEncryptionKey string) http.HandlerFunc {
	decodedKey, keyErr := base64.StdEncoding.DecodeString(strings.TrimSpace(plaidEncryptionKey))
	plaidKeyValid := keyErr == nil && len(decodedKey) == 32
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"stripe": map[string]bool{"secret_key": strings.HasPrefix(strings.TrimSpace(stripeSecret), "sk_test_"), "webhook_secret": strings.TrimSpace(stripeWebhook) != ""},
			"plaid":  map[string]bool{"client_id": strings.TrimSpace(plaidClientID) != "", "secret": strings.TrimSpace(plaidSecret) != "", "encryption_key": plaidKeyValid},
		})
	}
}
