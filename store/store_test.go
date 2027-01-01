package store

import (
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wdullaer/dd-dns/types"
	"go.uber.org/zap"
)

type fakeProvider struct {
	added   []*types.DNSMapping
	removed []*types.DNSMapping
}

func (f *fakeProvider) AddHostnameMapping(mapping *types.DNSMapping) error {
	f.added = append(f.added, mapping)
	return nil
}

func (f *fakeProvider) RemoveHostnameMapping(mapping *types.DNSMapping) error {
	f.removed = append(f.removed, mapping)
	return nil
}

func newTestStores(t *testing.T) []struct {
	name  string
	store Store
} {
	t.Helper()
	logger := zap.NewNop().Sugar()

	memStore, err := NewMemoryStore(logger)
	require.NoError(t, err)

	boltStore, err := NewBoltDBStore(logger, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(boltStore.CleanUp)

	return []struct {
		name  string
		store Store
	}{
		{name: "MemoryStore", store: memStore},
		{name: "BoltDBStore", store: boltStore},
	}
}

func TestInsertAndRemoveMultipleContainers(t *testing.T) {
	ip := net.ParseIP("192.0.2.1")

	for _, tc := range newTestStores(t) {
		t.Run(tc.name, func(t *testing.T) {
			p := &fakeProvider{}
			c1 := &types.DNSMapping{Name: "app.example.com", ContainerID: "c1", IP: ip}
			c2 := &types.DNSMapping{Name: "app.example.com", ContainerID: "c2", IP: ip}

			require.NoError(t, tc.store.InsertMapping(c1, p.AddHostnameMapping))
			assert.Len(t, p.added, 1)

			require.NoError(t, tc.store.InsertMapping(c2, p.AddHostnameMapping))
			assert.Len(t, p.added, 1)

			require.NoError(t, tc.store.RemoveMapping(c1, p.RemoveHostnameMapping))
			assert.Empty(t, p.removed)

			require.NoError(t, tc.store.RemoveMapping(c2, p.RemoveHostnameMapping))
			assert.Len(t, p.removed, 1)
		})
	}
}

func TestReplaceMappingsRemovesStaleContainers(t *testing.T) {
	ip := net.ParseIP("192.0.2.1")

	for _, tc := range newTestStores(t) {
		t.Run(tc.name, func(t *testing.T) {
			p := &fakeProvider{}
			c1 := &types.DNSMapping{Name: "app.example.com", ContainerID: "c1", IP: ip}
			c2 := &types.DNSMapping{Name: "app.example.com", ContainerID: "c2", IP: ip}

			require.NoError(t, tc.store.InsertMapping(c1, p.AddHostnameMapping))
			require.NoError(t, tc.store.InsertMapping(c2, p.AddHostnameMapping))

			require.NoError(t, tc.store.ReplaceMappings([]*types.DNSMapping{c1}, p))
			assert.Empty(t, p.removed)

			require.NoError(t, tc.store.RemoveMapping(c1, p.RemoveHostnameMapping))
			assert.Len(t, p.removed, 1)
		})
	}
}

func TestReplaceMappingsRemovesAllMissingWithoutDuplicates(t *testing.T) {
	ip := net.ParseIP("192.0.2.1")

	for _, tc := range newTestStores(t) {
		t.Run(tc.name, func(t *testing.T) {
			p := &fakeProvider{}
			c1 := &types.DNSMapping{Name: "app.example.com", ContainerID: "c1", IP: ip}
			c2 := &types.DNSMapping{Name: "app.example.com", ContainerID: "c2", IP: ip}

			require.NoError(t, tc.store.InsertMapping(c1, p.AddHostnameMapping))
			require.NoError(t, tc.store.InsertMapping(c2, p.AddHostnameMapping))

			require.NoError(t, tc.store.ReplaceMappings(nil, p))
			assert.Len(t, p.removed, 1)
		})
	}
}
