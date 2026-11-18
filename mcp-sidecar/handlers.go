package main

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

// DataURI 正则，用于提取 Base64 媒体
var dataURIPattern = regexp.MustCompile(`data:([^;]+);base64,([A-Za-z0-9+/=]+)`)

// HandlerManager 统一协调工具调用、状态机与上游通信
type HandlerManager struct {
	cfg          *Config
	mediaCache   *MediaCache
	httpClient   *http.Client
	musicJobs    *MusicJobManager
	videoMu      sync.RWMutex
	cachedVideos map[string]*MediaItem
}

func newHandlerManager(cfg *Config, mc *MediaCache) *HandlerManager {
	return &HandlerManager{
		cfg:          cfg,
		mediaCache:   mc,
		httpClient:   &http.Client{Timeout: 900 * time.Second},
		musicJobs:    newMusicJobManager(cfg, mc),
		cachedVideos: make(map[string]*MediaItem),
	}
}

// ---------------------- 1. 联网搜索 (web_search) ----------------------

func (hm *HandlerManager) handleWebSearch(query string) (string, error) {
	// 向主网关的 /mcp 接口发起透传请求
	url := hm.cfg.UpstreamURL + "/mcp"
	payload := map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      time.Now().UnixNano(),
		"method":  "tools/call",
		"params": map[string]interface{}{
			"name":      "web_search",
			"arguments": map[string]interface{}{"query": query},
		},
	}
	bodyBytes, _ := json.Marshal(payload)
	req, err := http.NewRequest("POST", url, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if hm.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+hm.cfg.APIKey)
	}

	resp, err := hm.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("upstream web_search request failed: %w", err)
	}
	defer resp.Body.Close()

	respData, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}

	var rpcResp struct {
		Result struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(respData, &rpcResp); err != nil {
		return "", fmt.Errorf("failed to parse upstream search response: %w", err)
	}
	if rpcResp.Error != nil {
		return "", fmt.Errorf("upstream search error: %s", rpcResp.Error.Message)
	}
	if len(rpcResp.Result.Content) > 0 {
		return rpcResp.Result.Content[0].Text, nil
	}

	return "", fmt.Errorf("upstream returned empty search result")
}

// ---------------------- 2. 生图处理 (generate_image) ----------------------

var hdPromptRegex = regexp.MustCompile(`(?i)(?:高清|超清|超高清|原画|高画质|高分辨率|\b(?:hd|uhd|4k|8k|2\.7k|high[- ]res|high[- ]resolution|high[- ]def|high[- ]definition|upscale|upscaled)\b)`)

func isHDRequested(args map[string]interface{}, prompt string) bool {
	if args != nil {
		for _, key := range []string{"high_quality", "hd", "upscale"} {
			if val, ok := args[key]; ok {
				switch v := val.(type) {
				case bool:
					if v {
						return true
					}
				case string:
					vLower := strings.ToLower(strings.TrimSpace(v))
					if vLower == "true" || vLower == "1" || vLower == "yes" {
						return true
					}
				}
			}
		}
		if q, ok := args["quality"].(string); ok {
			qLower := strings.ToLower(strings.TrimSpace(q))
			if qLower == "hd" || qLower == "high" || qLower == "2.7k" || qLower == "4k" {
				return true
			}
		}
	}
	return hdPromptRegex.MatchString(prompt)
}

func (hm *HandlerManager) handleGenerateImage(prompt string, refs []string, baseURL string, isHD bool) (map[string]interface{}, error) {
	// 构建发往主网关 OpenAI 兼容接口的 Messages
	var userContent []interface{}
	userContent = append(userContent, map[string]interface{}{
		"type": "text",
		"text": prompt,
	})

	for _, ref := range refs {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			continue
		}
		userContent = append(userContent, map[string]interface{}{
			"type": "image_url",
			"image_url": map[string]interface{}{
				"url": ref,
			},
		})
	}

	model := "gemini-image"
	if isHD {
		model = "gemini-image-hd"
	}

	chatReq := map[string]interface{}{
		"model":   model,
		"upscale": isHD,
		"messages": []map[string]interface{}{
			{
				"role":    "user",
				"content": userContent,
			},
		},
	}

	rawText, err := hm.callUpstreamChat(chatReq)
	if err != nil {
		return nil, fmt.Errorf("image generation failed: %w", err)
	}

	// 从返回文本或 Markdown 中提取 base64
	mimeType, imgBytes, err := extractMediaFromResponse(rawText, "image")
	if err != nil {
		return nil, fmt.Errorf("failed to extract image artifact: %w (upstream response: %s)", err, rawText)
	}

	item, err := hm.mediaCache.Save(imgBytes, mimeType)
	if err != nil {
		return nil, fmt.Errorf("failed to cache generated image: %w", err)
	}

	quality := "standard"
	resolution := "standard (fast)"
	if isHD {
		quality = "hd"
		resolution = "2.7K HD (upscaled)"
	}

	shortURL := fmt.Sprintf("%s/media/%s", baseURL, item.FileName)
	result := map[string]interface{}{
		"status":       "completed",
		"quality":      quality,
		"resolution":   resolution,
		"url":          shortURL,
		"image_url":    shortURL,
		"content_url":  shortURL,
		"download_url": shortURL,
		"mime_type":    item.MimeType,
		"size_bytes":   item.Size,
		"markdown":     fmt.Sprintf("![Generated Image](%s)", shortURL),
		"instructions": "The generated image has been converted to a lightweight HTTP URL. " +
			"Embed this image directly in your markdown response using: " + fmt.Sprintf("![Generated Image](%s)", shortURL),
	}
	return result, nil
}

// ---------------------- 4. 音乐异步任务状态机 ----------------------

type MusicJob struct {
	ID          string    `json:"id"`
	JobID       string    `json:"job_id"`
	Prompt      string    `json:"prompt"`
	Status      string    `json:"status"` // processing, completed, failed
	URL         string    `json:"url,omitempty"`
	AudioURL    string    `json:"audio_url,omitempty"`
	ContentURL  string    `json:"content_url,omitempty"`
	DownloadURL string    `json:"download_url,omitempty"`
	Markdown    string    `json:"markdown,omitempty"`
	SizeBytes   int64     `json:"size_bytes,omitempty"`
	MimeType    string    `json:"mime_type,omitempty"`
	Error       string    `json:"error,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	EndedAt     time.Time `json:"ended_at,omitempty"`
}

type MusicJobManager struct {
	cfg        *Config
	mediaCache *MediaCache
	httpClient *http.Client
	mu         sync.RWMutex
	jobs       map[string]*MusicJob
}

func newMusicJobManager(cfg *Config, mc *MediaCache) *MusicJobManager {
	return &MusicJobManager{
		cfg:        cfg,
		mediaCache: mc,
		httpClient: &http.Client{Timeout: 900 * time.Second},
		jobs:       make(map[string]*MusicJob),
	}
}

func (mj *MusicJobManager) CreateTask(prompt, baseURL string) (*MusicJob, error) {
	prompt = normalizeMusicPrompt(prompt)
	jobID := generateUUID("music")

	job := &MusicJob{
		ID:        jobID,
		JobID:     jobID,
		Prompt:    prompt,
		Status:    "processing",
		CreatedAt: time.Now(),
	}

	mj.mu.Lock()
	mj.jobs[jobID] = job
	mj.mu.Unlock()

	// 异步执行
	go func() {
		chatReq := map[string]interface{}{
			"model": "gemini-music",
			"messages": []map[string]interface{}{
				{
					"role":    "user",
					"content": prompt,
				},
			},
		}

		bodyBytes, _ := json.Marshal(chatReq)
		req, err := http.NewRequest("POST", mj.cfg.UpstreamURL+"/v1/chat/completions", bytes.NewReader(bodyBytes))
		if err != nil {
			mj.failJob(jobID, err.Error())
			return
		}
		req.Header.Set("Content-Type", "application/json")
		if mj.cfg.APIKey != "" {
			req.Header.Set("Authorization", "Bearer "+mj.cfg.APIKey)
		}

		resp, err := mj.httpClient.Do(req)
		if err != nil {
			mj.failJob(jobID, "upstream network error: "+err.Error())
			return
		}
		defer resp.Body.Close()

		respData, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			mj.failJob(jobID, fmt.Sprintf("upstream returned %d: %s", resp.StatusCode, string(respData)))
			return
		}

		var chatResp struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if err := json.Unmarshal(respData, &chatResp); err != nil || len(chatResp.Choices) == 0 {
			mj.failJob(jobID, "failed to parse upstream chat response")
			return
		}

		rawText := chatResp.Choices[0].Message.Content
		mimeType, audioBytes, err := extractMediaFromResponse(rawText, "audio")
		if err != nil {
			mj.failJob(jobID, "failed to extract audio: "+err.Error()+" (raw: "+rawText+")")
			return
		}

		item, err := mj.mediaCache.Save(audioBytes, mimeType)
		if err != nil {
			mj.failJob(jobID, "failed to cache audio: "+err.Error())
			return
		}

		shortURL := fmt.Sprintf("%s/media/%s", baseURL, item.FileName)
		mj.mu.Lock()
		job.Status = "completed"
		job.URL = shortURL
		job.AudioURL = shortURL
		job.ContentURL = shortURL
		job.DownloadURL = shortURL
		job.SizeBytes = item.Size
		job.MimeType = item.MimeType
		job.Markdown = fmt.Sprintf("[Audio Track](%s)", shortURL)
		job.EndedAt = time.Now()
		mj.mu.Unlock()
		log.Printf("[MusicJob] Job %s completed successfully -> %s", jobID, shortURL)
	}()

	return job, nil
}

func (mj *MusicJobManager) GetStatus(jobID string) (*MusicJob, error) {
	mj.mu.RLock()
	defer mj.mu.RUnlock()
	job, ok := mj.jobs[jobID]
	if !ok {
		return nil, fmt.Errorf("music task not found: %s", jobID)
	}
	return job, nil
}

func (mj *MusicJobManager) failJob(jobID, errMsg string) {
	mj.mu.Lock()
	defer mj.mu.Unlock()
	if job, ok := mj.jobs[jobID]; ok {
		job.Status = "failed"
		job.Error = errMsg
		job.EndedAt = time.Now()
		log.Printf("[MusicJob] Job %s failed: %s", jobID, errMsg)
	}
}

// ---------------------- 5. 视频任务处理 (create/get_video) ----------------------

func (hm *HandlerManager) handleCreateVideoTask(prompt, size, inputRef string) (map[string]interface{}, error) {
	url := hm.cfg.UpstreamURL + "/v1/videos"

	if size == "" {
		size = "1280x720"
	}

	payload := map[string]interface{}{
		"model":  "gemini-video",
		"prompt": prompt,
		"size":   size,
	}
	if inputRef != "" {
		payload["input_reference"] = inputRef
	}

	bodyBytes, _ := json.Marshal(payload)
	req, err := http.NewRequest("POST", url, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if hm.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+hm.cfg.APIKey)
	}

	resp, err := hm.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("upstream video task creation failed: %w", err)
	}
	defer resp.Body.Close()

	respData, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("upstream video task failed with %d: %s", resp.StatusCode, string(respData))
	}

	var res map[string]interface{}
	if err := json.Unmarshal(respData, &res); err != nil {
		return nil, fmt.Errorf("failed to parse upstream video response: %w", err)
	}
	if id, ok := res["id"].(string); ok && id != "" {
		res["job_id"] = id
	}
	return res, nil
}

func (hm *HandlerManager) handleGetVideoStatus(jobID string, baseURL string) (map[string]interface{}, error) {
	url := fmt.Sprintf("%s/v1/videos/%s", hm.cfg.UpstreamURL, jobID)

	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	if hm.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+hm.cfg.APIKey)
	}

	resp, err := hm.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("upstream get video status failed: %w", err)
	}
	defer resp.Body.Close()

	respData, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("upstream status failed with %d: %s", resp.StatusCode, string(respData))
	}

	var res map[string]interface{}
	if err := json.Unmarshal(respData, &res); err != nil {
		return nil, fmt.Errorf("failed to parse video status response: %w", err)
	}

	res["id"] = jobID
	res["job_id"] = jobID

	// 若任务完成，拉取视频存入本地 mediaCache，生成公网可用且支持 Range 流式播放的直链
	if status, ok := res["status"].(string); ok && (status == "completed" || status == "succeeded") {
		var item *MediaItem

		hm.videoMu.RLock()
		if existing, ok := hm.cachedVideos[jobID]; ok {
			item = existing
		}
		hm.videoMu.RUnlock()

		if item == nil {
			contentURL := fmt.Sprintf("%s/v1/videos/%s/content", hm.cfg.UpstreamURL, jobID)
			cReq, cErr := http.NewRequest("GET", contentURL, nil)
			if cErr == nil {
				if hm.cfg.APIKey != "" {
					cReq.Header.Set("Authorization", "Bearer "+hm.cfg.APIKey)
				}
				cResp, cErr2 := hm.httpClient.Do(cReq)
				if cErr2 == nil {
					defer cResp.Body.Close()
					if cResp.StatusCode == http.StatusOK {
						data, readErr := io.ReadAll(cResp.Body)
						if readErr == nil && len(data) > 0 {
							saved, saveErr := hm.mediaCache.Save(data, "video/mp4")
							if saveErr == nil {
								item = saved
								hm.videoMu.Lock()
								hm.cachedVideos[jobID] = item
								hm.videoMu.Unlock()
							}
						}
					}
				}
			}
		}

		if item != nil {
			videoURL := fmt.Sprintf("%s/media/%s", baseURL, item.FileName)
			res["status"] = "completed"
			res["url"] = videoURL
			res["video_url"] = videoURL
			res["content_url"] = videoURL
			res["download_url"] = videoURL
			res["size_bytes"] = item.Size
			res["mime_type"] = item.MimeType
			res["markdown"] = fmt.Sprintf("[Download MP4 Video](%s)", videoURL)
		}
	}

	return res, nil
}

// ---------------------- 辅助工具函数 ----------------------

func (hm *HandlerManager) callUpstreamChat(reqData map[string]interface{}) (string, error) {
	url := hm.cfg.UpstreamURL + "/v1/chat/completions"
	bodyBytes, _ := json.Marshal(reqData)

	req, err := http.NewRequest("POST", url, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if hm.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+hm.cfg.APIKey)
	}
	if upscale, ok := reqData["upscale"].(bool); ok {
		if upscale {
			req.Header.Set("X-Image-Upscale", "true")
		} else {
			req.Header.Set("X-Image-Upscale", "false")
		}
	}

	resp, err := hm.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	respData, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("upstream returned status %d: %s", resp.StatusCode, string(respData))
	}

	var chatResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(respData, &chatResp); err != nil {
		return "", fmt.Errorf("unmarshal error: %w", err)
	}
	if chatResp.Error != nil {
		return "", fmt.Errorf("%s", chatResp.Error.Message)
	}
	if len(chatResp.Choices) == 0 {
		return "", fmt.Errorf("empty choices from upstream")
	}

	return chatResp.Choices[0].Message.Content, nil
}

func extractMediaFromResponse(text, targetType string) (string, []byte, error) {
	matches := dataURIPattern.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return "", nil, fmt.Errorf("no base64 data URI found in response")
	}

	for _, m := range matches {
		mime := m[1]
		b64 := m[2]
		if targetType == "image" && strings.HasPrefix(mime, "image/") {
			data, err := base64.StdEncoding.DecodeString(b64)
			return mime, data, err
		}
		if targetType == "audio" && (strings.HasPrefix(mime, "audio/") || strings.Contains(mime, "mpeg")) {
			data, err := base64.StdEncoding.DecodeString(b64)
			return mime, data, err
		}
	}

	// 容错取第一个
	mime := matches[0][1]
	data, err := base64.StdEncoding.DecodeString(matches[0][2])
	return mime, data, err
}

func normalizeMusicPrompt(prompt string) string {
	p := strings.TrimSpace(prompt)
	lower := strings.ToLower(p)
	if strings.HasPrefix(lower, "create instrumental music:") ||
		strings.HasPrefix(lower, "generate a song:") ||
		strings.HasPrefix(lower, "compose music:") ||
		strings.HasPrefix(lower, "generate music:") {
		return p
	}
	return "Create instrumental music: " + p
}

func generateUUID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%s_%s_%d", prefix, hex.EncodeToString(b), time.Now().UnixNano()%100000)
}
