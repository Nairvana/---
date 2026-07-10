package app

import (
	"context"
	"sync"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// StatusEmitter 状态推送器
type StatusEmitter struct {
	ctx      context.Context
	status   *SyncStatus
	statusMu sync.RWMutex
}

// NewStatusEmitter 创建状态推送器
func NewStatusEmitter(ctx context.Context) *StatusEmitter {
	return &StatusEmitter{
		ctx: ctx,
		status: &SyncStatus{
			IsRunning: false,
		},
	}
}

// Update 更新状态并推送
func (se *StatusEmitter) Update(fn func(*SyncStatus)) {
	se.statusMu.Lock()
	defer se.statusMu.Unlock()
	fn(se.status)
	// 计算进度
	if se.status.TotalFiles > 0 {
		se.status.Progress = float64(se.status.SyncedFiles) / float64(se.status.TotalFiles) * 100
	}
	runtime.EventsEmit(se.ctx, "sync:status", se.status)
}

// Get 获取当前状态（只读副本）
func (se *StatusEmitter) Get() *SyncStatus {
	se.statusMu.RLock()
	defer se.statusMu.RUnlock()
	// 返回副本
	status := *se.status
	return &status
}

// Emit 手动推送当前状态
func (se *StatusEmitter) Emit() {
	se.statusMu.RLock()
	defer se.statusMu.RUnlock()
	runtime.EventsEmit(se.ctx, "sync:status", se.status)
}
