// Command genkeys prints the random JWT secrets for a source deployment.
//
// The Go backend signs admin tokens with jwt.secret and member JWTs /
// password-link unlock cookies with jwt.member_secret. v1.29 removed the PHP
// runtime, so both values now live in backend/configs/config.yaml only.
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
	fmt.Printf("member_secret: %q\n", memberSecret)
}
