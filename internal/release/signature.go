package release

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

const (
	// Namespace keeps a signature made for another purpose from passing here.
	Namespace = "nuntius-release"
	// Signer is the principal in the allowed_signers file.
	Signer = "nuntius-release"
)

//go:embed allowed_signers
var builtInSigners string

var fingerprint = regexp.MustCompile(`SHA256:[A-Za-z0-9+/]{43}`)

// verifySignature returns the fingerprint of the trusted key that signed data.
func verifySignature(data []byte, signature, allowedSigners string) (string, error) {
	if allowedSigners == "" {
		if !hasKey(builtInSigners) {
			return "", errors.New("the release is signed, but this build of Nuntius contains no release key to check it with: name an allowed_signers file that you trust")
		}
		file, err := os.CreateTemp("", "nuntius-signers-*")
		if err != nil {
			return "", err
		}
		defer os.Remove(file.Name())
		_, err = file.WriteString(builtInSigners)
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return "", err
		}
		allowedSigners = file.Name()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "ssh-keygen", "-Y", "verify", "-f", allowedSigners, "-I", Signer, "-n", Namespace, "-s", signature)
	command.Stdin = bytes.NewReader(data)
	output, err := command.CombinedOutput()
	if errors.Is(err, exec.ErrNotFound) {
		return "", errors.New("checking the signature needs ssh-keygen from OpenSSH 8.2 or later")
	}
	if err != nil {
		return "", fmt.Errorf("the signature is not valid for %s: %s", SumsFile, strings.TrimSpace(string(output)))
	}
	key := fingerprint.Find(output)
	if key == nil {
		return "", errors.New("ssh-keygen did not name the signing key")
	}
	return string(key), nil
}

func hasKey(signers string) bool {
	for _, line := range strings.Split(signers, "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			return true
		}
	}
	return false
}
