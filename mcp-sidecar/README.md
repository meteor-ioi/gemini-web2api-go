ï»¿# Gemini MCP Sidecar 独立多模态网关

文档性质：MCP Sidecar 模块架构说明与使用指引（只读文档）
作用对象：`mcp-sidecar/*`
前置依赖：上游 `gemini-web2api` 主网关（默认监听 `http://127.0.0.1:8083`）

## 1. 架构定位

本服务是专为 `gemini-web2api` 打造的**解耦型 MCP Sidecar 网关**。
通过将 MCP 协议、媒体缓存短链、异步任务轮询状态机从主网关中彻底剥离，实现两大核心目标：
1. **上游主网关 100% 纯净**：主仓库源码零侵入、零修改。上游发布新版本时，执行 `git fetch upstream && git merge upstream/main` 保持零冲突平滑更新。
2. **多模态链路生产级加固**：
   - **轻量短链保护**：图片与音频统一写入本地缓存，返回 HTTP 直链，杜绝 Base64 塞爆 LLM 上下文导致前端崩溃；
   - **双轨异步任务**：针对耗时 30~50s 的 Lyria 音乐与 Veo 视频建立后台任务状态机，彻底消除客户端 60s/100s 超时报错；
   - **意图路由加固**：在 MCP Tool Schema 中强制规范动词前缀，防止 Google 服务端降级为纯文本建议。

---

## 2. 工具矩阵

| 工具名称 | 类型 | 核心能力与行为 |
| :--- | :--- | :--- |
| `web_search` | 同步 | 透传 Google 权威联网检索与 Grounding 引用来源 |
| `generate_image` | 同步 | Nano Banana 高清生图，支持单图/多图参考图生图，返回轻量短链 |
| `generate_music` | 同步 | Lyria 同步音乐生成（约 30s），完成后直接返回音频短链 |
| `create_music_task` | 异步 | Lyria 异步音乐任务创建，秒级返回 `job_id`，防止客户端网关超时 |
| `get_music_status` | 异步 | 轮询音乐任务状态（`processing` -> `succeeded` / `failed`）及直链 |
| `create_video_task` | 异步 | Google Veo 视频任务创建，支持首帧图生视频（需 Pro 账号） |
| `get_video_status` | 异步 | 轮询视频生成状态，完成后输出 MP4 下载直链 |

---

## 3. 快速启动

### 3.1 本地编译与运行

```bash
# 1. 编译 Sidecar 单二进制（约 10MB）
go build -o mcp-sidecar ./mcp-sidecar

# 2. 启动服务（指定上游主网关地址与本地端口）
./mcp-sidecar -port 8084 -upstream http://127.0.0.1:8083
```

### 3.2 配置参数一览

| 参数标志 | 环境变量 | 默认值 | 说明 |
| :--- | :--- | :--- | :--- |
| `-port` | `MCP_PORT` | `:8084` | Sidecar 服务监听端口 |
| `-upstream` | `UPSTREAM_URL` | `http://127.0.0.1:8083` | 上游 `gemini-web2api` 服务地址 |
| `-api-key` | `GEMINI_API_KEY` | 空 | 访问上游网关所需的 API Key（若开启鉴权） |
| `-base-url` | `BASE_URL` | 空（自动从请求头提取） | 媒体短链对外公网地址（如 `https://mcp.domain.com`） |
| `-media-dir` | `MEDIA_CACHE_DIR` | `./media_cache` | 媒体文件本地磁盘缓存路径 |

---

## 4. MCP 客户端接入配置

### Claude Desktop (`claude_desktop_config.json`) / Cursor / ds-chatbot
```json
{
  "mcpServers": {
    "gemini-multimodal": {
      "url": "http://127.0.0.1:8084/mcp"
    }
  }
}
```
