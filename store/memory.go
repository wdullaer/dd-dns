package store

import (
	"net"

	memdb "github.com/hashicorp/go-memdb"
	"github.com/wdullaer/dd-dns/dns"
	"github.com/wdullaer/dd-dns/stringslice"
	"github.com/wdullaer/dd-dns/types"
	"go.uber.org/zap"
)

const tableName = "dns-mapping"

type memoryRecord struct {
	Name          string
	IP            string
	RawIP         net.IP
	ContainerList []string
}

// MemoryStore implements the Store interface using an ephemeral in memory database
type MemoryStore struct {
	db     *memdb.MemDB
	logger *zap.SugaredLogger
}

// NewMemoryStore returns a new instance of a MemoryStore
func NewMemoryStore(logger *zap.SugaredLogger) (*MemoryStore, error) {
	schema := &memdb.DBSchema{
		Tables: map[string]*memdb.TableSchema{
			tableName: &memdb.TableSchema{
				Name: tableName,
				Indexes: map[string]*memdb.IndexSchema{
					"id": &memdb.IndexSchema{
						Name:    "id",
						Unique:  true,
						Indexer: &memdb.CompoundIndex{Indexes: []memdb.Indexer{&memdb.StringFieldIndex{Field: "Name"}, &memdb.StringFieldIndex{Field: "IP"}}},
					},
					"containerid": &memdb.IndexSchema{
						Name:    "containerid",
						Unique:  true,
						Indexer: &memdb.StringSliceFieldIndex{Field: "ContainerList"},
					},
				},
			},
		},
	}

	db, err := memdb.NewMemDB(schema)
	if err != nil {
		return nil, err
	}
	return &MemoryStore{db: db, logger: logger.Named("memory-store")}, nil
}

// CleanUp is a no-op for the MemoryStore
func (*MemoryStore) CleanUp() {}

// InsertMapping registers that the ContainerID of the DNSMapping supports an A record
// In case the A record is not present in the current state, the callback will be executed
// which should create it at the DNSProvider
// TODO: maybe pass a dns.Provider, rather than a generic callback
func (store *MemoryStore) InsertMapping(mapping *types.DNSMapping, cb func(*types.DNSMapping) error) error {
	txn := store.db.Txn(true)
	defer txn.Abort()

	rawRecord, err := txn.First(tableName, "id", mapping.Name, mapping.IP.String())
	if err != nil {
		return err
	}

	if rawRecord == nil {
		if err = cb(mapping); err != nil {
			return err
		}
		err = txn.Insert(tableName, &memoryRecord{
			Name:          mapping.Name,
			IP:            mapping.IP.String(),
			RawIP:         mapping.IP,
			ContainerList: []string{mapping.ContainerID},
		})
		if err != nil {
			return err
		}
		txn.Commit()
		return nil
	}

	record := rawRecord.(*memoryRecord)

	if !stringslice.Contains(record.ContainerList, mapping.ContainerID) {
		if err = txn.Delete(tableName, record); err != nil {
			return err
		}
		updated := &memoryRecord{
			Name:          record.Name,
			IP:            record.IP,
			RawIP:         record.RawIP,
			ContainerList: append(append([]string(nil), record.ContainerList...), mapping.ContainerID),
		}
		if err = txn.Insert(tableName, updated); err != nil {
			return err
		}
	}

	txn.Commit()
	return nil
}

// RemoveMapping removes the ContainerID from the list backing the A record
// In case this was the last ContainerID in the list, the callback will be executed
// to remove the A record from the DNSProvider
func (store *MemoryStore) RemoveMapping(mapping *types.DNSMapping, cb func(*types.DNSMapping) error) error {
	txn := store.db.Txn(true)
	defer txn.Abort()

	rawRecord, err := txn.First(tableName, "containerid", mapping.ContainerID)
	if err != nil {
		return err
	}
	if rawRecord == nil {
		store.logger.Warnw("Trying to remove non-existing DNS-container mapping. (containerID: %s)", "containerID", mapping.ContainerID)
		return nil
	}

	if err = txn.Delete(tableName, rawRecord); err != nil {
		return err
	}

	record := rawRecord.(*memoryRecord)
	remaining := stringslice.RemoveFirst(append([]string(nil), record.ContainerList...), mapping.ContainerID)

	if len(remaining) == 0 {
		if err = cb(mapping); err != nil {
			return err
		}
	} else {
		updated := &memoryRecord{
			Name:          record.Name,
			IP:            record.IP,
			RawIP:         record.RawIP,
			ContainerList: remaining,
		}
		if err = txn.Insert(tableName, updated); err != nil {
			return err
		}
	}

	txn.Commit()
	return nil
}

// ReplaceMappings will replace the current list of DNSMappings with the supplied list
// It will interact with the dns.Provider to ensure the remote state is in sync
// It will perform a diff with the current state to minimize the amount of API calls to the dns.Provider
func (store *MemoryStore) ReplaceMappings(mappings []*types.DNSMapping, provider dns.Provider) error {
	txn := store.db.Txn(false)
	defer txn.Abort()

	iterator, err := txn.Get(tableName, "id")
	if err != nil {
		return err
	}

	missingItems := []*types.DNSMapping{}
	for item := iterator.Next(); item != nil; item = iterator.Next() {
		record := item.(*memoryRecord)
		for _, containerID := range record.ContainerList {
			mapping := &types.DNSMapping{
				Name:        record.Name,
				IP:          record.RawIP,
				ContainerID: containerID,
			}
			if types.HasDNSMapping(mappings, mapping) {
				continue
			}
			missingItems = append(missingItems, mapping)
		}
	}

	for i := range mappings {
		err := store.InsertMapping(mappings[i], provider.AddHostnameMapping)
		if err != nil {
			return err
		}
	}

	for i := range missingItems {
		err := store.RemoveMapping(missingItems[i], provider.RemoveHostnameMapping)
		if err != nil {
			return err
		}
	}

	return nil
}
