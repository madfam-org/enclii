package storagebox

import (
	"bytes"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

// io.Copy is how ssh.Session fills Stdout and Stderr. It must go through
// Write, the only path that applies the cap: a promoted ReadFrom bypassed it.
func TestLimitedBufferCapsWhatIOCopyWrites(t *testing.T) {
	var out limitedBuffer
	_, isReaderFrom := any(&out).(io.ReaderFrom)
	require.False(t, isReaderFrom, "a ReaderFrom would let io.Copy skip the cap and the lock")

	n, err := io.Copy(&out, bytes.NewReader(bytes.Repeat([]byte("x"), 3*maxCommandOutput)))
	require.NoError(t, err)
	require.EqualValues(t, 3*maxCommandOutput, n, "Write reports every byte consumed so the copy does not stall")
	require.Len(t, out.String(), maxCommandOutput)
}

// The session copies Stdout and Stderr in two goroutines into the same
// buffer; run under -race this fails if Write is not serialised.
func TestLimitedBufferTakesConcurrentStreams(t *testing.T) {
	var out limitedBuffer
	var wg sync.WaitGroup
	for _, s := range []string{"o", "e"} {
		wg.Add(1)
		go func(s string) {
			defer wg.Done()
			_, _ = io.Copy(&out, strings.NewReader(strings.Repeat(s, 4096)))
		}(s)
	}
	wg.Wait()
	require.Len(t, out.String(), 2*4096)
}
