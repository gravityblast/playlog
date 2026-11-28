package cli

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gravityblast/playlog/internal/spotify"
)

// syncBuffer is a bytes.Buffer safe for one writer and concurrent readers.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// testEnv returns an env wired to a fake Spotify server and an in-memory output buffer.
func testEnv(t *testing.T, stdin io.Reader, vars map[string]string, srvURL string, hc *http.Client) (*env, *syncBuffer) {
	t.Helper()
	out := &syncBuffer{}
	e := &env{
		stdin:  stdin,
		stdout: out,
		stderr: out,
		getenv: func(k string) string { return vars[k] },
		newClient: func() *spotify.Client {
			return &spotify.Client{HTTP: hc, AccountsBase: srvURL, APIBase: srvURL, Now: time.Now}
		},
		version: "test",
	}
	return e, out
}

func TestLoginPasteFlow(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		if r.PostForm.Get("code") != "the-code" {
			w.WriteHeader(400)
			w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		w.Write([]byte(`{"access_token":"at","refresh_token":"rt","expires_in":3600}`))
	}))
	defer srv.Close()

	dir := t.TempDir()
	pr, pw := io.Pipe()
	e, out := testEnv(t, pr, map[string]string{"SPOTIFY_CLIENT_ID": "cid"}, srv.URL, srv.Client())

	done := make(chan error, 1)
	go func() {
		done <- e.run([]string{"login", "--data-dir", dir, "--redirect-uri", "http://127.0.0.1:8080/login/spotify"})
	}()

	// Wait for the auth URL, take its state, and paste back a redirect URL.
	var state string
	re := regexp.MustCompile(`state=([A-Za-z0-9_-]+)`)
	for i := 0; i < 200 && state == ""; i++ {
		time.Sleep(5 * time.Millisecond)
		if m := re.FindStringSubmatch(out.String()); m != nil {
			state = m[1]
		}
	}
	if state == "" {
		t.Fatalf("no auth URL printed:\n%s", out.String())
	}
	if !strings.Contains(out.String(), url.QueryEscape("http://127.0.0.1:8080/login/spotify")) {
		t.Fatalf("auth URL does not use the redirect URI flag:\n%s", out.String())
	}
	pw.Write([]byte("http://127.0.0.1:8080/login/spotify?code=the-code&state=" + state + "\n"))

	if err := <-done; err != nil {
		t.Fatalf("login: %v\n%s", err, out.String())
	}
	tok, err := spotify.LoadToken(filepath.Join(dir, "token.json"))
	if err != nil {
		t.Fatal(err)
	}
	if tok.RefreshToken != "rt" || tok.ClientID != "cid" {
		t.Fatalf("saved token %+v", tok)
	}
}

func TestLoginShowsRedirectURIAndSource(t *testing.T) {
	cases := []struct {
		name string
		args []string
		vars map[string]string
		want string
	}{
		{"default", nil, nil, "Redirect URI: " + DefaultRedirectURI + " (default)"},
		{"env", nil, map[string]string{"PLAYLOG_REDIRECT_URI": "http://127.0.0.1:9/x"}, "Redirect URI: http://127.0.0.1:9/x (from $PLAYLOG_REDIRECT_URI)"},
		{"flag", []string{"--redirect-uri", "http://127.0.0.1:7/y"}, map[string]string{"PLAYLOG_REDIRECT_URI": "http://127.0.0.1:9/x"}, "Redirect URI: http://127.0.0.1:7/y (from --redirect-uri)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			vars := map[string]string{"SPOTIFY_CLIENT_ID": "cid"}
			for k, v := range c.vars {
				vars[k] = v
			}
			// Empty stdin: login prints its instructions, then fails with "no URL pasted".
			e, out := testEnv(t, strings.NewReader(""), vars, "http://unused", http.DefaultClient)
			args := append([]string{"login", "--data-dir", t.TempDir()}, c.args...)
			if err := e.run(args); err == nil || !strings.Contains(err.Error(), "no URL pasted") {
				t.Fatalf("err = %v", err)
			}
			if !strings.Contains(out.String(), c.want) || !strings.Contains(out.String(), "Invalid redirect URI") {
				t.Fatalf("output missing %q or the hint:\n%s", c.want, out.String())
			}
		})
	}
}

func TestLoginRequiresClientID(t *testing.T) {
	e, _ := testEnv(t, strings.NewReader(""), nil, "http://unused", http.DefaultClient)
	err := e.run([]string{"login", "--data-dir", t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "client ID") {
		t.Fatalf("err = %v", err)
	}
}
