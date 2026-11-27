package cli

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"path/filepath"
	"time"

	"github.com/gravityblast/playlog/internal/config"
	"github.com/gravityblast/playlog/internal/spotify"
)

// DefaultRedirectURI must also be added to your Spotify app's Redirect URIs.
// Nothing listens on it: you copy the URL your browser lands on and paste it back.
const DefaultRedirectURI = "http://127.0.0.1:8080/callback"

func init() { commands["login"] = (*env).login }

// dataDirFlag adds the --data-dir flag shared by all commands.
func dataDirFlag(fs *flag.FlagSet) *string {
	return fs.String("data-dir", "", "where to keep the database and token (default: $PLAYLOG_DATA_DIR or the platform data dir)")
}

func (e *env) resolveDataDir(flagValue string) (string, error) {
	dir, err := config.DataDir(flagValue, e.getenv)
	if err != nil {
		return "", err
	}
	if err := config.EnsureDir(dir); err != nil {
		return "", err
	}
	return dir, nil
}

func (e *env) login(args []string) error {
	fs := e.newFlagSet("login", "Connect your Spotify account. Opens no ports: you paste back the URL your browser is sent to.")
	dataDir := dataDirFlag(fs)
	clientID := fs.String("client-id", "", "Spotify app client ID (default: $SPOTIFY_CLIENT_ID)")
	redirect := fs.String("redirect-uri", "", "redirect URI registered in your Spotify app (default: $PLAYLOG_REDIRECT_URI or "+DefaultRedirectURI+")")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *clientID == "" {
		*clientID = e.getenv("SPOTIFY_CLIENT_ID")
	}
	if *clientID == "" {
		return errors.New("no client ID: pass --client-id or set SPOTIFY_CLIENT_ID (see the README to create a Spotify app)")
	}
	if *redirect == "" {
		*redirect = e.getenv("PLAYLOG_REDIRECT_URI")
	}
	if *redirect == "" {
		*redirect = DefaultRedirectURI
	}
	dir, err := e.resolveDataDir(*dataDir)
	if err != nil {
		return err
	}

	client := e.spotifyClient()
	p, err := spotify.NewPKCE()
	if err != nil {
		return err
	}
	fmt.Fprintf(e.stdout, `1. Open this link in any browser and approve access:

   %s

2. Your browser will then go to %s?code=...
   The page will not load. That's expected.

3. Copy the full address from the browser bar and paste it here, then press Enter:
> `, client.AuthURL(*clientID, *redirect, p), *redirect)

	sc := bufio.NewScanner(e.stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 64*1024)
	if !sc.Scan() {
		if err := sc.Err(); err != nil {
			return err
		}
		return errors.New("no URL pasted")
	}
	code, err := spotify.ParseRedirect(sc.Text(), p.State)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	tok, err := client.Exchange(ctx, *clientID, *redirect, code, p.Verifier)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, config.TokenFileName)
	if err := spotify.SaveToken(path, tok); err != nil {
		return err
	}
	fmt.Fprintf(e.stdout, "\nLogged in. Token saved to %s\nNext: run \"playlog sync\" to fetch your recent plays.\n", path)
	return nil
}
