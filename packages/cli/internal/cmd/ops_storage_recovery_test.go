package cmd

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const observedDisks = `{"status":"observed","oldest_sample_at":"2026-11-30T23:59:40Z","disks":[
 {"node":"node-a","capacity_bytes":100,"usage_bytes":30,"reservation_bytes":10,"available_bytes":70},
 {"node":"node-b","capacity_bytes":100,"usage_bytes":75,"reservation_bytes":10,"available_bytes":25},
 {"node":"node-b","capacity_bytes":200,"usage_bytes":200,"reservation_bytes":10,"available_bytes":0},
 {"node":"node-b","capacity_bytes":120,"usage_bytes":60,"reservation_bytes":10,"available_bytes":60},
 {"node":"","capacity_bytes":500,"usage_bytes":0,"reservation_bytes":0,"available_bytes":500}
]}`

func TestReplicaRecovery(t *testing.T) {
	var in placementInput
	require.NoError(t, json.Unmarshal([]byte(placementFixture), &in))
	for i, n := range []int64{20, 30, 40, 0, 0, 10, 90} {
		in.Data.Volumes[i].Size = n
	}
	old, err := summarizePlacement(in)
	require.NoError(t, err)
	require.Equal(t, "unknown", old.DiskStatus)
	require.Nil(t, old.Recovery[0].Free)
	require.Nil(t, old.Recovery[1].Largest)
	require.Equal(t, "unknown", displayBytes(old.Recovery[0].Free))
	require.NoError(t, json.Unmarshal([]byte(observedDisks), &in.Data.Disk))
	got, err := summarizePlacement(in)
	require.NoError(t, err)
	require.Equal(t, old.Loss, got.Loss)
	require.Equal(t, "observed", got.DiskStatus)
	require.NotNil(t, got.OldestSample)
	require.Len(t, got.Recovery, 2)
	a, b := got.Recovery[0], got.Recovery[1]
	require.Equal(t, "node-a", a.Host)
	require.EqualValues(t, 30, a.AttachedBytes)
	require.EqualValues(t, 40, a.DetachedBytes)
	require.Equal(t, 1, a.UnknownSizes)
	require.EqualValues(t, 85, *a.Free)
	require.EqualValues(t, 60, *a.Largest)
	require.Equal(t, "node-b", b.Host)
	require.EqualValues(t, 50, b.AttachedBytes)
	require.Zero(t, b.DetachedBytes)
	require.Zero(t, b.UnknownSizes)
	require.Equal(t, "70", displayBytes(b.Free))
	require.EqualValues(t, 70, *b.Largest)
	for _, n := range []int64{-1, math.MaxInt64} {
		in.Data.Volumes[0].Size = n
		_, err = summarizePlacement(in)
		require.Error(t, err)
	}
}

func TestReplicaRecoveryUncertainDisksKeepPlacement(t *testing.T) {
	for _, pair := range [][2]string{
		{"observed", "unknown"}, {"23:59:40", "23:50:00"}, {"2026-11-30", "2026-12-01"},
		{"node-a", "node-c"}, {"node-a", ""}, {"capacity_bytes", "other"}, {"usage_bytes", "other"},
		{"reservation_bytes", "other"}, {"available_bytes", "other"}, {"70", "71"}, {"100", "-1"}, {"30,", "110,"},
	} {
		var in placementInput
		require.NoError(t, json.Unmarshal([]byte(placementFixture), &in))
		require.NoError(t, json.Unmarshal([]byte(strings.Replace(observedDisks, pair[0], pair[1], 1)), &in.Data.Disk))
		got, err := summarizePlacement(in)
		require.NoError(t, err)
		require.Equal(t, "unknown", got.DiskStatus, pair)
		require.Nil(t, got.OldestSample)
		require.Nil(t, got.Recovery[0].Free)
		require.Nil(t, got.Recovery[1].Largest)
		require.Equal(t, 1, got.Loss[0].Detached)
	}
}
