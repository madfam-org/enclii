package storagebox_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/storagebox"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/storagebox/storageboxtest"
)

func TestEnrollInstallsTheKeyAndPinsTheHostKeys(t *testing.T) {
	creds, err := storagebox.NewCredentials("enclii-pgbackrest-writer")
	require.NoError(t, err)
	box := storageboxtest.New(t, "u000-sub1", creds.Password)
	e := &storagebox.Enroller{}
	ctx := context.Background()

	first, err := e.InstallKey(ctx, box.Addr(), "u000-sub1", creds.Password, creds.PublicKey)
	require.NoError(t, err)
	require.NotNil(t, first)
	require.Equal(t, []string{"install-ssh-key"}, box.Commands())
	require.Equal(t, 1, box.Installed())

	keys, err := e.HostKeys(ctx, box.Addr(), first)
	require.NoError(t, err)
	types := []string{}
	for _, k := range keys {
		types = append(types, k.Type())
	}
	require.ElementsMatch(t, []string{"ssh-ed25519", "ecdsa-sha2-nistp256"}, types, "every family the box offers")

	require.NoError(t, e.VerifyKey(ctx, box.Addr(), "u000-sub1", creds.Signer, keys))

	// A box presenting a key outside the pinned set is refused.
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	otherSigner, _ := ssh.NewSignerFromKey(other)
	err = e.VerifyKey(ctx, box.Addr(), "u000-sub1", creds.Signer, []ssh.PublicKey{otherSigner.PublicKey()})
	require.ErrorContains(t, err, "unknown")

	known := storagebox.KnownHosts("u000-sub1.box.example.test", keys)
	require.Equal(t, 2, strings.Count(known, "\n"))
	require.Contains(t, known, "[u000-sub1.box.example.test]:23 ssh-ed25519 ")
	require.Contains(t, known, "[u000-sub1.box.example.test]:23 ecdsa-sha2-nistp256 ")
	parsed, err := storagebox.ParseKnownHosts(known)
	require.NoError(t, err)
	require.Len(t, parsed, 2)
}

func TestInstallKeyRefusesAWrongPasswordAndNamesNoSecret(t *testing.T) {
	creds, err := storagebox.NewCredentials("w")
	require.NoError(t, err)
	box := storageboxtest.New(t, "u000-sub2", "the-right-Password-1") // pragma: allowlist secret -- test fixture, not a credential
	_, err = (&storagebox.Enroller{}).InstallKey(context.Background(), box.Addr(), "u000-sub2", creds.Password, creds.PublicKey)
	require.Error(t, err)
	require.NotContains(t, err.Error(), creds.Password)
	require.Zero(t, box.Installed())
}

func TestCredentialsMeetHetznersPolicyAndRoundTrip(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		password, err := storagebox.GeneratePassword()
		require.NoError(t, err)
		require.Len(t, password, 32)
		require.True(t, storagebox.MeetsPasswordPolicy(password))
		require.False(t, seen[password])
		seen[password] = true
	}
	creds, err := storagebox.NewCredentials("enclii-cluster-state-writer")
	require.NoError(t, err)
	require.Contains(t, creds.PrivateKey, "OPENSSH", "the OpenSSH key format, which libssh2 1.10 with OpenSSL reads")
	require.True(t, strings.HasPrefix(creds.PublicKey, "ssh-ed25519 "))
	require.True(t, strings.HasSuffix(creds.PublicKey, " enclii-cluster-state-writer"))
	signer, err := storagebox.ParsePrivateKey(creds.PrivateKey)
	require.NoError(t, err)
	require.Equal(t, creds.Signer.PublicKey().Marshal(), signer.PublicKey().Marshal())

	pass, err := storagebox.GenerateCipherPass()
	require.NoError(t, err)
	require.Len(t, pass, 64)

	for _, weak := range []string{"short-A1", "alllowercase-1234", "ALLUPPER-1234", "NoDigits-here", "NoSpecial1234abc"} {
		require.False(t, storagebox.MeetsPasswordPolicy(weak), weak)
	}
}
