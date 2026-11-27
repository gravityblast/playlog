// Package spotify is a minimal client for the parts of the Spotify Web API playlog uses.
package spotify

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Scopes requested at login. playlog only reads what you played.
const Scopes = "user-read-recently-played"

const (
	DefaultAccountsBase = "https://accounts.spotify.com"
	DefaultAPIBase      = "https://api.spotify.com/v1"
)

// Token is what playlog stores after login. It never contains the client secret:
// login uses PKCE, so only the client ID is needed.
type Token struct {
	ClientID     string    `json:"client_id"`
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	ExpiresAt    time.Time `json:"expires_at"`
	Scope        string    `json:"scope"`
}

// Expired reports whether the access token is expired or about to be.
func (t *Token) Expired(now time.Time) bool {
	return t.AccessToken == "" || now.Add(time.Minute).After(t.ExpiresAt)
}

// Client talks to Spotify. The zero value is not usable; use New.
type Client struct {
	HTTP         *http.Client
	AccountsBase string
	APIBase      string
	Now          func() time.Time
}

// New returns a client with the real Spotify endpoints.
func New() *Client {
	return &Client{
		HTTP:         &http.Client{Timeout: 30 * time.Second},
		AccountsBase: DefaultAccountsBase,
		APIBase:      DefaultAPIBase,
		Now:          time.Now,
	}
}

// PKCE holds the values for one login attempt.
type PKCE struct {
	Verifier  string
	Challenge string
	State     string
}

// NewPKCE generates a fresh code verifier, its S256 challenge and a random state.
func NewPKCE() (PKCE, error) {
	v, err := randomString(64)
	if err != nil {
		return PKCE{}, err
	}
	s, err := randomString(16)
	if err != nil {
		return PKCE{}, err
	}
	sum := sha256.Sum256([]byte(v))
	return PKCE{Verifier: v, Challenge: base64.RawURLEncoding.EncodeToString(sum[:]), State: s}, nil
}

func randomString(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// AuthURL is the page the user opens to approve access.
func (c *Client) AuthURL(clientID, redirectURI string, p PKCE) string {
	q := url.Values{
		"client_id":             {clientID},
		"response_type":         {"code"},
		"redirect_uri":          {redirectURI},
		"scope":                 {Scopes},
		"state":                 {p.State},
		"code_challenge_method": {"S256"},
		"code_challenge":        {p.Challenge},
	}
	return c.AccountsBase + "/authorize?" + q.Encode()
}

// ParseRedirect extracts the authorization code from the URL the browser was
// redirected to, and checks its state matches the one we sent.
func ParseRedirect(pasted, wantState string) (string, error) {
	pasted = strings.TrimSpace(pasted)
	if pasted == "" {
		return "", errors.New("nothing pasted")
	}
	u, err := url.Parse(pasted)
	if err != nil {
		return "", fmt.Errorf("not a valid URL: %w", err)
	}
	q := u.Query()
	if len(q) == 0 && !strings.Contains(pasted, "://") {
		// Accept just the query part, e.g. "code=...&state=...".
		if q, err = url.ParseQuery(strings.TrimPrefix(pasted, "?")); err != nil {
			return "", fmt.Errorf("not a valid URL: %w", err)
		}
	}
	if e := q.Get("error"); e != "" {
		return "", fmt.Errorf("Spotify returned an error: %s", e)
	}
	code := q.Get("code")
	if code == "" {
		return "", errors.New("no code found in the URL; paste the full address from the browser bar")
	}
	if q.Get("state") != wantState {
		return "", errors.New("state does not match this login attempt; run login again and paste the newest URL")
	}
	return code, nil
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	Scope        string `json:"scope"`
	Error        string `json:"error"`
	ErrorDesc    string `json:"error_description"`
}

// Exchange trades an authorization code for tokens.
func (c *Client) Exchange(ctx context.Context, clientID, redirectURI, code, verifier string) (*Token, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {clientID},
		"code_verifier": {verifier},
	}
	tr, err := c.postToken(ctx, form)
	if err != nil {
		return nil, err
	}
	if tr.RefreshToken == "" {
		return nil, errors.New("Spotify did not return a refresh token")
	}
	return &Token{
		ClientID:     clientID,
		AccessToken:  tr.AccessToken,
		RefreshToken: tr.RefreshToken,
		ExpiresAt:    c.Now().Add(time.Duration(tr.ExpiresIn) * time.Second),
		Scope:        tr.Scope,
	}, nil
}

// Refresh gets a new access token. Spotify may also rotate the refresh token,
// in which case the new one replaces the old one in t.
func (c *Client) Refresh(ctx context.Context, t *Token) error {
	if t.RefreshToken == "" {
		return errors.New("no refresh token; run playlog login")
	}
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {t.RefreshToken},
		"client_id":     {t.ClientID},
	}
	tr, err := c.postToken(ctx, form)
	if err != nil {
		return err
	}
	t.AccessToken = tr.AccessToken
	t.ExpiresAt = c.Now().Add(time.Duration(tr.ExpiresIn) * time.Second)
	if tr.RefreshToken != "" {
		t.RefreshToken = tr.RefreshToken
	}
	if tr.Scope != "" {
		t.Scope = tr.Scope
	}
	return nil
}

func (c *Client) postToken(ctx context.Context, form url.Values) (*tokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.AccountsBase+"/api/token", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var tr tokenResponse
	if err := json.Unmarshal(body, &tr); err != nil {
		return nil, fmt.Errorf("token endpoint: HTTP %d: unexpected response", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK || tr.AccessToken == "" {
		msg := tr.Error
		if tr.ErrorDesc != "" {
			msg += ": " + tr.ErrorDesc
		}
		return nil, fmt.Errorf("token endpoint: HTTP %d: %s", resp.StatusCode, msg)
	}
	return &tr, nil
}
