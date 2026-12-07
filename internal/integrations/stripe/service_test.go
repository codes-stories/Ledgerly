package stripe

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	stripego "github.com/stripe/stripe-go/v87"
	"github.com/stripe/stripe-go/v87/webhook"
)

func TestProcessWebhookRejectsBadSignature(t *testing.T) {
	service := &Service{webhookSecret: "whsec_test_only"}
	err := service.ProcessWebhook(context.Background(), []byte(`{"id":"evt_test","type":"payment_intent.succeeded","data":{"object":{}}}`), "invalid")
	if !errors.Is(err, ErrSignature) {
		t.Fatalf("expected ErrSignature, got %v", err)
	}
}

func TestStripeClientRequiresTestModeKey(t *testing.T) {
	if got := New(nil, "sk_live_never_use", "whsec_test").gateway; got != nil {
		t.Fatal("live Stripe secret must not configure the sandbox integration")
	}
	if got := New(nil, "sk_test_example", "whsec_test").gateway; got == nil {
		t.Fatal("Stripe test secret should configure the sandbox integration")
	}
}

func signedSuccessEvent(t *testing.T, eventID, paymentID, fundingID, accountID string, amount int64, secret string) ([]byte, string) {
	t.Helper()
	payload, err := json.Marshal(map[string]any{
		"id": eventID, "object": "event", "api_version": stripego.APIVersion, "created": time.Now().Unix(), "livemode": false,
		"type": string(stripego.EventTypePaymentIntentSucceeded),
		"data": map[string]any{"object": map[string]any{
			"id": paymentID, "object": "payment_intent", "amount": amount, "amount_received": amount, "currency": "usd", "status": "succeeded",
			"metadata": map[string]string{"ledgerly_funding_intent_id": fundingID, "ledgerly_account_id": accountID},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	signed := webhook.GenerateTestSignedPayload(&webhook.UnsignedPayload{Payload: payload, Secret: secret})
	return payload, signed.Header
}

func signedFailureEvent(t *testing.T, eventID, paymentID, fundingID, accountID string, amount int64, secret string) ([]byte, string) {
	t.Helper()
	payload, err := json.Marshal(map[string]any{
		"id": eventID, "object": "event", "api_version": stripego.APIVersion, "created": time.Now().Unix(), "livemode": false,
		"type": string(stripego.EventTypePaymentIntentPaymentFailed),
		"data": map[string]any{"object": map[string]any{
			"id": paymentID, "object": "payment_intent", "amount": amount, "amount_received": 0, "currency": "usd", "status": "requires_payment_method",
			"metadata": map[string]string{"ledgerly_funding_intent_id": fundingID, "ledgerly_account_id": accountID},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	signed := webhook.GenerateTestSignedPayload(&webhook.UnsignedPayload{Payload: payload, Secret: secret})
	return payload, signed.Header
}
