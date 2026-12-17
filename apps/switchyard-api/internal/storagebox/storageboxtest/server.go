// Package storageboxtest is an in-process SSH server that stands in for a
// Hetzner Storage Box subaccount on its port-23 service: password login,
// Hetzner's install-ssh-key command, then login with the installed key. For
// tests only.
package storageboxtest

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"
)

// Box is one fake subaccount.
type Box struct {
	User     string
	HostKeys []ssh.Signer

	mu        sync.Mutex
	password  string
	installed [][]byte
	commands  []string
	listener  net.Listener
}

// New starts a fake subaccount accepting user/password, with an ed25519 and
// an ECDSA P-256 host key. It stops when the test ends.
func New(t testing.TB, user, password string) *Box {
	t.Helper()
	_, edKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	edSigner, err := ssh.NewSignerFromKey(edKey)
	if err != nil {
		t.Fatal(err)
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecSigner, err := ssh.NewSignerFromKey(ecKey)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	box := &Box{User: user, password: password, HostKeys: []ssh.Signer{edSigner, ecSigner}, listener: listener} // pragma: allowlist secret -- a test fake's field, not a credential
	t.Cleanup(func() { _ = listener.Close() })
	go box.serve()
	return box
}

// SetPassword changes the password the box accepts, e.g. to the one a
// subaccount was just created with.
func (b *Box) SetPassword(password string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.password = password // pragma: allowlist secret -- a variable or object name, not a credential
}

// SetUser changes the username the box accepts.
func (b *Box) SetUser(user string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.User = user
}

// Addr is the listener's host:port.
func (b *Box) Addr() string { return b.listener.Addr().String() }

// Dial connects to this box whatever address is asked for, so code that
// dials a real Storage Box hostname reaches the fake.
func (b *Box) Dial(ctx context.Context, network, _ string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, network, b.Addr())
}

// Installed is how many keys install-ssh-key has added.
func (b *Box) Installed() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.installed)
}

// Commands are the exec requests the box received, in order.
func (b *Box) Commands() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.commands...)
}

var errRefused = errors.New("refused")

func (b *Box) config() *ssh.ServerConfig {
	config := &ssh.ServerConfig{
		PasswordCallback: func(meta ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			b.mu.Lock()
			defer b.mu.Unlock()
			if meta.User() == b.User && string(password) == b.password {
				return nil, nil
			}
			return nil, errRefused
		},
		PublicKeyCallback: func(meta ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			b.mu.Lock()
			defer b.mu.Unlock()
			for _, k := range b.installed {
				if meta.User() == b.User && bytes.Equal(k, key.Marshal()) {
					return nil, nil
				}
			}
			return nil, errRefused
		},
	}
	for _, key := range b.HostKeys {
		config.AddHostKey(key)
	}
	return config
}

func (b *Box) serve() {
	for {
		conn, err := b.listener.Accept()
		if err != nil {
			return
		}
		go b.handle(conn)
	}
}

func (b *Box) handle(conn net.Conn) {
	defer conn.Close()
	_, chans, reqs, err := ssh.NewServerConn(conn, b.config())
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	for newChannel := range chans {
		if newChannel.ChannelType() != "session" {
			_ = newChannel.Reject(ssh.UnknownChannelType, "only sessions")
			continue
		}
		channel, requests, err := newChannel.Accept()
		if err != nil {
			return
		}
		go b.session(channel, requests)
	}
}

func (b *Box) session(channel ssh.Channel, requests <-chan *ssh.Request) {
	defer channel.Close()
	for req := range requests {
		if req.Type != "exec" || len(req.Payload) < 4 {
			_ = req.Reply(false, nil)
			continue
		}
		command := string(req.Payload[4:])
		_ = req.Reply(true, nil)
		b.mu.Lock()
		b.commands = append(b.commands, command)
		b.mu.Unlock()
		status := uint32(127)
		if command == "install-ssh-key" {
			input, _ := io.ReadAll(channel)
			if key, _, _, _, err := ssh.ParseAuthorizedKey(input); err == nil {
				b.mu.Lock()
				b.installed = append(b.installed, key.Marshal())
				b.mu.Unlock()
				_, _ = io.WriteString(channel, "Key No. 1 was installed in RFC4716 format\nKey No. 1 was installed in OpenSSH format\n")
				status = 0
			}
		}
		payload := make([]byte, 4)
		binary.BigEndian.PutUint32(payload, status)
		_, _ = channel.SendRequest("exit-status", false, payload)
		return
	}
}
