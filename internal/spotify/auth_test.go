package spotify

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNewPKCEChallengeMatchesVerifier(t *testing.T) {
	p, err := NewPKCE()
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(p.Verifier))
	if got := base64.RawURLEncoding.EncodeToString(sum[:]); got != p.Challenge {
		t.Fatalf("challenge %q does not match verifier", p.Challenge)
	}
	if len(p.Verifier) < 43 || len(p.Verifier) > 128 {
		t.Fatalf("verifier length %d outside 43..128", len(p.Verifier))
	}
	if p.State == "" {
		t.Fatal("empty state")
	}
}

func TestAuthURL(t *testing.T) {
	c := New()
	p := PKCE{Verifier: "v", Challenge: "ch", State: "st"}
	u, err := url.Parse(c.AuthURL("cid", "http://127.0.0.1:8080/callback", p))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	want := map[string]string{
		"client_id": "cid", "response_type": "code", "redirect_uri": "http://127.0.0.1:8080/callback",
		"scope": Scopes, "state": "st", "code_challenge_method": "S256", "code_challenge": "ch",
	}
	for k, v := range want {
		if q.Get(k) != v {
			t.Errorf("%s = %q, want %q", k, q.Get(k), v)
		}
	}
}

func TestParseRedirect(t *testing.T) {
	tests := []struct {
		name, in, wantCode, wantErr string
	}{
		{"full url", "http://127.0.0.1:8080/callback?code=abc&state=st", "abc", ""},
		{"whitespace", "  http://127.0.0.1:8080/callback?code=abc&state=st \n", "abc", ""},
		{"query only", "code=abc&state=st", "abc", ""},
		{"query with ?", "?code=abc&state=st", "abc", ""},
		{"wrong state", "http://127.0.0.1:8080/callback?code=abc&state=other", "", "state does not match"},
		{"missing state", "http://127.0.0.1:8080/callback?code=abc", "", "state does not match"},
		{"denied", "http://127.0.0.1:8080/callback?error=access_denied&state=st", "", "access_denied"},
		{"no code", "http://127.0.0.1:8080/callback", "", "no code"},
		{"empty", "", "", "nothing pasted"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, err := ParseRedirect(tt.in, "st")
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || code != tt.wantCode {
				t.Fatalf("got (%q, %v), want %q", code, err, tt.wantCode)
			}
		})
	}
}

// fakeAccounts serves /api/token and records the last form it received.
func fakeAccounts(t *testing.T, handler func(form url.Values) (int, string)) (*Client, *url.Values) {
	t.Helper()
	var last url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/token" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		last = r.PostForm
		status, body := handler(r.PostForm)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	return &Client{HTTP: srv.Client(), AccountsBase: srv.URL, APIBase: srv.URL, Now: func() time.Time { return now }}, &last
}

func TestExchange(t *testing.T) {
	c, last := fakeAccounts(t, func(url.Values) (int, string) {
		return 200, `{"access_token":"at","refresh_token":"rt","expires_in":3600,"scope":"user-read-recently-played"}`
	})
	tok, err := c.Exchange(context.Background(), "cid", "http://r", "code1", "ver1")
	if err != nil {
		t.Fatal(err)
	}
	if tok.AccessToken != "at" || tok.RefreshToken != "rt" || tok.ClientID != "cid" {
		t.Fatalf("unexpected token %+v", tok)
	}
	if want := c.Now().Add(time.Hour); !tok.ExpiresAt.Equal(want) {
		t.Fatalf("ExpiresAt = %v, want %v", tok.ExpiresAt, want)
	}
	f := *last
	if f.Get("grant_type") != "authorization_code" || f.Get("code") != "code1" || f.Get("code_verifier") != "ver1" ||
		f.Get("client_id") != "cid" || f.Get("redirect_uri") != "http://r" {
		t.Fatalf("unexpected form %v", f)
	}
	if f.Has("client_secret") {
		t.Fatal("client secret must never be sent")
	}
}

func TestExchangeError(t *testing.T) {
	c, _ := fakeAccounts(t, func(url.Values) (int, string) {
		return 400, `{"error":"invalid_grant","error_description":"Invalid authorization code"}`
	})
	_, err := c.Exchange(context.Background(), "cid", "http://r", "bad", "v")
	if err == nil || !strings.Contains(err.Error(), "Invalid authorization code") {
		t.Fatalf("err = %v", err)
	}
}

func TestRefreshKeepsOrRotatesRefreshToken(t *testing.T) {
	body := `{"access_token":"at2","expires_in":3600}`
	c, last := fakeAccounts(t, func(url.Values) (int, string) { return 200, body })

	tok := &Token{ClientID: "cid", AccessToken: "old", RefreshToken: "rt1"}
	if err := c.Refresh(context.Background(), tok); err != nil {
		t.Fatal(err)
	}
	if tok.AccessToken != "at2" || tok.RefreshToken != "rt1" {
		t.Fatalf("after refresh without rotation: %+v", tok)
	}
	if (*last).Get("grant_type") != "refresh_token" || (*last).Get("refresh_token") != "rt1" {
		t.Fatalf("unexpected form %v", *last)
	}

	body = `{"access_token":"at3","refresh_token":"rt2","expires_in":3600}`
	if err := c.Refresh(context.Background(), tok); err != nil {
		t.Fatal(err)
	}
	if tok.AccessToken != "at3" || tok.RefreshToken != "rt2" {
		t.Fatalf("after refresh with rotation: %+v", tok)
	}
}

func TestTokenExpired(t *testing.T) {
	now := time.Now()
	if !(&Token{AccessToken: "a", ExpiresAt: now.Add(30 * time.Second)}).Expired(now) {
		t.Error("token expiring in 30s should count as expired")
	}
	if (&Token{AccessToken: "a", ExpiresAt: now.Add(time.Hour)}).Expired(now) {
		t.Error("token valid for an hour should not be expired")
	}
}

func TestSaveAndLoadToken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token.json")
	if _, err := LoadToken(path); err != ErrNotLoggedIn {
		t.Fatalf("LoadToken on missing file: %v", err)
	}
	in := &Token{ClientID: "cid", AccessToken: "at", RefreshToken: "rt", ExpiresAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	if err := SaveToken(path, in); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := st.Mode().Perm(); perm != 0o600 {
		t.Fatalf("token file mode %o, want 600", perm)
	}
	out, err := LoadToken(path)
	if err != nil {
		t.Fatal(err)
	}
	if *out != *in {
		t.Fatalf("round trip: got %+v want %+v", out, in)
	}
}
