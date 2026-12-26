package main

import (
	"context"
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"pc-pulse/internal/benchmark"
	"pc-pulse/internal/monitor"
	"pc-pulse/internal/scoring"
)

//go:embed web/*
var webFS embed.FS

func main() {
	port := flag.Int("port", 8765, "Local HTTP port (falls back to free port if busy)")
	noOpen := flag.Bool("no-open", false, "Do not automatically open browser")
	cliMode := flag.Bool("cli", false, "Run full native benchmark in terminal and output JSON")
	flag.Parse()

	collector := monitor.NewCollector()
	runner := benchmark.NewRunner()

	if *cliMode {
		runCLI(collector, runner)
		return
	}

	mux := http.NewServeMux()

	// Embedded static frontend
	subFS, err := fs.Sub(webFS, "web")
	if err != nil {
		log.Fatalf("embedded web fs error: %v", err)
	}
	fileServer := http.FileServer(http.FS(subFS))
	mux.Handle("/", fileServer)
	mux.HandleFunc("/favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	// API: Hardware & OS specifications
	mux.HandleFunc("/api/specs", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, collector.GetSpecs())
	})

	// API: Single real-time telemetry snapshot
	mux.HandleFunc("/api/metrics", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, collector.SampleMetrics())
	})

	// API: Server-Sent Events 1Hz real-time stream
	mux.HandleFunc("/api/stream", func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "Streaming unsupported", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("X-Accel-Buffering", "no")

		// Push initial sample immediately
		sendSSE(w, flusher, collector.SampleMetrics())

		ticker := time.NewTicker(1 * time.Second)
		defer ticker.Stop()

		for {
			select {
			case <-r.Context().Done():
				return
			case <-ticker.C:
				sendSSE(w, flusher, collector.SampleMetrics())
			}
		}
	})

	// API: Start benchmark (all | cpu | ram | disk | network)
	mux.HandleFunc("/api/benchmark/start", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Target string `json:"target"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Target == "" {
			req.Target = "all"
		}
		if err := runner.Start(req.Target); err != nil {
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusAccepted, runner.Status())
	})

	// API: Poll benchmark status & partial/final results
	mux.HandleFunc("/api/benchmark/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, runner.Status())
	})

	// API: Cancel running benchmark
	mux.HandleFunc("/api/benchmark/cancel", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		runner.Cancel()
		writeJSON(w, http.StatusOK, runner.Status())
	})

	// API: Submit browser WebGL2 GPU benchmark result
	mux.HandleFunc("/api/benchmark/gpu", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var gpuRes scoring.GPUResult
		if err := json.NewDecoder(r.Body).Decode(&gpuRes); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "無效的 GPU 測試資料格式"})
			return
		}
		snap := runner.SubmitGPU(gpuRes)
		writeJSON(w, http.StatusOK, snap)
	})

	ln, actualPort, err := listenWithFallback(*port)
	if err != nil {
		log.Fatalf("無法啟動本機監控伺服器: %v", err)
	}

	url := fmt.Sprintf("http://127.0.0.1:%d", actualPort)
	fmt.Printf("================================================\n")
	fmt.Printf("  PC Pulse 電腦性能即時監控與跑分工具已啟動\n")
	fmt.Printf("  儀表板網址: %s\n", url)
	fmt.Printf("  按 Ctrl+C 可安全結束程式\n")
	fmt.Printf("================================================\n")

	if !*noOpen {
		go func() {
			time.Sleep(250 * time.Millisecond)
			openBrowser(url)
		}()
	}

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		fmt.Println("\n正在關閉 PC Pulse...")
		runner.Cancel()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		log.Fatalf("伺服器異常中止: %v", err)
	}
}

func runCLI(collector *monitor.Collector, runner *benchmark.Runner) {
	fmt.Fprintln(os.Stderr, "PC Pulse CLI 檢測模式啟動中，正在執行全方位硬體基準測試...")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	payload := struct {
		Specs     monitor.SystemSpecs      `json:"specs"`
		Benchmark benchmark.StatusSnapshot `json:"benchmark"`
	}{
		Specs:     collector.GetSpecs(),
		Benchmark: runner.RunSync(ctx),
	}

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(payload)
}

func listenWithFallback(preferred int) (net.Listener, int, error) {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", preferred))
	if err == nil {
		return ln, ln.Addr().(*net.TCPAddr).Port, nil
	}
	ln, err = net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, 0, err
	}
	return ln, ln.Addr().(*net.TCPAddr).Port, nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func sendSSE(w http.ResponseWriter, flusher http.Flusher, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
	flusher.Flush()
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}
