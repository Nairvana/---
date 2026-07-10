package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"go.etcd.io/bbolt"
)

const stateDBName = "sync_state.db"

// SyncStateDB 状态存储
type SyncStateDB struct {
	db   *bbolt.DB
	path string
}

// NewSyncStateDB 创建状态存储
func NewSyncStateDB(syncRoot string) (*SyncStateDB, error) {
	// 存储在 .clouddrive 隐藏目录下
	dbPath := filepath.Join(syncRoot, ".clouddrive", stateDBName)
	if err := os.MkdirAll(filepath.Dir(dbPath), 0755); err != nil {
		return nil, err
	}
	db, err := bbolt.Open(dbPath, 0600, nil)
	if err != nil {
		return nil, err
	}
	// 创建 bucket
	err = db.Update(func(tx *bbolt.Tx) error {
		_, err := tx.CreateBucketIfNotExists([]byte("records"))
		return err
	})
	if err != nil {
		return nil, err
	}
	return &SyncStateDB{db: db, path: dbPath}, nil
}

// Close 关闭数据库
func (s *SyncStateDB) Close() error {
	return s.db.Close()
}

// Get 获取单个记录
func (s *SyncStateDB) Get(localPath string) (*SyncRecord, error) {
	var record SyncRecord
	err := s.db.View(func(tx *bbolt.Tx) error {
		bucket := tx.Bucket([]byte("records"))
		if bucket == nil {
			return fmt.Errorf("bucket not found")
		}
		data := bucket.Get([]byte(localPath))
		if data == nil {
			return nil // 不存在
		}
		return json.Unmarshal(data, &record)
	})
	if err != nil {
		return nil, err
	}
	return &record, nil
}

// Set 保存记录
func (s *SyncStateDB) Set(record *SyncRecord) error {
	return s.db.Update(func(tx *bbolt.Tx) error {
		bucket := tx.Bucket([]byte("records"))
		if bucket == nil {
			return fmt.Errorf("bucket not found")
		}
		data, err := json.Marshal(record)
		if err != nil {
			return err
		}
		return bucket.Put([]byte(record.LocalPath), data)
	})
}

// Delete 删除记录
func (s *SyncStateDB) Delete(localPath string) error {
	return s.db.Update(func(tx *bbolt.Tx) error {
		bucket := tx.Bucket([]byte("records"))
		if bucket == nil {
			return fmt.Errorf("bucket not found")
		}
		return bucket.Delete([]byte(localPath))
	})
}

// GetAll 获取所有记录
func (s *SyncStateDB) GetAll() ([]*SyncRecord, error) {
	var records []*SyncRecord
	err := s.db.View(func(tx *bbolt.Tx) error {
		bucket := tx.Bucket([]byte("records"))
		if bucket == nil {
			return nil
		}
		return bucket.ForEach(func(k, v []byte) error {
			var record SyncRecord
			if err := json.Unmarshal(v, &record); err != nil {
				return err
			}
			records = append(records, &record)
			return nil
		})
	})
	return records, err
}

// GetByCloudDocID 通过云端 docid 查询
func (s *SyncStateDB) GetByCloudDocID(docid string) (*SyncRecord, error) {
	records, err := s.GetAll()
	if err != nil {
		return nil, err
	}
	for _, r := range records {
		if r.CloudDocID == docid {
			return r, nil
		}
	}
	return nil, nil
}
