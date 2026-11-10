package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	cfg := loadConfig()

	mc, err := newMediaCache(cfg.MediaCacheDir, cfg.MediaTTL)
	if err != nil {
		log.Fatalf("Fatal: failed to initialize media cache: %v", err)
	}

	srv := newServer(cfg, mc)
	httpServer := &http.Server{
		Addr:         cfg.Port,
		Handler:      srv.routes(),
		ReadTimeout:  60 * time.Second,
		WriteTimeout: 900 * time.Second,
	}

	fmt.Println("================================================================")
	fmt.Println("  Gemini MCP Sidecar Gateway (Modular & Decoupled)")
	fmt.Println("================================================================")
	fmt.Printf("  * MCP HTTP Endpoint : http://127.0.0.1%s/mcp\n", cfg.Port)
	fmt.Printf("  * Media Cache Host  : http://127.0.0.1%s/media/\n", cfg.Port)
	fmt.Printf("  * Upstream Gateway  : %s\n", cfg.UpstreamURL)
	fmt.Printf("  * Local Storage     : %s\n", cfg.MediaCacheDir)
	fmt.Println("----------------------------------------------------------------")
	fmt.Println("  [Client Config Example (Claude Desktop / Cursor)]")
	fmt.Println("  {")
	fmt.Println("    \"mcpServers\": {")
	fmt.Println("      \"gemini-multimodal\": {")
	fmt.Printf("        \"url\": \"http://127.0.0.1%s/mcp\"\n", cfg.Port)
	fmt.Println("      }")
	fmt.Println("    }")
	fmt.Println("  }")
	fmt.Println("================================================================")

	go func() {
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("MCP Server listen error: %v", err)
		}
	}()

	// 优雅关机监听
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Println("Shutting down MCP Sidecar Gateway...")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := httpServer.Shutdown(ctx); err != nil {
		log.Printf("Server forced to shutdown: %v", err)
	}
	log.Println("MCP Sidecar Gateway exited gracefully.")
}
