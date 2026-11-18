package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestMCPSidecarServer(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "mcp_test_*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	cfg := &Config{
		Port:          ":8084",
		UpstreamURL:   "http://127.0.0.1:8083",
		BaseURL:       "http://127.0.0.1:8084",
		MediaCacheDir: tempDir,
		MediaTTL:      time.Hour,
	}

	mc, err := newMediaCache(cfg.MediaCacheDir, cfg.MediaTTL)
	if err != nil {
		t.Fatalf("Failed to create media cache: %v", err)
	}

	srv := newServer(cfg, mc)
	router := srv.routes()

	// 1. 测试 GET /health
	reqHealth := httptest.NewRequest("GET", "/health", nil)
	wHealth := httptest.NewRecorder()
	router.ServeHTTP(wHealth, reqHealth)
	if wHealth.Code != http.StatusOK {
		t.Errorf("Expected 200 for /health, got %d", wHealth.Code)
	}

	// 2. 测试 POST /mcp initialize
	initPayload := map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]interface{}{
			"protocolVersion": "2025-06-18",
		},
	}
	initBytes, _ := json.Marshal(initPayload)
	reqInit := httptest.NewRequest("POST", "/mcp", bytes.NewReader(initBytes))
	wInit := httptest.NewRecorder()
	router.ServeHTTP(wInit, reqInit)

	if wInit.Code != http.StatusOK {
		t.Errorf("Expected 200 for initialize, got %d", wInit.Code)
	}

	var initResp rpcResponse
	if err := json.Unmarshal(wInit.Body.Bytes(), &initResp); err != nil {
		t.Fatalf("Failed to parse initialize response: %v", err)
	}
	resMap, ok := initResp.Result.(map[string]interface{})
	if !ok || resMap["protocolVersion"] != "2025-06-18" {
		t.Errorf("Unexpected initialize result: %v", initResp.Result)
	}

	// 3. 测试 tools/list
	listPayload := map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/list",
	}
	listBytes, _ := json.Marshal(listPayload)
	reqList := httptest.NewRequest("POST", "/mcp", bytes.NewReader(listBytes))
	wList := httptest.NewRecorder()
	router.ServeHTTP(wList, reqList)

	var listResp rpcResponse
	if err := json.Unmarshal(wList.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("Failed to parse tools/list response: %v", err)
	}
	toolsList, ok := listResp.Result.(map[string]interface{})["tools"].([]interface{})
	if !ok || len(toolsList) != 6 {
		t.Errorf("Expected 6 tools in tools/list, got %d", len(toolsList))
	}

	// 4. 测试 MediaCache 保存与短链访问
	sampleData := []byte("fake_audio_stream_data_for_testing")
	item, err := mc.Save(sampleData, "audio/mpeg")
	if err != nil {
		t.Fatalf("MediaCache Save failed: %v", err)
	}
	if !strings.HasSuffix(item.FileName, ".mp3") {
		t.Errorf("Expected .mp3 extension, got %s", item.FileName)
	}

	// 请求该静态短链
	reqMedia := httptest.NewRequest("GET", "/media/"+item.FileName, nil)
	wMedia := httptest.NewRecorder()
	router.ServeHTTP(wMedia, reqMedia)
	if wMedia.Code != http.StatusOK {
		t.Errorf("Expected 200 for media download, got %d", wMedia.Code)
	}
	if wMedia.Header().Get("Content-Type") != "audio/mpeg" {
		t.Errorf("Expected audio/mpeg Content-Type, got %s", wMedia.Header().Get("Content-Type"))
	}
}

func TestNormalizeMusicPrompt(t *testing.T) {
	case1 := "A gentle lo-fi beat with piano"
	norm1 := normalizeMusicPrompt(case1)
	if !strings.HasPrefix(norm1, "Create instrumental music:") {
		t.Errorf("Expected prefix added, got: %s", norm1)
	}

	case2 := "Create instrumental music: Synthwave retro 80s"
	norm2 := normalizeMusicPrompt(case2)
	if norm2 != case2 {
		t.Errorf("Expected unchanged, got: %s", norm2)
	}
}

func TestExtractImageRefs(t *testing.T) {
	args1 := map[string]interface{}{
		"image_url": "http://example.com/single.jpg",
	}
	refs1 := extractImageRefs(args1)
	if len(refs1) != 1 || refs1[0] != "http://example.com/single.jpg" {
		t.Errorf("Expected single URL extracted, got %v", refs1)
	}

	args2 := map[string]interface{}{
		"image_urls": []interface{}{
			"http://example.com/1.jpg",
			"http://example.com/2.jpg",
		},
	}
	refs2 := extractImageRefs(args2)
	if len(refs2) != 2 {
		t.Errorf("Expected 2 URLs extracted, got %v", refs2)
	}
}

func TestIsHDRequested(t *testing.T) {
	tests := []struct {
		name   string
		args   map[string]interface{}
		prompt string
		want   bool
	}{
		{
			name:   "default standard prompt",
			args:   map[string]interface{}{},
			prompt: "a cute orange cat sitting on a rug",
			want:   false,
		},
		{
			name:   "chinese standard prompt",
			args:   map[string]interface{}{},
			prompt: "一只可爱的小猫咪在草地上玩耍",
			want:   false,
		},
		{
			name:   "arg high_quality true",
			args:   map[string]interface{}{"high_quality": true},
			prompt: "a cute orange cat",
			want:   true,
		},
		{
			name:   "arg hd true",
			args:   map[string]interface{}{"hd": true},
			prompt: "a cute orange cat",
			want:   true,
		},
		{
			name:   "arg upscale true string",
			args:   map[string]interface{}{"upscale": "true"},
			prompt: "a cute orange cat",
			want:   true,
		},
		{
			name:   "arg quality hd",
			args:   map[string]interface{}{"quality": "hd"},
			prompt: "a cute orange cat",
			want:   true,
		},
		{
			name:   "prompt with 高清",
			args:   map[string]interface{}{},
			prompt: "画一张赛博朋克城市的高清壁纸",
			want:   true,
		},
		{
			name:   "prompt with 超清",
			args:   map[string]interface{}{},
			prompt: "超清逼真的风景照，日出雪山",
			want:   true,
		},
		{
			name:   "prompt with 4K",
			args:   map[string]interface{}{},
			prompt: "futuristic spaceship in deep space, 4k resolution",
			want:   true,
		},
		{
			name:   "prompt with 2.7K",
			args:   map[string]interface{}{},
			prompt: "mountain landscape 2.7k",
			want:   true,
		},
		{
			name:   "prompt with word containing hd (shadow, dashboard) should NOT trigger HD",
			args:   map[string]interface{}{},
			prompt: "a car with an advanced dashboard casting a long shadow",
			want:   false,
		},
		{
			name:   "prompt with standalone hd",
			args:   map[string]interface{}{},
			prompt: "a stunning portrait, hd",
			want:   true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := isHDRequested(tc.args, tc.prompt)
			if got != tc.want {
				t.Errorf("isHDRequested(%v, %q) = %v; want %v", tc.args, tc.prompt, got, tc.want)
			}
		})
	}
}
