package plaid

import (
	"context"
	"fmt"

	plaidapi "github.com/plaid/plaid-go/v51/legacy"
	"github.com/shopspring/decimal"
)

type BankAccount struct {
	ProviderID string
	Name       string
	Official   string
	Mask       string
	Type       string
	Subtype    string
	Currency   string
}

type BankTransaction struct {
	ProviderID string
	AccountID  string
	Amount     decimal.Decimal
	Currency   string
	Name       string
	Merchant   string
	Date       string
	Pending    bool
}

type RemovedTransaction struct {
	ProviderID string
	AccountID  string
}

type SyncPage struct {
	Added    []BankTransaction
	Modified []BankTransaction
	Removed  []RemovedTransaction
	Next     string
	HasMore  bool
}

type ExchangeResult struct {
	ItemID      string
	AccessToken string
	Accounts    []BankAccount
}

type Provider interface {
	CreateLinkToken(context.Context, string, string) (string, error)
	ExchangePublicToken(context.Context, string) (ExchangeResult, error)
	SyncTransactions(context.Context, string, string) (SyncPage, error)
}

type SDKProvider struct{ client *plaidapi.APIClient }

func NewSDKProvider(clientID, secret string) *SDKProvider {
	cfg := plaidapi.NewConfiguration()
	cfg.AddDefaultHeader("PLAID-CLIENT-ID", clientID)
	cfg.AddDefaultHeader("PLAID-SECRET", secret)
	cfg.UseEnvironment(plaidapi.Sandbox)
	return &SDKProvider{client: plaidapi.NewAPIClient(cfg)}
}

func (p *SDKProvider) CreateLinkToken(ctx context.Context, userID, webhookURL string) (string, error) {
	request := plaidapi.NewLinkTokenCreateRequest("Ledgerly Sandbox", "en", []plaidapi.CountryCode{plaidapi.COUNTRYCODE_US})
	request.SetUser(*plaidapi.NewLinkTokenCreateRequestUser(userID))
	request.SetProducts([]plaidapi.Products{plaidapi.PRODUCTS_TRANSACTIONS})
	if webhookURL != "" {
		request.SetWebhook(webhookURL)
	}
	response, _, err := p.client.PlaidApi.LinkTokenCreate(ctx).LinkTokenCreateRequest(*request).Execute()
	if err != nil {
		return "", fmt.Errorf("Plaid link token create: %w", err)
	}
	return response.GetLinkToken(), nil
}

func (p *SDKProvider) ExchangePublicToken(ctx context.Context, publicToken string) (ExchangeResult, error) {
	response, _, err := p.client.PlaidApi.ItemPublicTokenExchange(ctx).ItemPublicTokenExchangeRequest(*plaidapi.NewItemPublicTokenExchangeRequest(publicToken)).Execute()
	if err != nil {
		return ExchangeResult{}, fmt.Errorf("Plaid public token exchange: %w", err)
	}
	accountsResponse, _, err := p.client.PlaidApi.AccountsGet(ctx).AccountsGetRequest(*plaidapi.NewAccountsGetRequest(response.GetAccessToken())).Execute()
	if err != nil {
		return ExchangeResult{}, fmt.Errorf("Plaid accounts get: %w", err)
	}
	out := ExchangeResult{ItemID: response.GetItemId(), AccessToken: response.GetAccessToken()}
	for _, account := range accountsResponse.GetAccounts() {
		balances := account.GetBalances()
		currency := balances.GetIsoCurrencyCode()
		if currency == "" {
			currency = "USD"
		}
		out.Accounts = append(out.Accounts, BankAccount{ProviderID: account.GetAccountId(), Name: account.GetName(), Official: account.GetOfficialName(), Mask: account.GetMask(), Type: string(account.GetType()), Subtype: string(account.GetSubtype()), Currency: currency})
	}
	return out, nil
}

func (p *SDKProvider) SyncTransactions(ctx context.Context, accessToken, cursor string) (SyncPage, error) {
	request := plaidapi.NewTransactionsSyncRequest(accessToken)
	if cursor != "" {
		request.SetCursor(cursor)
	}
	response, _, err := p.client.PlaidApi.TransactionsSync(ctx).TransactionsSyncRequest(*request).Execute()
	if err != nil {
		return SyncPage{}, fmt.Errorf("Plaid transactions sync: %w", err)
	}
	out := SyncPage{Next: response.GetNextCursor(), HasMore: response.GetHasMore()}
	for _, item := range response.GetAdded() {
		out.Added = append(out.Added, mapTransaction(item))
	}
	for _, item := range response.GetModified() {
		out.Modified = append(out.Modified, mapTransaction(item))
	}
	for _, item := range response.GetRemoved() {
		out.Removed = append(out.Removed, RemovedTransaction{ProviderID: item.GetTransactionId(), AccountID: item.GetAccountId()})
	}
	return out, nil
}

func mapTransaction(item plaidapi.Transaction) BankTransaction {
	currency := item.GetIsoCurrencyCode()
	if currency == "" {
		currency = "USD"
	}
	// Plaid's generated SDK exposes Amount as float64; convert once at the API boundary,
	// then keep it decimal through validation and persistence.
	return BankTransaction{ProviderID: item.GetTransactionId(), AccountID: item.GetAccountId(), Amount: decimal.NewFromFloat(item.GetAmount()), Currency: currency, Name: item.GetName(), Merchant: item.GetMerchantName(), Date: item.GetDate(), Pending: item.GetPending()}
}
