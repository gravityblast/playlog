package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/gravityblast/playlog/internal/config"
	"github.com/gravityblast/playlog/internal/store"
)

func init() {
	commands["ignore"] = (*env).ignore
	commands["ignored"] = (*env).listIgnored
	commands["unignore"] = (*env).unignore
}

var spotifyID = regexp.MustCompile(`^[0-9A-Za-z]{22}$`)

// parseSpotifyRef extracts a bare ID from a Spotify link, URI or ID of the given kind.
// ok is false if ref doesn't look like any of those (it's probably a name).
func parseSpotifyRef(kind, ref string) (id string, ok bool, err error) {
	ref = strings.TrimSpace(ref)
	switch {
	case strings.HasPrefix(ref, "spotify:"):
		parts := strings.Split(ref, ":")
		// spotify:artist:ID, or the old spotify:user:NAME:playlist:ID
		if len(parts) >= 3 && parts[len(parts)-2] == kind {
			id = parts[len(parts)-1]
		} else {
			return "", true, fmt.Errorf("%q is not a Spotify %s URI", ref, kind)
		}
	case strings.HasPrefix(ref, "http://") || strings.HasPrefix(ref, "https://"):
		u, perr := url.Parse(ref)
		if perr != nil || !strings.HasSuffix(u.Host, "spotify.com") {
			return "", true, fmt.Errorf("%q is not a Spotify link", ref)
		}
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		// /artist/ID, or /intl-it/artist/ID
		if len(parts) >= 2 && parts[len(parts)-2] == kind {
			id = parts[len(parts)-1]
		} else {
			return "", true, fmt.Errorf("%q is not a link to a Spotify %s", ref, kind)
		}
	case spotifyID.MatchString(ref):
		id = ref
	default:
		return "", false, nil
	}
	if !spotifyID.MatchString(id) {
		return "", true, fmt.Errorf("%q does not contain a valid Spotify ID", ref)
	}
	return id, true, nil
}

func (e *env) openStore(dataDirFlag string) (*store.Store, error) {
	dir, err := e.resolveDataDir(dataDirFlag)
	if err != nil {
		return nil, err
	}
	return store.Open(filepath.Join(dir, config.DBFileName))
}

const ignoreHelp = `Leave an artist, track, album or playlist out of the my_plays view.
Plays are never deleted; "playlog unignore" brings them back.

  playlog ignore artist "Peppa Pig"
  playlog ignore album https://open.spotify.com/album/...
  playlog ignore playlist https://open.spotify.com/playlist/... --name "Kids car"

<what> can be a name already in your log (artist, track, album), or a Spotify
link, URI or ID (any kind; required for playlists).`

func (e *env) ignore(args []string) error {
	fs := e.newFlagSet("ignore <artist|track|album|playlist> <what>", ignoreHelp)
	dataDir := dataDirFlag(fs)
	name := fs.String("name", "", "label to show for this rule (useful for playlists)")
	kind, ref, err := parseKindArgs(fs, args)
	if err != nil {
		return err
	}
	st, err := e.openStore(*dataDir)
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := context.Background()

	id, isRef, err := parseSpotifyRef(kind, ref)
	if err != nil {
		return err
	}
	if !isRef {
		if kind == "playlist" {
			return errors.New("playlists need a Spotify link, URI or ID (Share → Copy link to playlist)")
		}
		matches, err := st.FindByName(ctx, kind, ref)
		if err != nil {
			return err
		}
		switch len(matches) {
		case 0:
			return fmt.Errorf("no %s named %q in your log; check the spelling or pass its Spotify link", kind, ref)
		case 1:
			id = matches[0].ID
			if *name == "" {
				*name = matches[0].Name
				if matches[0].Detail != "" {
					*name += " — " + matches[0].Detail
				}
			}
		default:
			fmt.Fprintf(e.stderr, "Several %ss are named %q. Run again with one of these IDs:\n", kind, ref)
			for _, m := range matches {
				fmt.Fprintf(e.stderr, "  %s  %s — %s\n", m.ID, m.Name, m.Detail)
			}
			return errors.New("ambiguous name")
		}
	}
	if *name == "" {
		if *name, err = st.NameOf(ctx, kind, id); err != nil {
			return err
		}
	}
	if err := st.AddIgnore(ctx, kind, id, *name, time.Now()); err != nil {
		return err
	}
	label := *name
	if label == "" {
		label = id
	}
	fmt.Fprintf(e.stdout, "Ignoring %s %s. It's now left out of my_plays.\n", kind, label)
	return nil
}

func (e *env) unignore(args []string) error {
	fs := e.newFlagSet("unignore <artist|track|album|playlist> <name-or-id>",
		"Remove a rule added with \"playlog ignore\". Matches its name (as shown by \"playlog ignored\"), link or ID.")
	dataDir := dataDirFlag(fs)
	kind, ref, err := parseKindArgs(fs, args)
	if err != nil {
		return err
	}
	st, err := e.openStore(*dataDir)
	if err != nil {
		return err
	}
	defer st.Close()
	if id, isRef, err := parseSpotifyRef(kind, ref); err != nil {
		return err
	} else if isRef {
		ref = id
	}
	n, err := st.RemoveIgnore(context.Background(), kind, ref)
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("no ignored %s matches %q; see \"playlog ignored\"", kind, ref)
	}
	fmt.Fprintf(e.stdout, "No longer ignoring %s %s.\n", kind, ref)
	return nil
}

func (e *env) listIgnored(args []string) error {
	fs := e.newFlagSet("ignored", "List what is left out of the my_plays view, and how many plays each rule hides.")
	dataDir := dataDirFlag(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	st, err := e.openStore(*dataDir)
	if err != nil {
		return err
	}
	defer st.Close()
	list, err := st.ListIgnored(context.Background())
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Fprintln(e.stdout, "Nothing is ignored. Add rules with: playlog ignore <artist|track|album|playlist> <what>")
		return nil
	}
	for _, ig := range list {
		name := ig.Name
		if name == "" {
			name = "(no name)"
		}
		fmt.Fprintf(e.stdout, "%-8s  %-40s  %s  hides %d plays\n", ig.Kind, name, ig.ID, ig.HiddenPlays)
	}
	return nil
}

// parseKindArgs parses flags and the two positional arguments, allowing flags after them.
func parseKindArgs(fs *flag.FlagSet, args []string) (kind, ref string, err error) {
	var pos []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return "", "", err
		}
		rest := fs.Args()
		if len(rest) == 0 {
			break
		}
		pos = append(pos, rest[0])
		args = rest[1:]
	}
	if len(pos) != 2 {
		fs.Usage()
		return "", "", errors.New("expected a kind (artist, track, album or playlist) and what to match")
	}
	kind = strings.ToLower(pos[0])
	if !store.IsIgnoreKind(kind) {
		return "", "", fmt.Errorf("unknown kind %q: use artist, track, album or playlist", pos[0])
	}
	return kind, pos[1], nil
}
