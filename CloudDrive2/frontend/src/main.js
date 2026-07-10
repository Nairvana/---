import './style.css';

// ==================== 状态管理 ====================
const navHistory = [];
let autoRefreshInterval = null;
let currentDocId = null;
let rootDocId = null;

// 上传/下载任务存储
const uploadTasks = new Map();
const downloadTasks = new Map();

// 右键菜单和选择状态
let contextMenuTarget = null;
let selectedItems = [];

// 同步面板状态
let syncPanelVisible = false;

// 排除规则面板状态
let excludePanelVisible = false;

// ==================== 工具函数 ====================

function formatSize(bytes) {
    if (!bytes || bytes <= 0) return '-';
    if (bytes < 1024) return bytes + ' B';
    if (bytes < 1024 * 1024) return (bytes / 1024).toFixed(2) + ' KB';
    return (bytes / (1024 * 1024)).toFixed(2) + ' MB';
}

function formatTime(timestamp) {
    if (!timestamp) return '-';
    const ms = timestamp > 1000000000000 ? Math.floor(timestamp / 1000) : timestamp;
    const date = new Date(ms);
    return date.toLocaleString('zh-CN', {
        year: 'numeric',
        month: '2-digit',
        day: '2-digit',
        hour: '2-digit',
        minute: '2-digit'
    });
}

function escapeHtml(text) {
    const div = document.createElement('div');
    div.textContent = text;
    return div.innerHTML;
}

function getStatusText(status) {
    const map = {
        'waiting': '等待中',
        'preupload': '秒传检测',
        'uploading': '上传中',
        'confirming': '确认中',
        'completed': '完成',
        'error': '失败',
        'cancelled': '已取消',
        'processing': '处理中',
        'downloading': '下载中'
    };
    return map[status] || status;
}

function showStatus(elementId, message, isError = false) {
    const el = document.getElementById(elementId);
    if (el) {
        el.innerText = message;
        el.style.color = isError ? '#ff6b6b' : isError === false ? '#51cf66' : '#333';
    }
}

// ==================== Toast 通知 ====================
function showToast(message, type = 'success') {
    const toast = document.createElement('div');
    toast.className = `toast toast-${type}`;
    toast.textContent = message;
    document.body.appendChild(toast);
    setTimeout(() => {
        toast.style.opacity = '0';
        toast.style.transition = 'opacity 0.3s';
        setTimeout(() => toast.remove(), 300);
    }, 3000);
}

// ==================== 右键菜单与选择管理 ====================

function showContextMenu(e, item) {
    e.preventDefault();
    contextMenuTarget = item;
    const menu = document.getElementById('contextMenu');
    if (!menu) return;
    const isDir = item.isDir || false;
    const downloadItem = menu.querySelector('[data-action="download"]');
    const openItem = menu.querySelector('[data-action="open"]');
    if (downloadItem) downloadItem.style.display = isDir ? 'none' : 'block';
    if (openItem) openItem.style.display = isDir ? 'block' : 'none';
    const deleteItem = menu.querySelector('[data-action="delete"]');
    if (deleteItem) {
        deleteItem.textContent = selectedItems.length > 1 ? `🗑️ 批量删除 (${selectedItems.length}项)` : '🗑️ 删除';
    }
    const x = Math.min(e.clientX, window.innerWidth - 200);
    const y = Math.min(e.clientY, window.innerHeight - 150);
    menu.style.left = x + 'px';
    menu.style.top = y + 'px';
    menu.style.display = 'block';
}

function hideContextMenu() {
    const menu = document.getElementById('contextMenu');
    if (menu) menu.style.display = 'none';
}

function toggleSelection(item, event) {
    if (event.ctrlKey || event.metaKey) {
        const idx = selectedItems.findIndex(i => i.docid === item.docid);
        if (idx >= 0) {
            selectedItems.splice(idx, 1);
        } else {
            selectedItems.push({ ...item });
        }
    } else {
        selectedItems = [{ ...item }];
    }
    updateSelectionUI();
}

function clearSelection() {
    selectedItems = [];
    updateSelectionUI();
}

function updateSelectionUI() {
    const statusRight = document.getElementById('status-right');
    if (statusRight) {
        statusRight.textContent = selectedItems.length > 0 ? `已选择 ${selectedItems.length} 项` : '';
    }
    document.querySelectorAll('.file-item').forEach(el => {
        const docid = el.dataset.docid;
        el.classList.toggle('selected', selectedItems.some(i => i.docid === docid));
    });
}

// ==================== 删除功能 ====================

async function deleteItem(item) {
    if (!item || !item.docid) return;
    const isDir = item.isDir || false;
    const confirmMsg = `确定要删除 "${item.name}" 吗？\n${isDir ? '此操作将递归删除文件夹内所有内容！\n' : ''}此操作不可恢复！`;
    if (!confirm(confirmMsg)) return;
    try {
        await window.go.app.App.DeleteFile(item.docid);
        showToast(`✅ 已删除: ${item.name}`, 'success');
        refreshCurrentDirectory();
    } catch (err) {
        showToast(`❌ 删除失败: ${err.message || '未知错误'}`, 'error');
    }
}

async function deleteSelected() {
    if (selectedItems.length === 0) return;
    const names = selectedItems.map(i => i.name).join('\n');
    if (!confirm(`确定要删除以下 ${selectedItems.length} 个项目吗？\n\n${names}\n\n此操作不可恢复！`)) return;
    let success = 0, fail = 0;
    for (const item of selectedItems) {
        try {
            await window.go.app.App.DeleteFile(item.docid);
            success++;
        } catch (err) {
            fail++;
        }
    }
    showToast(`✅ 成功 ${success} 个${fail > 0 ? `，失败 ${fail} 个` : ''}`, fail > 0 ? 'warning' : 'success');
    selectedItems = [];
    refreshCurrentDirectory();
}

// ==================== 自动刷新管理 ====================

function clearAutoRefresh() {
    if (autoRefreshInterval) {
        console.log('[AutoRefresh] 清除定时器');
        clearInterval(autoRefreshInterval);
        autoRefreshInterval = null;
    }
    currentDocId = null;
}

function startAutoRefresh(docid) {
    clearAutoRefresh();
    if (!docid) return;
    currentDocId = docid;
    
    window.go.app.App.WatchDirectory(docid, getCurrentDirName())
        .then(() => console.log('[AutoRefresh] 已注册目录实时监控'))
        .catch(err => console.error('[AutoRefresh] 注册监控失败:', err));
    
    autoRefreshInterval = setInterval(() => {
        console.log('[AutoRefresh] 备用轮询检查');
        refreshCurrentDirectory();
    }, 30000);
}

function refreshCurrentDirectory() {
    if (!currentDocId) return;
    loadDirectory(currentDocId, false);
}

function getCurrentDirName() {
    if (navHistory.length === 0) return '根目录';
    return navHistory[navHistory.length - 1].name;
}

// ==================== 导航和面包屑 ====================

function updateBreadcrumb() {
    const breadcrumbEl = document.getElementById('breadcrumb');
    if (!breadcrumbEl) return;
    if (navHistory.length === 0) {
        breadcrumbEl.innerHTML = '<span>根目录</span>';
        return;
    }
    let html = '<span class="breadcrumb-item" data-index="-1">根目录</span>';
    navHistory.forEach((item, index) => {
        html += ' <span style="color: #ccc;">/</span> ';
        if (index === navHistory.length - 1) {
            html += `<span class="breadcrumb-current">${escapeHtml(item.name)}</span>`;
        } else {
            html += `<span class="breadcrumb-item" data-index="${index}">${escapeHtml(item.name)}</span>`;
        }
    });
    breadcrumbEl.innerHTML = html;
    breadcrumbEl.querySelectorAll('.breadcrumb-item').forEach(item => {
        item.addEventListener('click', () => {
            const index = parseInt(item.dataset.index);
            navigateBackTo(index);
        });
    });
}

function updateBackButton() {
    const backBtn = document.getElementById('btn-back');
    if (backBtn) backBtn.disabled = navHistory.length === 0;
}

function updateStatusBar(fileCount) {
    document.getElementById('status-left').textContent = `${fileCount} 个项目`;
}

// ==================== 目录加载和渲染 ====================

function loadDirectory(docid, addToHistory = true, name = '') {
    const fileListEl = document.getElementById('fileList');
    if (fileListEl) fileListEl.innerHTML = '<div class="loading">加载中...</div>';

    window.go.app.App.GetFileList(docid)
        .then(data => {
            if (addToHistory && name) {
                navHistory.push({ docid, name });
            }
            currentDocId = docid;
            updateBreadcrumb();
            updateBackButton();
            renderFileList(data);
            if (addToHistory) {
                startAutoRefresh(docid);
            }
        })
        .catch(err => {
            console.error('[LoadDirectory] 错误:', err);
            if (fileListEl) {
                fileListEl.innerHTML = `<div class="loading" style="color: #ff6b6b;">加载失败: ${err.message || err}</div>`;
            }
        });
}

function renderFileList(data) {
    const fileListEl = document.getElementById('fileList');
    if (!fileListEl) return;
    fileListEl.innerHTML = '';

    const dirs = data && data.dirs ? data.dirs : [];
    const files = data && data.files ? data.files : [];
    updateStatusBar(dirs.length + files.length);

    if (dirs.length === 0 && files.length === 0) {
        fileListEl.innerHTML = `
            <div class="empty-state">
                <div class="empty-state-icon">📂</div>
                <div>该目录为空</div>
            </div>
        `;
        return;
    }

    dirs.forEach(dir => {
        const item = createFileItem(dir, true);
        fileListEl.appendChild(item);
    });
    files.forEach(file => {
        const item = createFileItem(file, false);
        fileListEl.appendChild(item);
    });
}

function createFileItem(item, isDir) {
    const container = document.createElement('div');
    container.className = 'file-item';
    const icon = isDir ? '📁' : '📄';
    const name = escapeHtml(item.name || '未命名');
    const size = isDir ? '-' : formatSize(item.size);
    const time = formatTime(item.modified || item.create_time);
    container.innerHTML = `
        <span class="file-icon">${icon}</span>
        <span class="file-name" title="${name}">${name}</span>
        <span class="file-size">${size}</span>
        <span class="file-time">${time}</span>
        <div class="file-actions">
            <button>${isDir ? '打开' : '下载'}</button>
        </div>
    `;

    // 单击：进入选择模式（支持 Ctrl 多选）
    container.addEventListener('click', (e) => {
        if (e.target.tagName === 'BUTTON') return;
        toggleSelection({ ...item, isDir }, e);
        updateSelectionUI();
    });

    // 双击：文件夹打开目录
    container.addEventListener('dblclick', (e) => {
        if (isDir && item.docid) {
            loadDirectory(item.docid, true, item.name);
        }
    });

    // 右键菜单
    container.addEventListener('contextmenu', (e) => {
        if (!selectedItems.some(i => i.docid === item.docid)) {
            selectedItems = [{ ...item, isDir }];
            updateSelectionUI();
        }
        showContextMenu(e, { ...item, isDir });
    });

    // 操作按钮：打开/下载
    const actionBtn = container.querySelector('.file-actions button');
    actionBtn.addEventListener('click', (e) => {
        e.stopPropagation();
        if (isDir && item.docid) {
            loadDirectory(item.docid, true, item.name);
        } else {
            handleDownload(item);
        }
    });

    container.dataset.docid = item.docid || '';
    return container;
}

// ==================== 导航功能 ====================

function navigateBack() {
    if (navHistory.length === 0) return;
    navHistory.pop();
    updateBreadcrumb();
    updateBackButton();
    if (navHistory.length === 0) {
        if (rootDocId) {
            loadDirectory(rootDocId, false);
            startAutoRefresh(rootDocId);
        }
    } else {
        const target = navHistory[navHistory.length - 1];
        loadDirectory(target.docid, false);
        startAutoRefresh(target.docid);
    }
}

function navigateBackTo(index) {
    if (index === -1) {
        navHistory.length = 0;
        updateBreadcrumb();
        updateBackButton();
        if (rootDocId) {
            loadDirectory(rootDocId, false);
            startAutoRefresh(rootDocId);
        }
        return;
    }
    navHistory.length = index + 1;
    updateBreadcrumb();
    updateBackButton();
    const target = navHistory[index];
    loadDirectory(target.docid, false);
    startAutoRefresh(target.docid);
}

function handleManualRefresh() {
    navHistory.length = 0;
    updateBreadcrumb();
    updateBackButton();
    if (rootDocId) {
        loadDirectory(rootDocId, false);
        startAutoRefresh(rootDocId);
    }
}

// ==================== 文件操作 ====================

async function handleDownload(item) {
    console.log('[Download] 开始下载文件:', item);
    if (!item.docid) {
        alert('文件信息不完整，缺少 docid');
        return;
    }
    let rev = item.rev || '';
    if (!rev) {
        console.log('[Download] 文件缺少 rev，尝试通过 metadata 获取...');
        try {
            const metadata = await window.go.app.App.GetFileMetadata(item.docid);
            if (metadata && metadata.rev) {
                rev = metadata.rev;
                console.log('[Download] 获取到 rev:', rev);
            } else {
                alert('无法获取文件版本信息');
                return;
            }
        } catch (err) {
            console.error('[Download] 获取 metadata 失败:', err);
            alert('获取文件信息失败: ' + err.message);
            return;
        }
    }

    try {
        const savePath = await window.go.app.App.SelectSavePath(item.name);
        if (!savePath) {
            console.log('[Download] 用户取消保存');
            return;
        }
        console.log('[Download] 保存路径:', savePath);

        const taskId = await window.go.app.App.AddDownloadTask(
            item.docid,
            rev,
            item.name,
            item.size || 0,
            savePath
        );
        if (taskId) {
            console.log('[Download] 任务已添加:', taskId);
            refreshDownloadTasks();
            expandTransferPanel();
        } else {
            alert('添加下载任务失败');
        }
    } catch (err) {
        console.error('[Download] 错误:', err);
        alert('下载出错: ' + err.message);
    }
}

async function handleUpload() {
    console.log('[Upload] 选择文件上传');
    if (!currentDocId) {
        alert('请先进入一个目录');
        return;
    }
    try {
        const filePaths = await window.go.app.App.SelectFiles();
        if (!filePaths || filePaths.length === 0) {
            console.log('[Upload] 用户取消选择');
            return;
        }
        console.log(`[Upload] 选择了 ${filePaths.length} 个文件:`, filePaths);
        let successCount = 0;
        for (const filePath of filePaths) {
            const taskId = await window.go.app.App.AddUploadTask(filePath, currentDocId);
            if (taskId) {
                console.log('[Upload] 任务已添加:', taskId);
                successCount++;
            } else {
                console.warn('[Upload] 添加任务失败:', filePath);
            }
        }
        console.log(`[Upload] 成功添加 ${successCount}/${filePaths.length} 个任务`);
        refreshUploadTasks();
        expandTransferPanel();
    } catch (err) {
        console.error('[Upload] 错误:', err);
        alert('上传出错: ' + err);
    }
}

function handleNewFolder() {
    if (!currentDocId) {
        alert('请先进入一个目录');
        return;
    }
    const name = prompt('请输入新文件夹名称:', '新建文件夹');
    if (!name || name.trim() === '') return;

    const fileListEl = document.getElementById('fileList');
    if (fileListEl) fileListEl.innerHTML = '<div class="loading">正在创建文件夹...</div>';

    window.go.app.App.CreateFolder(currentDocId, name.trim())
        .then(data => {
            console.log('[CreateFolder] 创建成功，刷新列表');
            renderFileList(data);
            updateStatusBar((data.dirs?.length || 0) + (data.files?.length || 0));
        })
        .catch(err => {
            console.error('[CreateFolder] 错误:', err);
            alert('创建文件夹失败: ' + (err.message || err));
            if (currentDocId) loadDirectory(currentDocId, false);
        });
}

// ==================== 传输面板 ====================

function expandTransferPanel() {
    const panel = document.getElementById('transferPanel');
    if (panel && !panel.classList.contains('expanded')) {
        panel.classList.add('expanded');
        panel.classList.remove('collapsed');
        const toggle = document.querySelector('.transfer-toggle');
        if (toggle) toggle.textContent = '▲';
    }
}

function renderUploadList() {
    const container = document.getElementById('uploadListContainer');
    if (!container) return;
    if (uploadTasks.size === 0) {
        container.innerHTML = '<div style="color: #999; text-align: center; padding: 10px;">暂无上传任务</div>';
        return;
    }
    let html = '';
    uploadTasks.forEach((task, id) => {
        const statusText = getStatusText(task.status);
        const showProgress = task.status !== 'completed' && task.status !== 'error' && task.status !== 'cancelled';
        const progress = task.progress || 0;
        html += `
            <div class="transfer-item" data-task-id="${id}">
                <div class="transfer-info">
                    <div class="transfer-name">⬆ ${escapeHtml(task.fileName)} - ${statusText}</div>
                    ${showProgress ? `
                    <div class="transfer-progress">
                        <div class="transfer-progress-bar" style="width: ${progress}%;"></div>
                    </div>
                    ` : ''}
                </div>
                <div class="transfer-status">
                    ${task.status === 'error' ? '<span style="color: #ff6b6b;">失败</span>' :
                      task.status === 'completed' ? '<span style="color: #28a745;">完成</span>' :
                      task.status === 'cancelled' ? '<span style="color: #999;">已取消</span>' :
                      progress + '%'}
                </div>
                ${task.status !== 'completed' && task.status !== 'error' && task.status !== 'cancelled' ? `
                <button class="cancel-upload-btn" data-task-id="${id}" style="margin-left: 10px; padding: 2px 8px; font-size: 12px; cursor: pointer;">取消</button>
                ` : ''}
            </div>
        `;
    });
    container.innerHTML = html;
    container.querySelectorAll('.cancel-upload-btn').forEach(btn => {
        btn.addEventListener('click', (e) => {
            e.stopPropagation();
            cancelUpload(btn.dataset.taskId);
        });
    });
}

function renderDownloadList() {
    const container = document.getElementById('downloadListContainer');
    if (!container) return;
    if (downloadTasks.size === 0) {
        container.innerHTML = '<div style="color: #999; text-align: center; padding: 10px;">暂无下载任务</div>';
        return;
    }
    let html = '';
    downloadTasks.forEach((task, id) => {
        const statusText = getStatusText(task.status);
        const showProgress = task.status !== 'completed' && task.status !== 'error' && task.status !== 'cancelled';
        const progress = task.progress || 0;
        const speed = task.speed || '';
        const downloaded = task.downloaded || 0;
        const total = task.totalBytes || 0;
        html += `
            <div class="transfer-item download-task" data-task-id="${id}">
                <div class="transfer-info">
                    <div class="transfer-name">⬇ ${escapeHtml(task.fileName)} - ${statusText}</div>
                    ${showProgress ? `
                    <div class="transfer-progress">
                        <div class="transfer-progress-bar" style="width: ${progress}%;"></div>
                    </div>
                    <div style="font-size: 12px; color: #666;">${formatSize(downloaded)} / ${formatSize(total)} ${speed ? '· ' + speed : ''}</div>
                    ` : ''}
                </div>
                <div class="transfer-status">
                    ${task.status === 'error' ? '<span style="color: #ff6b6b;">失败</span>' :
                      task.status === 'completed' ? '<span style="color: #28a745;">完成</span>' :
                      task.status === 'cancelled' ? '<span style="color: #999;">已取消</span>' :
                      progress + '%'}
                </div>
                ${task.status !== 'completed' && task.status !== 'error' && task.status !== 'cancelled' ? `
                <button class="cancel-download-btn" data-task-id="${id}" style="margin-left: 10px; padding: 2px 8px; font-size: 12px; cursor: pointer;">取消</button>
                ` : ''}
            </div>
        `;
    });
    container.innerHTML = html;
    container.querySelectorAll('.cancel-download-btn').forEach(btn => {
        btn.addEventListener('click', (e) => {
            e.stopPropagation();
            cancelDownload(btn.dataset.taskId);
        });
    });
}

function cancelUpload(taskId) {
    window.go.app.App.CancelUpload(taskId)
        .then(success => { if (success) console.log('[Upload] 已取消:', taskId); })
        .catch(err => console.error('[Upload] 取消失败:', err));
}

function cancelDownload(taskId) {
    window.go.app.App.CancelDownload(taskId)
        .then(success => { if (success) console.log('[Download] 已取消:', taskId); })
        .catch(err => console.error('[Download] 取消失败:', err));
}

function refreshUploadTasks() {
    window.go.app.App.GetUploadTasks()
        .then(tasks => {
            uploadTasks.clear();
            tasks.forEach(t => uploadTasks.set(t.id, t));
            renderUploadList();
            updateTransferTitle();
        })
        .catch(err => console.error('[Upload] 获取任务列表失败:', err));
}

function refreshDownloadTasks() {
    window.go.app.App.GetDownloadTasks()
        .then(tasks => {
            downloadTasks.clear();
            tasks.forEach(t => downloadTasks.set(t.id, t));
            renderDownloadList();
            updateTransferTitle();
        })
        .catch(err => console.error('[Download] 获取任务列表失败:', err));
}

function updateTransferTitle() {
    const titleEl = document.querySelector('.transfer-title');
    if (!titleEl) return;
    const activeUpload = Array.from(uploadTasks.values()).filter(
        t => t.status !== 'completed' && t.status !== 'error' && t.status !== 'cancelled'
    ).length;
    const activeDownload = Array.from(downloadTasks.values()).filter(
        t => t.status !== 'completed' && t.status !== 'error' && t.status !== 'cancelled'
    ).length;
    titleEl.textContent = `传输任务 (${activeUpload + activeDownload})`;
}

function initTransferPanel() {
    const header = document.getElementById('transferHeader');
    const panel = document.getElementById('transferPanel');
    const toggle = header?.querySelector('.transfer-toggle');
    if (header && panel) {
        header.addEventListener('click', () => {
            const isExpanded = panel.classList.toggle('expanded');
            panel.classList.toggle('collapsed', !isExpanded);
            if (toggle) toggle.textContent = isExpanded ? '▲' : '▼';
        });
    }
    const content = document.querySelector('.transfer-content');
    if (content) {
        content.innerHTML = `
            <div class="transfer-section-title">⬆ 上传任务</div>
            <div id="uploadListContainer" style="margin-bottom: 20px;"></div>
            <div class="transfer-section-title">⬇ 下载任务</div>
            <div id="downloadListContainer"></div>
        `;
    }
    refreshUploadTasks();
    refreshDownloadTasks();
}

// ==================== 实时事件监听 ====================

function initTransferEvents() {
    if (window.runtime && window.runtime.EventsOn) {
        window.runtime.EventsOn('upload:progress', (data) => {
            uploadTasks.set(data.taskId, data);
            renderUploadList();
            updateTransferTitle();
        });
        window.runtime.EventsOn('download:progress', (data) => {
            downloadTasks.set(data.taskId, data);
            renderDownloadList();
            updateTransferTitle();
        });
        window.runtime.EventsOn('directory:changed', (data) => {
            console.log('[Directory Monitor] 检测到目录变化:', data);
            if (data.docid === currentDocId) {
                showDirectoryChangeNotification(data);
                setTimeout(() => refreshCurrentDirectory(), 500);
            }
        });
        console.log('[Events] 已注册所有事件监听');
    }
}

function showDirectoryChangeNotification(data) {
    const statusRight = document.getElementById('status-right');
    if (statusRight) {
        const originalText = statusRight.textContent;
        statusRight.textContent = `🔔 ${data.name} 有${data.change}文件`;
        statusRight.style.color = '#007bff';
        setTimeout(() => {
            statusRight.textContent = originalText;
            statusRight.style.color = '';
        }, 3000);
    }
}

// ==================== 凭证管理 ====================

function initCredentialBar() {
    const header = document.getElementById('credentialBarHeader');
    const content = document.getElementById('credentialBarContent');
    const icon = document.getElementById('credentialToggleIcon');
    if (header && content && icon) {
        header.addEventListener('click', () => {
            const isExpanded = content.classList.toggle('expanded');
            icon.textContent = isExpanded ? '▲' : '▼';
        });
    }
}

async function handleUpdateCredential() {
    const newTokenEl = document.getElementById('newCredentialInput');
    const newRefreshTokenEl = document.getElementById('newRefreshTokenInput');
    if (!newTokenEl) return;
    const token = newTokenEl.value.trim();
    const refreshToken = newRefreshTokenEl ? newRefreshTokenEl.value.trim() : '';
    if (!token) {
        showStatus('updateCredentialStatus', '请输入新的 Token', true);
        return;
    }
    showStatus('updateCredentialStatus', '正在验证...');
    window.go.app.App.UpdateCredential(token, refreshToken)
        .then(msg => {
            if (msg && msg.includes('成功')) {
                showStatus('updateCredentialStatus', '✅ ' + msg, false);
                newTokenEl.value = '';
                if (newRefreshTokenEl) newRefreshTokenEl.value = '';
                setTimeout(() => {
                    alert('凭证更新成功');
                }, 500);
            } else {
                showStatus('updateCredentialStatus', msg || '更新失败', true);
            }
        })
        .catch(err => {
            showStatus('updateCredentialStatus', '更新失败: ' + (err.message || err), true);
        });
}

function handleRefreshToken() {
    showStatus('updateCredentialStatus', '正在刷新...');
    window.go.app.App.RefreshToken()
        .then(msg => {
            if (msg && msg.includes('成功')) {
                showStatus('updateCredentialStatus', msg, false);
            } else {
                showStatus('updateCredentialStatus', msg || '刷新失败', true);
            }
        })
        .catch(err => {
            showStatus('updateCredentialStatus', '刷新失败: ' + (err.message || err), true);
        });
}

// ==================== 登录 ====================

function handleLogin() {
    const inputEl = document.getElementById('credentialInput');
    const refreshInputEl = document.getElementById('refreshTokenInput');
    if (!inputEl) return;
    const token = inputEl.value.trim();
    const refreshToken = refreshInputEl ? refreshInputEl.value.trim() : '';
    if (!token) {
        showStatus('credentialStatus', '凭证不能为空', true);
        return;
    }
    showStatus('credentialStatus', '正在验证...');
    window.go.app.App.SaveCredential(token, refreshToken)
        .then(msg => {
            if (msg && msg.includes('成功')) {
                showStatus('credentialStatus', msg, false);
                setTimeout(() => {
                    switchToMainApp();
                    initMainApp();
                }, 500);
            } else {
                showStatus('credentialStatus', msg || '验证失败', true);
            }
        })
        .catch(err => {
            showStatus('credentialStatus', '保存失败: ' + (err.message || err), true);
        });
}

// ==================== 主应用初始化 ====================

function switchToMainApp() {
    document.getElementById('settings').style.display = 'none';
    document.getElementById('mainApp').style.display = 'flex';
}

function initMainApp() {
    window.go.app.App.GetRootDocID()
        .then(docid => {
            rootDocId = docid;
            loadDirectory(docid, false);
            startAutoRefresh(docid);
        })
        .catch(err => {
            console.error('[InitMainApp] 错误:', err);
        });
}

// ==================== 同步面板管理 ====================

function toggleSyncPanel() {
    syncPanelVisible = !syncPanelVisible;
    const panel = document.getElementById('syncPanel');
    const overlay = document.getElementById('syncOverlay');
    if (panel) {
        panel.style.display = syncPanelVisible ? 'block' : 'none';
    }
    if (overlay) {
        overlay.style.display = syncPanelVisible ? 'block' : 'none';
    }
    const btn = document.getElementById('btn-sync');
    if (btn) {
        btn.classList.toggle('active', syncPanelVisible);
    }
}

// ==================== 同步控制函数 ====================

async function handleStartSync() {
    const rootPath = document.getElementById('syncRootPath').value.trim();
    if (!rootPath) {
        alert('请先设置同步目录');
        return;
    }
    try {
        const result = await window.go.app.App.StartSync(rootPath);
        alert(result);
    } catch (err) {
        alert('启动同步失败: ' + err.message);
    }
}

async function handleStopSync() {
    console.log('[Sync] handleStopSync 被调用');
    try {
        const result = await window.go.app.App.StopSync();
        console.log('[Sync] StopSync 返回:', result);
        alert(result);
    } catch (err) {
        console.error('[Sync] 停止同步失败:', err);
        alert('停止同步失败: ' + err.message);
    }
}

async function handleBrowseSyncDir() {
    try {
        const path = await window.go.app.App.SelectDirectory();
        if (path) {
            document.getElementById('syncRootPath').value = path;
        }
    } catch (err) {
        console.error('[Sync] 选择目录失败:', err);
        alert('选择目录失败: ' + err.message);
    }
}

// ==================== 应用初始化 ====================

function initApp() {
    console.log('[Init] 初始化应用...');
    initCredentialBar();
    initTransferPanel();
    initTransferEvents();

    // 工具栏按钮
    document.getElementById('btn-back')?.addEventListener('click', navigateBack);
    document.getElementById('btn-refresh')?.addEventListener('click', handleManualRefresh);
    document.getElementById('btn-upload')?.addEventListener('click', handleUpload);
    document.getElementById('btn-new-folder')?.addEventListener('click', handleNewFolder);

    // 凭证管理
    document.getElementById('updateCredentialBtn')?.addEventListener('click', handleUpdateCredential);
    document.getElementById('refreshTokenBtn')?.addEventListener('click', handleRefreshToken);
    document.getElementById('saveCredentialBtn')?.addEventListener('click', handleLogin);

    // 同步功能
    document.getElementById('btn-sync')?.addEventListener('click', toggleSyncPanel);
    document.getElementById('closeSyncPanel')?.addEventListener('click', toggleSyncPanel);
    document.getElementById('syncOverlay')?.addEventListener('click', toggleSyncPanel);
    document.getElementById('btnStartSync')?.addEventListener('click', handleStartSync);
    document.getElementById('btnStopSync')?.addEventListener('click', handleStopSync);
    document.getElementById('btnBrowseSyncDir')?.addEventListener('click', handleBrowseSyncDir);

    // 排除列表
    document.getElementById('btn-exclude-toggle')?.addEventListener('click', toggleExcludePanel);
    document.getElementById('exclude-close')?.addEventListener('click', toggleExcludePanel);
    document.getElementById('excludeInput')?.addEventListener('keydown', (e) => {
        if (e.key === 'Enter') addExcludeFolder();
    });

    // 检查连接状态
    window.go.app.App.CheckConnection()
        .then(connected => {
            if (connected) {
                switchToMainApp();
                initMainApp();
            }
        })
        .catch(err => {
            console.error('[Init] 检查连接失败:', err);
        });

    // 右键菜单全局事件
    document.addEventListener('click', (e) => {
        if (!e.target.closest('.context-menu')) hideContextMenu();
    });

    document.addEventListener('click', (e) => {
        const menuItem = e.target.closest('.context-menu-item');
        if (!menuItem) return;
        const action = menuItem.dataset.action;
        hideContextMenu();
        switch (action) {
            case 'delete':
                if (selectedItems.length > 1) deleteSelected();
                else if (contextMenuTarget) deleteItem(contextMenuTarget);
                break;
            case 'download':
                if (contextMenuTarget) handleDownload(contextMenuTarget);
                break;
            case 'open':
                if (contextMenuTarget && contextMenuTarget.isDir) {
                    loadDirectory(contextMenuTarget.docid, true, contextMenuTarget.name);
                }
                break;
        }
    });

    document.addEventListener('keydown', (e) => {
        if (e.key === 'Delete' && selectedItems.length > 0) {
            if (selectedItems.length === 1) deleteItem(selectedItems[0]);
            else deleteSelected();
        }
        if (e.key === 'Escape') {
            hideContextMenu();
            clearSelection();
        }
    });
}

// ==================== 排除列表管理 ====================

function toggleExcludePanel() {
    excludePanelVisible = !excludePanelVisible;
    const panel = document.getElementById('excludePanel');
    if (panel) {
        panel.style.display = excludePanelVisible ? 'block' : 'none';
    }
    const btn = document.getElementById('btn-exclude-toggle');
    if (btn) {
        btn.classList.toggle('active', excludePanelVisible);
    }
    if (excludePanelVisible) {
        refreshExcludeList();
    }
}

function refreshExcludeList() {
    window.go.app.App.GetExcludeFolders()
        .then(folders => {
            const container = document.getElementById('excludeList');
            if (!container) return;
            if (!folders || folders.length === 0) {
                container.innerHTML = '<div style="color:#666; font-size:13px; text-align:center; padding:8px 0;">暂无排除项</div>';
                return;
            }
            let html = '';
            folders.forEach(f => {
                html += `
                    <div style="display:flex; justify-content:space-between; align-items:center; padding:4px 0; border-bottom:1px solid #2a2a3a;">
                        <span style="font-size:13px; color:#ccc;">${escapeHtml(f)}</span>
                        <button class="exclude-del-btn" data-folder="${escapeHtml(f)}" style="background:none; border:none; color:#666; cursor:pointer; font-size:14px;">✕</button>
                    </div>
                `;
            });
            container.innerHTML = html;
            container.querySelectorAll('.exclude-del-btn').forEach(btn => {
                btn.addEventListener('click', () => {
                    const folder = btn.dataset.folder;
                    removeExcludeFolder(folder);
                });
            });
        })
        .catch(err => console.error('[Exclude] 获取列表失败:', err));
}

async function addExcludeFolder() {
    const input = document.getElementById('excludeInput');
    const folder = input.value.trim();
    if (!folder) {
        showToast('请输入文件夹名', 'warning');
        return;
    }
    if (folder.includes('..') || folder.startsWith('/')) {
        showToast('无效的文件夹名', 'error');
        return;
    }
    try {
        const result = await window.go.app.App.AddExcludeFolder(folder);
        showToast(result, 'success');
        input.value = '';
        refreshExcludeList();
    } catch (err) {
        showToast('添加失败: ' + err.message, 'error');
    }
}

async function removeExcludeFolder(folder) {
    try {
        const result = await window.go.app.App.RemoveExcludeFolder(folder);
        showToast(result, 'success');
        refreshExcludeList();
    } catch (err) {
        showToast('删除失败: ' + err.message, 'error');
    }
}

// ==================== 启动应用 ====================
if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', initApp);
} else {
    initApp();
}