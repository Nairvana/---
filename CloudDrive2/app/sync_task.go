package app

import "time"

// SyncConfig 同步配置
type SyncConfig struct {
	RootPath        string   // 同步根目录
	SyncMode        string   // "bidirectional", "upload-only", "download-only"
	ExcludePatterns []string // 排除的文件名模式（通配符）
}

// SyncTask 同步任务
type SyncTask struct {
	Type        string // "upload", "download", "delete", "rename"
	LocalPath   string
	CloudDocID  string
	NewName     string // rename 时使用
	ParentDocID string // 上传时的父目录 docid
	RetryCount  int
	Priority    int // 0=高, 1=中, 2=低
}

// SyncRecord 同步状态记录（存储在 BoltDB）
type SyncRecord struct {
	LocalPath  string    `json:"localPath"`
	CloudDocID string    `json:"cloudDocId"`
	CloudRev   string    `json:"cloudRev"`
	LocalMD5   string    `json:"localMd5"`
	CloudMD5   string    `json:"cloudMd5"`
	LastSync   time.Time `json:"lastSync"`
	Status     string    `json:"status"` // "synced", "uploading", "downloading", "conflict"
	IsDir      bool      `json:"isDir"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modifiedAt"`
}

// SyncStatus 全局同步状态（推送到前端）
type SyncStatus struct {
	TotalFiles   int       `json:"totalFiles"`
	SyncedFiles  int       `json:"syncedFiles"`
	Uploading    int       `json:"uploading"`
	Downloading  int       `json:"downloading"`
	Conflict     int       `json:"conflict"`
	IsRunning    bool      `json:"isRunning"`
	CurrentFile  string    `json:"currentFile"`
	LastSyncTime time.Time `json:"lastSyncTime"`
	Progress     float64   `json:"progress"` // 0-100
}

// FileInfo 用于文件列表扫描
type FileInfo struct {
	RelPath string
	DocID   string
	MD5     string
	Size    int64
	IsDir   bool
}
