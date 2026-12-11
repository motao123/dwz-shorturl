// Command genkeys prints a matching PHP/Go secret pair for source deployments.
//
// The PHP frontend signs member JWTs and password-link unlock cookies with
// $member_secret; the Go backend verifies them with jwt.member_secret. The two
// must be byte-for-byte identical, but there was no documented way to generate
// both sides together. This command makes the pairing explicit and copy-pasteable.
//
// Usage (run from the backend dir):
//
//	go run ./cmd/genkeys              # two independent random secrets
//	go run ./cmd/genkeys -same        # one shared value (matches Docker init)
//
// Nothing is written to disk: the operator decides where to paste the values.
package main

import (
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"os"
)

const keyBytes = 32

// stderr is a variable so tests can redirect it without touching os.Stderr.
var stderr io.Writer = os.Stderr

func randomSecret() (string, error) {
	buf := make([]byte, keyBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func main() {
	same := flag.Bool("same", false, "use one shared value for both secrets (Docker-style)")
	flag.Parse()

	adminSecret, err := randomSecret()
	if err != nil {
		fmt.Fprintf(stderr, "generate admin secret: %v\n", err)
		return
	}
	memberSecret := adminSecret
	if !*same {
		memberSecret, err = randomSecret()
		if err != nil {
			fmt.Fprintf(stderr, "generate member secret: %v\n", err)
			return
		}
	}

	fmt.Println("# Paste into backend/configs/config.yaml (under jwt:):")
	fmt.Printf("secret: %q\n", adminSecret)
	fmt.Printf("member_secret: %q\n\n", memberSecret)
	fmt.Println("# Paste into config.php (replace the empty placeholder):")
	fmt.Printf("$member_secret = %q;\n", memberSecret)
}
