package main

import (
	"flag"
	"os"
	"strings"
	"time"
)

// Config 存储 MCP Sidecar 网关的全部运行配置
type Config struct {
	Port         string        // 本地监听端口，如 :8084
	UpstreamURL  string        // 上游主网关地址，如 http://127.0.0.1:8083
	APIKey       string        // 访问上游网关所需的 API Key (可选)
	BaseURL      string        // 对外暴露的基准 URL (可选，留空则自动从请求头提取)
	MediaCacheDir string       // 媒体缓存落盘目录
	MediaTTL     time.Duration // 媒体缓存文件有效保留期
}

func loadConfig() *Config {
	cfg := &Config{
		Port:          ":8084",
		UpstreamURL:   "http://127.0.0.1:8083",
		APIKey:        "",
		BaseURL:       "",
		MediaCacheDir: "./media_cache",
		MediaTTL:      24 * time.Hour,
	}

	// 环境变量覆盖
	if envPort := os.Getenv("MCP_PORT"); envPort != "" {
		if !strings.HasPrefix(envPort, ":") {
			envPort = ":" + envPort
		}
		cfg.Port = envPort
	}
	if envUp := os.Getenv("UPSTREAM_URL"); envUp != "" {
		cfg.UpstreamURL = strings.TrimRight(envUp, "/")
	}
	if envKey := os.Getenv("GEMINI_API_KEY"); envKey != "" {
		cfg.APIKey = envKey
	}
	if envBase := os.Getenv("BASE_URL"); envBase != "" {
		cfg.BaseURL = strings.TrimRight(envBase, "/")
	}
	if envDir := os.Getenv("MEDIA_CACHE_DIR"); envDir != "" {
		cfg.MediaCacheDir = envDir
	}

	// 命令行参数覆盖（最高优先级）
	portFlag := flag.String("port", "", "MCP service listen port (e.g. 8084 or :8084)")
	upFlag := flag.String("upstream", "", "Upstream gemini-web2api gateway URL (default: http://127.0.0.1:8083)")
	keyFlag := flag.String("api-key", "", "API Key for authenticating with upstream gateway")
	baseFlag := flag.String("base-url", "", "Public Base URL for generated media links")
	dirFlag := flag.String("media-dir", "", "Local filesystem directory for media cache")
	flag.Parse()

	if *portFlag != "" {
		p := *portFlag
		if !strings.HasPrefix(p, ":") {
			p = ":" + p
		}
		cfg.Port = p
	}
	if *upFlag != "" {
		cfg.UpstreamURL = strings.TrimRight(*upFlag, "/")
	}
	if *keyFlag != "" {
		cfg.APIKey = *keyFlag
	}
	if *baseFlag != "" {
		cfg.BaseURL = strings.TrimRight(*baseFlag, "/")
	}
	if *dirFlag != "" {
		cfg.MediaCacheDir = *dirFlag
	}

	return cfg
}
