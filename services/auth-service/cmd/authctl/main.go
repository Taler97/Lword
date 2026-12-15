package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/Taler97/retain-the-word/services/auth-service/internal/id"
	"github.com/Taler97/retain-the-word/services/auth-service/internal/store"
)

var clientIDRe = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

func main() {
	if len(os.Args) < 3 {
		usage()
		os.Exit(2)
	}
	group, cmd := os.Args[1], os.Args[2]
	args := os.Args[3:]
	if group+" "+cmd == "key generate" {
		fs := flag.NewFlagSet("key generate", flag.ExitOnError)
		kid := fs.String("kid", "", "key id")
		_ = fs.Parse(args)
		if *kid == "" {
			fatal(errors.New("usage: authctl key generate --kid <kid>"))
		}
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			fatal(err)
		}
		fmt.Printf("AUTH_JWT_ACTIVE_KID=%s\nAUTH_JWT_PRIVATE_KEY=%s\npublic_key=%s\n",
			*kid,
			base64.RawURLEncoding.EncodeToString(priv.Seed()),
			base64.RawURLEncoding.EncodeToString(pub),
		)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	dbURL := strings.TrimSpace(os.Getenv("AUTH_DATABASE_URL"))
	if dbURL == "" {
		fmt.Fprintln(os.Stderr, "AUTH_DATABASE_URL 未配置")
		os.Exit(2)
	}
	st, err := store.New(ctx, dbURL, 2)
	if err != nil {
		fatal(err)
	}
	defer st.Close()

	switch group + " " + cmd {
	case "client create":
		fs := flag.NewFlagSet("client create", flag.ExitOnError)
		clientID := fs.String("id", "", "client id")
		scopesText := fs.String("scopes", "", "comma-separated scopes")
		_ = fs.Parse(args)
		if !clientIDRe.MatchString(*clientID) || strings.TrimSpace(*scopesText) == "" {
			fatal(errors.New("usage: authctl client create --id <id> --scopes <s1,s2>"))
		}
		scopes := splitScopes(*scopesText)
		secret, err := id.RawURL(32)
		if err != nil {
			fatal(err)
		}
		if err := st.CreateClient(ctx, *clientID, secretHash(secret), scopes); err != nil {
			if errors.Is(err, store.ErrClientExists) {
				fatal(fmt.Errorf("client %s 已存在", *clientID))
			}
			fatal(err)
		}
		printCreated(*clientID, scopes, secret)
	case "client rotate":
		fs := flag.NewFlagSet("client rotate", flag.ExitOnError)
		clientID := fs.String("id", "", "client id")
		_ = fs.Parse(args)
		if *clientID == "" {
			fatal(errors.New("usage: authctl client rotate --id <id>"))
		}
		secret, err := id.RawURL(32)
		if err != nil {
			fatal(err)
		}
		if err := st.RotateClientSecret(ctx, *clientID, secretHash(secret)); err != nil {
			fatal(err)
		}
		fmt.Printf("client_id: %s\nclient_secret: %s\n（旧 secret 已失效，请写入对应服务配置）\n", *clientID, secret)
	case "client disable":
		fs := flag.NewFlagSet("client disable", flag.ExitOnError)
		clientID := fs.String("id", "", "client id")
		_ = fs.Parse(args)
		if *clientID == "" {
			fatal(errors.New("usage: authctl client disable --id <id>"))
		}
		if err := st.SetClientEnabled(ctx, *clientID, false); err != nil {
			fatal(err)
		}
		fmt.Printf("client %s disabled\n", *clientID)
	case "client enable":
		fs := flag.NewFlagSet("client enable", flag.ExitOnError)
		clientID := fs.String("id", "", "client id")
		_ = fs.Parse(args)
		if *clientID == "" {
			fatal(errors.New("usage: authctl client enable --id <id>"))
		}
		if err := st.SetClientEnabled(ctx, *clientID, true); err != nil {
			fatal(err)
		}
		fmt.Printf("client %s enabled\n", *clientID)
	case "client list":
		clients, err := st.ListClients(ctx)
		if err != nil {
			fatal(err)
		}
		for _, c := range clients {
			last := "-"
			if c.LastUsedAt != nil {
				last = c.LastUsedAt.UTC().Format(time.RFC3339)
			}
			fmt.Printf("%s\tenabled=%v\tscopes=%s\tlast_used_at=%s\n", c.ClientID, c.Enabled, strings.Join(c.Scopes, ","), last)
		}
	default:
		usage()
		os.Exit(2)
	}
}

func splitScopes(text string) []string {
	var out []string
	for _, s := range strings.Split(text, ",") {
		s = strings.TrimSpace(s)
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func secretHash(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func printCreated(clientID string, scopes []string, secret string) {
	fmt.Printf("client_id: %s\nscopes: %s\nclient_secret: %s\n（secret 只显示一次，请写入对应服务的本地配置，不要提交）\n",
		clientID, strings.Join(scopes, " "), secret)
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "authctl:", err)
	os.Exit(1)
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage:
  authctl key generate --kid <kid>
  authctl client create --id <id> --scopes <s1,s2>
  authctl client rotate --id <id>
  authctl client disable --id <id>
  authctl client enable --id <id>
  authctl client list`)
}
