// Package simplefin talks to the SimpleFIN Bridge protocol:
// https://www.simplefin.org/protocol.html
//
// A one-time setup token (base64 of a claim URL) is exchanged for a
// long-lived access URL that carries basic-auth credentials.
package simplefin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var httpClient = &http.Client{Timeout: 60 * time.Second}

// Claim exchanges a setup token for an access URL. A setup token works once.
func Claim(ctx context.Context, setupToken string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(setupToken))
	if err != nil {
		return "", fmt.Errorf("setup token is not valid base64: %w", err)
	}
	claimURL := strings.TrimSpace(string(raw))
	if u, err := url.ParseRequestURI(claimURL); err != nil || u.Scheme != "https" || u.Host == "" {
		return "", fmt.Errorf("setup token does not decode to an https URL")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, claimURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Length", "0")
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("claim setup token: %w", withoutURL(err))
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("claim setup token: %s (a setup token can only be claimed once)", resp.Status)
	}
	accessURL := strings.TrimSpace(string(body))
	if _, err := parseAccessURL(accessURL); err != nil {
		return "", err
	}
	return accessURL, nil
}

// withoutURL drops the URL net/http puts in its errors: a claim URL is a
// credential and must not reach the logs.
func withoutURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// parseAccessURL insists on https, since the URL carries a password.
func parseAccessURL(s string) (*url.URL, error) {
	u, err := url.Parse(s)
	if err != nil || u.User == nil || u.Host == "" {
		return nil, errors.New("access URL is malformed")
	}
	if u.Scheme != "https" {
		return nil, errors.New("access URL must use https")
	}
	return u, nil
}

type Org struct {
	Name   string `json:"name"`
	Domain string `json:"domain"`
}

type Transaction struct {
	ID          string `json:"id"`
	Posted      int64  `json:"posted"`
	Amount      string `json:"amount"`
	Description string `json:"description"`
	Payee       string `json:"payee"`
	Pending     bool   `json:"pending"`
}

type Account struct {
	ID               string        `json:"id"`
	Name             string        `json:"name"`
	Currency         string        `json:"currency"`
	Balance          string        `json:"balance"`
	AvailableBalance string        `json:"available-balance"`
	BalanceDate      int64         `json:"balance-date"`
	Org              Org           `json:"org"`
	Transactions     []Transaction `json:"transactions"`
}

type AccountSet struct {
	Errors   []string  `json:"errors"`
	Accounts []Account `json:"accounts"`
}

// Fetch returns all accounts with transactions posted since start.
func Fetch(ctx context.Context, accessURL string, start time.Time) (*AccountSet, error) {
	u, err := parseAccessURL(accessURL)
	if err != nil {
		return nil, err
	}
	user := u.User.Username()
	pass, _ := u.User.Password()
	u.User = nil
	u.Path = strings.TrimSuffix(u.Path, "/") + "/accounts"
	q := u.Query()
	q.Set("start-date", strconv.FormatInt(start.Unix(), 10))
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(user, pass)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch accounts: %w", withoutURL(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("SimpleFIN rejected the access URL (403): it may have been revoked; create a new setup token")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch accounts: %s", resp.Status)
	}
	var set AccountSet
	if err := json.NewDecoder(resp.Body).Decode(&set); err != nil {
		return nil, fmt.Errorf("decode accounts: %w", err)
	}
	return &set, nil
}

// Cents parses a SimpleFIN decimal string ("-12.34") into integer cents,
// rounding half away from zero.
func Cents(amount string) (int64, error) {
	if strings.TrimSpace(amount) == "" {
		return 0, nil
	}
	r, ok := new(big.Rat).SetString(strings.TrimSpace(amount))
	if !ok {
		return 0, fmt.Errorf("bad amount %q", amount)
	}
	r.Mul(r, big.NewRat(100, 1))
	num, den := r.Num(), r.Denom()
	q, m := new(big.Int).QuoRem(num, den, new(big.Int))
	// Round half away from zero.
	if new(big.Int).Mul(new(big.Int).Abs(m), big.NewInt(2)).Cmp(den) >= 0 {
		if num.Sign() < 0 {
			q.Sub(q, big.NewInt(1))
		} else {
			q.Add(q, big.NewInt(1))
		}
	}
	return q.Int64(), nil
}
