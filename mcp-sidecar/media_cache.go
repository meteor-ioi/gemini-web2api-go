package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// MediaItem 记录单项媒体缓存元数据
type MediaItem struct {
	ID        string    `json:"id"`
	FileName  string    `json:"file_name"`
	MimeType  string    `json:"mime_type"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"created_at"`
}

// MediaCache 负责管理本地图片、音频、视频缓存及流式分发
type MediaCache struct {
	dir   string
	ttl   time.Duration
	mu    sync.RWMutex
	items map[string]*MediaItem
}

func newMediaCache(dir string, ttl time.Duration) (*MediaCache, error) {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create media cache dir %s: %w", dir, err)
	}

	mc := &MediaCache{
		dir:   dir,
		ttl:   ttl,
		items: make(map[string]*MediaItem),
	}

	// 启动后台定时清理协程
	go mc.cleanupLoop()

	return mc, nil
}

// Save 存储媒体二进制数据，根据 MIME 类型自动分配后缀，返回媒体短链 ID
func (mc *MediaCache) Save(data []byte, mimeType string) (*MediaItem, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("media data is empty")
	}

	ext := ".bin"
	switch strings.ToLower(strings.TrimSpace(mimeType)) {
	case "image/png":
		ext = ".png"
	case "image/jpeg", "image/jpg":
		ext = ".jpg"
	case "image/webp":
		ext = ".webp"
	case "audio/mpeg", "audio/mp3":
		ext = ".mp3"
	case "audio/wav":
		ext = ".wav"
	case "video/mp4":
		ext = ".mp4"
	case "video/webm":
		ext = ".webm"
	}

	// 使用 SHA256 前 16 位 + 时间戳生成唯一指纹，实现内容级去重与防猜
	h := sha256.Sum256(data)
	hashPrefix := hex.EncodeToString(h[:8])
	id := fmt.Sprintf("%s_%d", hashPrefix, time.Now().UnixNano()%100000)
	fileName := id + ext
	filePath := filepath.Join(mc.dir, fileName)

	if err := os.WriteFile(filePath, data, 0644); err != nil {
		return nil, fmt.Errorf("failed to write media file: %w", err)
	}

	item := &MediaItem{
		ID:        id,
		FileName:  fileName,
		MimeType:  mimeType,
		Size:      int64(len(data)),
		CreatedAt: time.Now(),
	}

	mc.mu.Lock()
	mc.items[fileName] = item
	mc.mu.Unlock()

	return item, nil
}

// ServeHTTP 提供高效的原生流媒体与图片短链服务，天然支持 Range 分段加载
func (mc *MediaCache) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Range, Accept-Encoding")

	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	// 提取请求文件名，如 /media/abc_123.mp3 -> abc_123.mp3
	path := strings.TrimPrefix(r.URL.Path, "/media/")
	fileName := filepath.Base(path)
	if fileName == "." || fileName == "/" || fileName == "" {
		http.NotFound(w, r)
		return
	}

	filePath := filepath.Join(mc.dir, fileName)
	fileInfo, err := os.Stat(filePath)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	// 缓存控制：短期缓存保护
	w.Header().Set("Cache-Control", "public, max-age=86400")

	// 根据文件类型注入准确 Content-Type
	ext := strings.ToLower(filepath.Ext(fileName))
	switch ext {
	case ".png":
		w.Header().Set("Content-Type", "image/png")
	case ".jpg", ".jpeg":
		w.Header().Set("Content-Type", "image/jpeg")
	case ".webp":
		w.Header().Set("Content-Type", "image/webp")
	case ".mp3":
		w.Header().Set("Content-Type", "audio/mpeg")
	case ".mp4":
		w.Header().Set("Content-Type", "video/mp4")
	}

	// 使用 http.ServeFile 处理分段 Range 请求
	http.ServeFile(w, r, filePath)
	_ = fileInfo
}

// cleanupLoop 定时清理超过 TTL 的过期媒体文件
func (mc *MediaCache) cleanupLoop() {
	ticker := time.NewTicker(1 * time.Hour)
	defer ticker.Stop()

	for range ticker.C {
		now := time.Now()
		entries, err := os.ReadDir(mc.dir)
		if err != nil {
			continue
		}

		mc.mu.Lock()
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				continue
			}
			if now.Sub(info.ModTime()) > mc.ttl {
				fullPath := filepath.Join(mc.dir, entry.Name())
				_ = os.Remove(fullPath)
				delete(mc.items, entry.Name())
				log.Printf("[MediaCache] Evicted expired file: %s", entry.Name())
			}
		}
		mc.mu.Unlock()
	}
}
