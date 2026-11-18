package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
)

const defaultMcpProtocolVersion = "2025-06-18"
const serverVersion = "1.0.0"

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  interface{}     `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Server 整合 HTTP 路由与 MCP 协议栈
type Server struct {
	cfg        *Config
	mediaCache *MediaCache
	handlers   *HandlerManager
}

func newServer(cfg *Config, mc *MediaCache) *Server {
	return &Server{
		cfg:        cfg,
		mediaCache: mc,
		handlers:   newHandlerManager(cfg, mc),
	}
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()

	// 1. 标准 MCP 端点
	mux.HandleFunc("/mcp", s.handleMCP)

	// 2. 媒体短链分发端点 (免鉴权静态高速访问，支持 Range)
	mux.HandleFunc("/media/", s.mediaCache.ServeHTTP)

	// 3. 健康检查与状态展示
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"status":   "ok",
			"service":  "mcp-sidecar-gateway",
			"version":  serverVersion,
			"upstream": s.cfg.UpstreamURL,
		})
	})

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintf(w, "MCP Sidecar Gateway v%s is running.\n- MCP Endpoint: POST /mcp\n- Media Base: GET /media/\n- Upstream: %s\n",
			serverVersion, s.cfg.UpstreamURL)
	})

	return mux
}

func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	// CORS 跨域支持
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, Mcp-Session-Id, MCP-Protocol-Version")

	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method == http.MethodGet {
		w.Header().Set("Allow", "POST")
		http.Error(w, "MCP endpoint requires POST (Streamable HTTP)", http.StatusMethodNotAllowed)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	if err != nil {
		writeRPCError(w, nil, -32700, "failed to read body")
		return
	}

	var req rpcRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeRPCError(w, nil, -32700, "json parse error")
		return
	}

	baseURL := s.getBaseURL(r)
	resp := s.dispatch(&req, baseURL)
	if resp == nil {
		// 通知类型请求（无 id）按规范回 202
		w.WriteHeader(http.StatusAccepted)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *Server) dispatch(req *rpcRequest, baseURL string) *rpcResponse {
	// 通知类请求不回响应体
	if len(req.ID) == 0 {
		return nil
	}

	ok := func(result interface{}) *rpcResponse {
		return &rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: result}
	}
	fail := func(code int, msg string) *rpcResponse {
		return &rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: code, Message: msg}}
	}

	switch req.Method {
	case "initialize":
		ver := defaultMcpProtocolVersion
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if json.Unmarshal(req.Params, &p) == nil && p.ProtocolVersion != "" {
			ver = p.ProtocolVersion
		}
		return ok(map[string]interface{}{
			"protocolVersion": ver,
			"capabilities": map[string]interface{}{
				"tools": map[string]interface{}{},
			},
			"serverInfo": map[string]interface{}{
				"name":    "gemini-mcp-sidecar",
				"version": serverVersion,
			},
		})

	case "tools/list":
		return ok(map[string]interface{}{
			"tools": getToolsDefinition(),
		})

	case "tools/call":
		var p struct {
			Name      string                 `json:"name"`
			Arguments map[string]interface{} `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return fail(-32602, "invalid params")
		}

		resContent, err := s.executeTool(p.Name, p.Arguments, baseURL)
		if err != nil {
			log.Printf("[MCP] Tool %s error: %v", p.Name, err)
			return ok(toolErrorResult(err.Error()))
		}
		return ok(resContent)

	case "ping":
		return ok(map[string]interface{}{})

	default:
		return fail(-32601, "method not found: "+req.Method)
	}
}

func (s *Server) executeTool(name string, args map[string]interface{}, baseURL string) (map[string]interface{}, error) {
	switch name {
	case "web_search":
		query := strings.TrimSpace(getString(args, "query"))
		if query == "" {
			return nil, fmt.Errorf("query cannot be empty")
		}
		text, err := s.handlers.handleWebSearch(query)
		if err != nil {
			return nil, err
		}
		return toolTextResult(text), nil

	case "generate_image":
		prompt := strings.TrimSpace(getString(args, "prompt"))
		if prompt == "" {
			return nil, fmt.Errorf("prompt cannot be empty")
		}
		refs := extractImageRefs(args)
		isHD := isHDRequested(args, prompt)
		data, err := s.handlers.handleGenerateImage(prompt, refs, baseURL, isHD)
		if err != nil {
			return nil, err
		}
		jsonBytes, _ := json.MarshalIndent(data, "", "  ")
		return toolTextResult(string(jsonBytes)), nil

	case "create_music_task":
		prompt := strings.TrimSpace(getString(args, "prompt"))
		if prompt == "" {
			return nil, fmt.Errorf("prompt cannot be empty")
		}
		job, err := s.handlers.musicJobs.CreateTask(prompt, baseURL)
		if err != nil {
			return nil, err
		}
		respMap := map[string]interface{}{
			"id":           job.ID,
			"job_id":       job.ID,
			"status":       job.Status,
			"instructions": "Task created. Poll status using 'get_music_status' with job_id: " + job.ID,
		}
		jsonBytes, _ := json.MarshalIndent(respMap, "", "  ")
		return toolTextResult(string(jsonBytes)), nil

	case "get_music_status":
		jobID := strings.TrimSpace(getString(args, "job_id"))
		if jobID == "" {
			jobID = strings.TrimSpace(getString(args, "id"))
		}
		if jobID == "" {
			return nil, fmt.Errorf("job_id cannot be empty")
		}
		job, err := s.handlers.musicJobs.GetStatus(jobID)
		if err != nil {
			return nil, err
		}
		jsonBytes, _ := json.MarshalIndent(job, "", "  ")
		return toolTextResult(string(jsonBytes)), nil

	case "create_video_task":
		prompt := strings.TrimSpace(getString(args, "prompt"))
		if prompt == "" {
			return nil, fmt.Errorf("prompt cannot be empty")
		}
		size := strings.TrimSpace(getString(args, "size"))
		inputRef := strings.TrimSpace(getString(args, "input_reference"))
		if inputRef == "" {
			inputRef = strings.TrimSpace(getString(args, "image_url"))
		}
		data, err := s.handlers.handleCreateVideoTask(prompt, size, inputRef)
		if err != nil {
			return nil, err
		}
		jsonBytes, _ := json.MarshalIndent(data, "", "  ")
		return toolTextResult(string(jsonBytes)), nil

	case "get_video_status":
		jobID := strings.TrimSpace(getString(args, "job_id"))
		if jobID == "" {
			jobID = strings.TrimSpace(getString(args, "id"))
		}
		if jobID == "" {
			return nil, fmt.Errorf("job_id cannot be empty")
		}
		data, err := s.handlers.handleGetVideoStatus(jobID, baseURL)
		if err != nil {
			return nil, err
		}
		jsonBytes, _ := json.MarshalIndent(data, "", "  ")
		return toolTextResult(string(jsonBytes)), nil

	default:
		return nil, fmt.Errorf("unknown tool: %s", name)
	}
}

// ---------------------- 辅助方法 ----------------------

func (s *Server) getBaseURL(r *http.Request) string {
	if s.cfg.BaseURL != "" {
		return s.cfg.BaseURL
	}
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	host := r.Host
	if host == "" {
		host = "127.0.0.1" + s.cfg.Port
	}
	return fmt.Sprintf("%s://%s", scheme, host)
}

func toolTextResult(text string) map[string]interface{} {
	return map[string]interface{}{
		"content": []interface{}{
			map[string]interface{}{
				"type": "text",
				"text": text,
			},
		},
	}
}

func toolErrorResult(errMsg string) map[string]interface{} {
	return map[string]interface{}{
		"isError": true,
		"content": []interface{}{
			map[string]interface{}{
				"type": "text",
				"text": "Error: " + errMsg,
			},
		},
	}
}

func writeRPCError(w http.ResponseWriter, id json.RawMessage, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	b, _ := json.Marshal(rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &rpcError{Code: code, Message: msg},
	})
	w.Write(b)
}

func getString(args map[string]interface{}, key string) string {
	if v, ok := args[key].(string); ok {
		return v
	}
	return ""
}

func extractImageRefs(args map[string]interface{}) []string {
	var out []string
	if v, ok := args["image_urls"]; ok {
		switch val := v.(type) {
		case []interface{}:
			for _, item := range val {
				if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
					out = append(out, strings.TrimSpace(s))
				}
			}
		case string:
			if strings.TrimSpace(val) != "" {
				out = append(out, strings.TrimSpace(val))
			}
		}
	}
	if len(out) == 0 {
		if s, ok := args["image_url"].(string); ok && strings.TrimSpace(s) != "" {
			out = append(out, strings.TrimSpace(s))
		}
	}
	return out
}
