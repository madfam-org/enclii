// Package storagebox enrolls a backup writer on a Hetzner Storage Box
// subaccount: it generates the subaccount's password and the writer's SSH key
// server-side, logs in once with the password to install the key, and
// records the box's host keys so the writer can verify the box.
//
// Why a key rather than the password? pgBackRest's SFTP repositories authenticate
// with a key only (src/storage/sftp/storage.c calls
// libssh2_userauth_publickey_fromfile and nothing else). Hetzner keeps a
// subaccount's authorized keys in .ssh/authorized_keys inside the
// subaccount's own home directory, and its API cannot set them, so the first
// login has to be with the password over SSH (port 23), where Hetzner's
// install-ssh-key command writes the key in both formats the box's two SSH
// services read.
//
// Nothing here returns or logs a password or a private key except to the
// caller, which writes them to Vault.
package storagebox

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"math/big"
	"strings"

	"golang.org/x/crypto/ssh"
)

// Hetzner's password policy for Storage Boxes and subaccounts (enforced since
// 2025-09-17): 12 to 128 characters with at least one upper-case letter, one
// lower-case letter, one digit and one special character.
const (
	passwordLength = 32
	lowerChars     = "abcdefghijkmnopqrstuvwxyz" // pragma: allowlist secret -- a password generator's character set, not a credential
	upperChars     = "ABCDEFGHJKLMNPQRSTUVWXYZ"  // pragma: allowlist secret -- a password generator's character set, not a credential
	digitChars     = "23456789"
	// Special characters that need no quoting in JSON, YAML or a shell.
	specialChars = "-_.+=@%"
)

// Credentials are what Enclii generates for one writer.
type Credentials struct {
	// Password is the subaccount's password. It is used once, to install the
	// key, and kept in Vault for re-enrollment; no writer receives it.
	Password string
	// PrivateKey is the writer's ed25519 key in OpenSSH PEM form.
	PrivateKey string
	// PublicKey is the matching authorized_keys line.
	PublicKey string
	Signer    ssh.Signer
}

// NewCredentials generates a password and an ed25519 key pair; comment names
// the key in authorized_keys (for example "enclii-pgbackrest-writer").
func NewCredentials(comment string) (*Credentials, error) {
	password, err := GeneratePassword()
	if err != nil {
		return nil, err
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate the writer key: %w", err)
	}
	block, err := ssh.MarshalPrivateKey(private, comment)
	if err != nil {
		return nil, fmt.Errorf("encode the writer key: %w", err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		return nil, fmt.Errorf("load the writer key: %w", err)
	}
	sshPublic, err := ssh.NewPublicKey(public)
	if err != nil {
		return nil, fmt.Errorf("encode the writer public key: %w", err)
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPublic)))
	if comment != "" {
		line += " " + comment
	}
	return &Credentials{
		Password:   password, // pragma: allowlist secret -- a variable name, not a credential
		PrivateKey: string(pem.EncodeToMemory(block)),
		PublicKey:  line,
		Signer:     signer,
	}, nil
}

// ParsePrivateKey loads a key NewCredentials generated (from Vault).
func ParsePrivateKey(privateKey string) (ssh.Signer, error) {
	signer, err := ssh.ParsePrivateKey([]byte(privateKey))
	if err != nil {
		return nil, fmt.Errorf("parse the writer key: %w", err)
	}
	return signer, nil
}

// GeneratePassword returns a password that meets Hetzner's policy.
func GeneratePassword() (string, error) {
	all := lowerChars + upperChars + digitChars + specialChars
	out := make([]byte, 0, passwordLength)
	for _, class := range []string{lowerChars, upperChars, digitChars, specialChars} {
		c, err := pick(class)
		if err != nil {
			return "", err
		}
		out = append(out, c)
	}
	for len(out) < passwordLength {
		c, err := pick(all)
		if err != nil {
			return "", err
		}
		out = append(out, c)
	}
	// Fisher-Yates, so the guaranteed classes are not always first.
	for i := len(out) - 1; i > 0; i-- {
		j, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			return "", fmt.Errorf("generate a password: %w", err)
		}
		out[i], out[j.Int64()] = out[j.Int64()], out[i]
	}
	return string(out), nil
}

func pick(set string) (byte, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(int64(len(set))))
	if err != nil {
		return 0, fmt.Errorf("generate a password: %w", err)
	}
	return set[n.Int64()], nil
}

// GenerateCipherPass returns a repository cipher passphrase: 48 random bytes,
// 64 characters of base64url, the size the repo1 runbook uses.
func GenerateCipherPass() (string, error) {
	buf := make([]byte, 48)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate a cipher passphrase: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// MeetsPasswordPolicy reports whether a password satisfies Hetzner's rules.
func MeetsPasswordPolicy(password string) bool {
	if len(password) < 12 || len(password) > 128 {
		return false
	}
	return strings.ContainsAny(password, lowerChars+"l") &&
		strings.ContainsAny(password, upperChars+"IO") &&
		strings.ContainsAny(password, digitChars+"01") &&
		strings.IndexFunc(password, func(r rune) bool {
			return !(r >= 'a' && r <= 'z') && !(r >= 'A' && r <= 'Z') && !(r >= '0' && r <= '9')
		}) >= 0
}
