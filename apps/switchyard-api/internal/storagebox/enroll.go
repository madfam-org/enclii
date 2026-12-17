package storagebox

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// SSHPort is the Storage Box's extended SSH service, the one that runs
// install-ssh-key and serves SFTP to subaccounts. Writers use it too.
const SSHPort = 23

// hostKeyAlgorithms are the host-key families collected for known_hosts. A
// writer's SSH library negotiates its own preference among them (libssh2,
// under pgBackRest, prefers ECDSA), so known_hosts carries every one the box
// offers, not only the one this client happened to negotiate.
var hostKeyAlgorithms = []string{
	ssh.KeyAlgoED25519,
	ssh.KeyAlgoECDSA256,
	ssh.KeyAlgoECDSA384,
	ssh.KeyAlgoECDSA521,
	ssh.KeyAlgoRSASHA512,
}

// maxCommandOutput bounds what install-ssh-key may print back.
const maxCommandOutput = 16 << 10

// Enroller speaks SSH to a Storage Box subaccount.
type Enroller struct {
	// Dial opens the TCP connection; nil uses net.Dialer.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// Timeout bounds each handshake; zero means 10 seconds.
	Timeout time.Duration
}

func (e *Enroller) timeout() time.Duration {
	if e.Timeout > 0 {
		return e.Timeout
	}
	return 10 * time.Second
}

func (e *Enroller) dial(ctx context.Context, addr string, config *ssh.ClientConfig) (*ssh.Client, error) {
	dial := e.Dial
	if dial == nil {
		dial = (&net.Dialer{Timeout: e.timeout()}).DialContext
	}
	ctx, cancel := context.WithTimeout(ctx, e.timeout())
	defer cancel()
	conn, err := dial(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, config)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return ssh.NewClient(c, chans, reqs), nil
}

// Addr is host:23.
func Addr(host string) string {
	return net.JoinHostPort(host, strconv.Itoa(SSHPort))
}

func passwordAuth(password string) []ssh.AuthMethod {
	return []ssh.AuthMethod{
		ssh.Password(password),
		ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
			answers := make([]string, len(questions))
			for i := range answers {
				answers[i] = password
			}
			return answers, nil
		}),
	}
}

// InstallKey logs in to the subaccount with its password and runs Hetzner's
// install-ssh-key with publicKey on stdin; Hetzner appends it to the
// subaccount's .ssh/authorized_keys in the formats both SSH services read,
// without removing keys already there. It returns the host key the box
// presented: this is the first contact, so that key is trusted on first use
// and every later connection must present one of the keys HostKeys collects.
func (e *Enroller) InstallKey(ctx context.Context, addr, user, password, publicKey string) (ssh.PublicKey, error) {
	var presented ssh.PublicKey
	config := &ssh.ClientConfig{
		User: user,
		Auth: passwordAuth(password),
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			presented = key
			return nil
		},
		Timeout: e.timeout(),
	}
	client, err := e.dial(ctx, addr, config)
	if err != nil {
		return nil, fmt.Errorf("log in to %s as %s with the generated password: %w", addr, user, err)
	}
	defer client.Close()
	session, err := client.NewSession()
	if err != nil {
		return nil, fmt.Errorf("open an SSH session on %s: %w", addr, err)
	}
	defer session.Close()
	session.Stdin = strings.NewReader(strings.TrimSpace(publicKey) + "\n")
	var out limitedBuffer
	session.Stdout = &out
	session.Stderr = &out
	if err := session.Run("install-ssh-key"); err != nil {
		return nil, fmt.Errorf("install-ssh-key on %s failed: %w (%s)", addr, err, strings.TrimSpace(out.String()))
	}
	return presented, nil
}

// HostKeys collects every host key the box offers among hostKeyAlgorithms,
// one handshake per family. It needs no login: the host key is exchanged
// before authentication, so the handshake stops there. Every key must match
// the one InstallKey was shown for its family; a different key is refused.
func (e *Enroller) HostKeys(ctx context.Context, addr string, first ssh.PublicKey) ([]ssh.PublicKey, error) {
	if first == nil {
		return nil, errors.New("no host key was recorded at the first login")
	}
	keys := map[string]ssh.PublicKey{first.Type(): first}
	errDone := errors.New("host key recorded")
	for _, algorithm := range hostKeyAlgorithms {
		var got ssh.PublicKey
		config := &ssh.ClientConfig{
			User:              "enclii-host-key-probe",
			HostKeyAlgorithms: []string{algorithm},
			HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
				got = key
				return errDone
			},
			Timeout: e.timeout(),
		}
		if client, err := e.dial(ctx, addr, config); err == nil {
			_ = client.Close()
		}
		if got == nil {
			// The box does not offer this family: the handshake failed on
			// algorithm negotiation (err), before any host key was sent.
			continue
		}
		if prior, ok := keys[got.Type()]; ok && !bytes.Equal(prior.Marshal(), got.Marshal()) {
			return nil, fmt.Errorf("%s presented two different %s host keys; refusing to trust either", addr, got.Type())
		}
		keys[got.Type()] = got
	}
	out := make([]ssh.PublicKey, 0, len(keys))
	for _, key := range keys {
		out = append(out, key)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Type() < out[j].Type() })
	return out, nil
}

// VerifyKey proves the installed key works: it logs in with the writer's key
// alone and requires the box to present one of the known host keys.
func (e *Enroller) VerifyKey(ctx context.Context, addr, user string, signer ssh.Signer, known []ssh.PublicKey) error {
	config := &ssh.ClientConfig{
		User:            user,
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback: fixedHostKeys(known),
		Timeout:         e.timeout(),
	}
	client, err := e.dial(ctx, addr, config)
	if err != nil {
		return fmt.Errorf("log in to %s as %s with the writer key: %w", addr, user, err)
	}
	return client.Close()
}

func fixedHostKeys(known []ssh.PublicKey) ssh.HostKeyCallback {
	return func(_ string, _ net.Addr, key ssh.PublicKey) error {
		for _, k := range known {
			if bytes.Equal(k.Marshal(), key.Marshal()) {
				return nil
			}
		}
		return fmt.Errorf("the box presented an unknown %s host key (SHA256:%s)", key.Type(), Fingerprint(key))
	}
}

// KnownHosts renders OpenSSH known_hosts lines for host on SSHPort, the form
// both OpenSSH and libssh2 (pgBackRest's repo-sftp-known-host) match.
func KnownHosts(host string, keys []ssh.PublicKey) string {
	var b strings.Builder
	for _, key := range keys {
		fmt.Fprintf(&b, "[%s]:%d %s %s\n", host, SSHPort, key.Type(), base64.StdEncoding.EncodeToString(key.Marshal()))
	}
	return b.String()
}

// ParseKnownHosts reads back the lines KnownHosts wrote.
func ParseKnownHosts(text string) ([]ssh.PublicKey, error) {
	var keys []ssh.PublicKey
	rest := []byte(text)
	for len(bytes.TrimSpace(rest)) > 0 {
		_, _, key, _, next, err := ssh.ParseKnownHosts(rest)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parse known hosts: %w", err)
		}
		keys = append(keys, key)
		rest = next
	}
	return keys, nil
}

// Fingerprints are the SHA-256 fingerprints of keys, "type SHA256:...".
func Fingerprints(keys []ssh.PublicKey) []string {
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		out = append(out, key.Type()+" SHA256:"+Fingerprint(key))
	}
	return out
}

// Fingerprint is the unpadded base64 SHA-256 fingerprint OpenSSH prints.
func Fingerprint(key ssh.PublicKey) string {
	return strings.TrimPrefix(ssh.FingerprintSHA256(key), "SHA256:")
}

// limitedBuffer keeps the first maxCommandOutput bytes written to it. It is
// handed to an ssh.Session as both Stdout and Stderr, and the session copies
// each stream in its own goroutine, so Write takes a lock. The buffer is a
// field, not embedded: an embedded bytes.Buffer promotes ReadFrom, which
// io.Copy prefers over Write, and that skipped both the cap and the lock.
type limitedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if room := maxCommandOutput - b.buf.Len(); room > 0 {
		if len(p) > room {
			b.buf.Write(p[:room])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

var _ io.Writer = (*limitedBuffer)(nil)
