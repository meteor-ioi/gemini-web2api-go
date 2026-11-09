#!/usr/bin/env bash
set -e

# 默认配置
UPSTREAM_PORT=${UPSTREAM_PORT:-8083}
MCP_PORT=${MCP_PORT:-8084}

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SIDECAR_DIR="$ROOT_DIR/mcp-sidecar"

echo "=========================================================="
echo " Starting Gemini Multi-Modal System"
echo " - Upstream Gateway : http://127.0.0.1:$UPSTREAM_PORT"
echo " - MCP Sidecar      : http://127.0.0.1:$MCP_PORT/mcp"
echo "=========================================================="

# 1. 编译 Sidecar
echo "[1/2] Building MCP Sidecar..."
cd "$ROOT_DIR"
go build -o "$SIDECAR_DIR/mcp-sidecar" ./mcp-sidecar

# 2. 检查主网关二进制
if [ ! -f "$ROOT_DIR/gemini-web2api" ]; then
    echo "[2/2] Building upstream gateway..."
    go build -o "$ROOT_DIR/gemini-web2api" .
fi

echo "All components ready. To launch:"
echo "  1. Start upstream: ./gemini-web2api --port $UPSTREAM_PORT"
echo "  2. Start Sidecar : ./mcp-sidecar/mcp-sidecar -port $MCP_PORT -upstream http://127.0.0.1:$UPSTREAM_PORT"
