package hubapi

import (
	"errors"
	"strings"
)

const codePrefix = "nuntius1"

// FormatCode joins the secret and the hub fingerprint. The fingerprint lets a
// device recognize the hub before it has any certificate.
func FormatCode(secret, fingerprint string) string {
	return strings.Join([]string{codePrefix, secret, fingerprint}, ".")
}

func ParseCode(code string) (secret, fingerprint string, err error) {
	parts := strings.Split(strings.TrimSpace(code), ".")
	if len(parts) != 3 || parts[0] != codePrefix || len(parts[1]) != 27 || len(parts[2]) != 43 {
		return "", "", errors.New("this is not a Nuntius enrollment code")
	}
	return parts[1], parts[2], nil
}
