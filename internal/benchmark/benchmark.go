package benchmark

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/shirou/gopsutil/v4/mem"
	"pc-pulse/internal/scoring"
)

// StatusSnapshot is sent to clients polling or streaming benchmark progress.
type StatusSnapshot struct {
	Running     bool                     `json:"running"`
	Phase       string                   `json:"phase"`
	PhaseLabel  string                   `json:"phaseLabel"`
	Progress    int                      `json:"progress"`
	Error       string                   `json:"error,omitempty"`
	StartedAt   int64                    `json:"startedAt,omitempty"`
	CompletedAt int64                    `json:"completedAt,omitempty"`
	Results     scoring.BenchmarkResults `json:"results"`
}

// Runner coordinates native hardware benchmarks safely with cancellation.
type Runner struct {
	mu      sync.Mutex
	running bool
	cancel  context.CancelFunc
	status  StatusSnapshot
}

// NewRunner creates an idle benchmark runner.
func NewRunner() *Runner {
	return &Runner{
		status: StatusSnapshot{
			Phase:      "idle",
			PhaseLabel: "就緒",
		},
	}
}

// Status returns a thread-safe copy of the current benchmark status and results.
func (r *Runner) Status() StatusSnapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := r.status
	return cp
}

// Cancel aborts any active benchmark run.
func (r *Runner) Cancel() {
	r.mu.Lock()
	cancel := r.cancel
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// SubmitGPU merges browser WebGL2 GPU benchmark metrics and recomputes the summary.
func (r *Runner) SubmitGPU(res scoring.GPUResult) StatusSnapshot {
	scoring.ScoreGPU(&res)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.status.Results.GPU = &res
	r.status.Results.Summary = scoring.ComputeSummary(&r.status.Results)
	return r.status
}

// Start launches either "all" or a single target ("cpu", "ram", "disk", "network").
func (r *Runner) Start(target string) error {
	r.mu.Lock()
	if r.running {
		r.mu.Unlock()
		return errors.New("已有測試正在執行中")
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.running = true
	r.cancel = cancel
	r.status.Running = true
	r.status.Error = ""
	r.status.StartedAt = time.Now().UnixMilli()
	r.status.CompletedAt = 0
	r.status.Progress = 2
	if target == "" || target == "all" {
		// Keep previous GPU result only if running partial; full run clears all
		r.status.Results = scoring.BenchmarkResults{}
	}
	r.mu.Unlock()

	go r.execute(ctx, target)
	return nil
}

// RunSync runs the full native suite synchronously (used in --cli mode).
func (r *Runner) RunSync(ctx context.Context) StatusSnapshot {
	r.mu.Lock()
	r.running = true
	r.status = StatusSnapshot{
		Running:   true,
		Phase:     "cpu",
		StartedAt: time.Now().UnixMilli(),
	}
	r.mu.Unlock()
	r.execute(ctx, "all")
	return r.Status()
}

func (r *Runner) setPhase(phase, label string, progress int) {
	r.mu.Lock()
	r.status.Phase = phase
	r.status.PhaseLabel = label
	r.status.Progress = progress
	r.mu.Unlock()
}

func (r *Runner) execute(ctx context.Context, target string) {
	defer func() {
		r.mu.Lock()
		r.running = false
		r.cancel = nil
		r.status.Running = false
		if ctx.Err() != nil {
			r.status.Phase = "cancelled"
			r.status.PhaseLabel = "已取消測試"
		} else {
			r.status.Phase = "done"
			r.status.PhaseLabel = "檢測完成"
			r.status.Progress = 100
			r.status.CompletedAt = time.Now().UnixMilli()
		}
		r.status.Results.Summary = scoring.ComputeSummary(&r.status.Results)
		r.mu.Unlock()
	}()

	runAll := target == "" || target == "all"

	if runAll || target == "cpu" {
		if ctx.Err() != nil {
			return
		}
		r.setPhase("cpu", "正在執行 CPU 單核與多核運算基準測試...", 10)
		cpuRes := benchmarkCPU(ctx)
		if ctx.Err() != nil {
			return
		}
		r.mu.Lock()
		r.status.Results.CPU = &cpuRes
		r.status.Results.Summary = scoring.ComputeSummary(&r.status.Results)
		r.mu.Unlock()
		r.setPhase("cpu", "CPU 測試完成", 32)
	}

	if runAll || target == "ram" {
		if ctx.Err() != nil {
			return
		}
		r.setPhase("ram", "正在執行記憶體讀寫頻寬與延遲測試...", 40)
		ramRes := benchmarkRAM(ctx)
		if ctx.Err() != nil {
			return
		}
		r.mu.Lock()
		r.status.Results.RAM = &ramRes
		r.status.Results.Summary = scoring.ComputeSummary(&r.status.Results)
		r.mu.Unlock()
		r.setPhase("ram", "記憶體測試完成", 58)
	}

	if runAll || target == "disk" {
		if ctx.Err() != nil {
			return
		}
		r.setPhase("disk", "正在執行硬碟循序讀寫與 4K 隨機 IOPS 測試...", 65)
		diskRes := benchmarkDisk(ctx)
		if ctx.Err() != nil {
			return
		}
		r.mu.Lock()
		r.status.Results.Disk = &diskRes
		r.status.Results.Summary = scoring.ComputeSummary(&r.status.Results)
		r.mu.Unlock()
		r.setPhase("disk", "磁碟測試完成", 82)
	}

	if runAll || target == "network" {
		if ctx.Err() != nil {
			return
		}
		r.setPhase("network", "正在測試網路延遲、抖動與下載速度...", 88)
		netRes := benchmarkNetwork(ctx)
		if ctx.Err() != nil {
			return
		}
		r.mu.Lock()
		r.status.Results.Network = &netRes
		r.status.Results.Summary = scoring.ComputeSummary(&r.status.Results)
		r.mu.Unlock()
		r.setPhase("network", "網路測試完成", 98)
	}
}

// --- 1. CPU Benchmark ---

var sinkUint64 atomic.Uint64
var sinkFloat64 atomic.Uint64

func benchmarkCPU(ctx context.Context) scoring.CPUResult {
	startAll := time.Now()
	threads := runtime.NumCPU()
	if threads < 1 {
		threads = 1
	}

	// Single-core integer workload (~350ms target)
	sIntMops := runIntWorkload(ctx, 1, 350*time.Millisecond)
	// Single-core FP64 matrix workload (~350ms target)
	sFPMFlops := runFP64Workload(ctx, 1, 350*time.Millisecond)

	// Multi-core integer workload (~450ms target)
	mIntMops := runIntWorkload(ctx, threads, 450*time.Millisecond)
	// Multi-core FP64 matrix workload (~450ms target)
	mFPMFlops := runFP64Workload(ctx, threads, 450*time.Millisecond)

	// Multi-core SHA-256 throughput (~400ms target)
	shaMBs := runSHA256Workload(ctx, threads, 400*time.Millisecond)

	res := scoring.CPUResult{
		SingleIntMops:    sIntMops,
		MultiIntMops:     mIntMops,
		SingleFP64MFlops: sFPMFlops,
		MultiFP64MFlops:  mFPMFlops,
		SHA256MBs:        shaMBs,
		Threads:          threads,
		DurationMs:       time.Since(startAll).Milliseconds(),
	}
	scoring.ScoreCPU(&res)
	return res
}

func runIntWorkload(ctx context.Context, workers int, dur time.Duration) float64 {
	deadline := time.Now().Add(dur)
	var totalOps atomic.Uint64
	var wg sync.WaitGroup
	start := time.Now()

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(seed uint64) {
			defer wg.Done()
			const sieveLimit = 16384
			var sieve [sieveLimit]uint8
			var localOps uint64
			acc := seed + 1
			for time.Now().Before(deadline) {
				if ctx.Err() != nil {
					break
				}
				clear(sieve[:])
				var ops uint64
				for p := 2; p*p < sieveLimit; p++ {
					if sieve[p] == 0 {
						for m := p * p; m < sieveLimit; m += p {
							sieve[m] = 1
							ops++
						}
					}
				}
				for i := 2; i < sieveLimit; i++ {
					if sieve[i] == 0 {
						acc = (acc*6364136223846793005 + uint64(i)) ^ (acc >> 17)
						ops += 3
					}
				}
				localOps += ops
			}
			totalOps.Add(localOps)
			sinkUint64.Add(acc)
		}(uint64(w))
	}
	wg.Wait()
	elapsed := time.Since(start).Seconds()
	if elapsed <= 0 {
		return 0
	}
	return float64(totalOps.Load()) / elapsed / 1e6
}

func runFP64Workload(ctx context.Context, workers int, dur time.Duration) float64 {
	const n = 48
	deadline := time.Now().Add(dur)
	var totalFlops atomic.Uint64
	var wg sync.WaitGroup
	start := time.Now()

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			a := make([]float64, n*n)
			b := make([]float64, n*n)
			c := make([]float64, n*n)
			for i := range a {
				a[i] = math.Sin(float64(i+id+1)) * 0.5
				b[i] = math.Cos(float64(i*2+1)) * 0.5
			}
			var localFlops uint64
			for time.Now().Before(deadline) {
				if ctx.Err() != nil {
					break
				}
				for i := 0; i < n; i++ {
					rowI := i * n
					for k := 0; k < n; k++ {
						aik := a[rowI+k]
						rowK := k * n
						for j := 0; j < n; j++ {
							c[rowI+j] += aik * b[rowK+j]
						}
					}
				}
				// 2 * N^3 floating-point ops per matmul
				localFlops += uint64(2 * n * n * n)
			}
			totalFlops.Add(localFlops)
			sinkFloat64.Store(math.Float64bits(c[0]))
		}(w)
	}
	wg.Wait()
	elapsed := time.Since(start).Seconds()
	if elapsed <= 0 {
		return 0
	}
	return float64(totalFlops.Load()) / elapsed / 1e6
}

func runSHA256Workload(ctx context.Context, workers int, dur time.Duration) float64 {
	const blockSize = 64 * 1024 // 64 KB
	deadline := time.Now().Add(dur)
	var totalBytes atomic.Uint64
	var wg sync.WaitGroup
	start := time.Now()

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			buf := make([]byte, blockSize)
			for i := range buf {
				buf[i] = byte((i*31 + id) & 0xff)
			}
			var local uint64
			var sum [32]byte
			for time.Now().Before(deadline) {
				if ctx.Err() != nil {
					break
				}
				sum = sha256.Sum256(buf)
				buf[0] = sum[0]
				local += blockSize
			}
			totalBytes.Add(local)
			sinkUint64.Add(uint64(sum[0]))
		}(w)
	}
	wg.Wait()
	elapsed := time.Since(start).Seconds()
	if elapsed <= 0 {
		return 0
	}
	return float64(totalBytes.Load()) / (1024 * 1024) / elapsed
}

// --- 2. RAM Benchmark ---

func benchmarkRAM(ctx context.Context) scoring.RAMResult {
	startAll := time.Now()

	// Pick safe buffer size: default 48 MB, capped to 8% of available RAM, min 16 MB
	bufMB := 48
	if vm, err := mem.VirtualMemory(); err == nil && vm.Available > 0 {
		maxSafe := int(vm.Available / (1024 * 1024) / 12)
		if maxSafe < bufMB {
			bufMB = maxSafe
		}
		if bufMB < 16 {
			bufMB = 16
		}
	}

	numElems := (bufMB * 1024 * 1024) / 8 // uint64 slice
	src := make([]uint64, numElems)
	dst := make([]uint64, numElems)
	defer func() {
		src = nil
		dst = nil
		runtime.GC()
	}()

	bytesTotal := float64(numElems) * 8.0

	// Sequential Write (3 passes)
	writeStart := time.Now()
	const passes = 3
	for p := 0; p < passes; p++ {
		if ctx.Err() != nil {
			break
		}
		v := uint64(p+1) * 0x9e3779b97f4a7c15
		for i := 0; i < numElems; i += 8 {
			src[i] = v
			src[i+1] = v + 1
			src[i+2] = v + 2
			src[i+3] = v + 3
			src[i+4] = v + 4
			src[i+5] = v + 5
			src[i+6] = v + 6
			src[i+7] = v + 7
		}
	}
	writeDur := time.Since(writeStart).Seconds()
	writeGBs := (bytesTotal * passes) / (1024 * 1024 * 1024) / math.Max(writeDur, 1e-6)

	// Sequential Read (3 passes)
	readStart := time.Now()
	var sum uint64
	for p := 0; p < passes; p++ {
		if ctx.Err() != nil {
			break
		}
		var s0, s1, s2, s3 uint64
		for i := 0; i < numElems; i += 4 {
			s0 += src[i]
			s1 += src[i+1]
			s2 += src[i+2]
			s3 += src[i+3]
		}
		sum ^= s0 + s1 + s2 + s3
	}
	readDur := time.Since(readStart).Seconds()
	sinkUint64.Add(sum)
	readGBs := (bytesTotal * passes) / (1024 * 1024 * 1024) / math.Max(readDur, 1e-6)

	// Memory Copy (3 passes — read + write = 2x bytes moved)
	copyStart := time.Now()
	for p := 0; p < passes; p++ {
		if ctx.Err() != nil {
			break
		}
		copy(dst, src)
	}
	copyDur := time.Since(copyStart).Seconds()
	sinkUint64.Add(dst[numElems-1])
	copyGBs := (bytesTotal * 2 * passes) / (1024 * 1024 * 1024) / math.Max(copyDur, 1e-6)

	// Random Pointer-Chase Latency (cache-busting 16 MB ring, stride 64 bytes = 8 uint64)
	latencyNs := measureRAMLatency(ctx)

	res := scoring.RAMResult{
		WriteGBs:   writeGBs,
		ReadGBs:    readGBs,
		CopyGBs:    copyGBs,
		LatencyNs:  latencyNs,
		BufferMB:   bufMB,
		DurationMs: time.Since(startAll).Milliseconds(),
	}
	scoring.ScoreRAM(&res)
	return res
}

func measureRAMLatency(ctx context.Context) float64 {
	// 16 MB array of int32 -> 4,194,304 entries; stride 16 ints (64B cache line)
	const lines = 262144 // 262144 * 64B = 16 MB
	const stride = 16
	buf := make([]int32, lines*stride)

	// Build a single random Sattolo cycle across cache lines
	perm := make([]int32, lines)
	for i := range perm {
		perm[i] = int32(i)
	}
	rng := rand.New(rand.NewPCG(42, 1337))
	for i := lines - 1; i > 0; i-- {
		j := rng.IntN(i)
		perm[i], perm[j] = perm[j], perm[i]
	}
	for i := 0; i < lines; i++ {
		next := perm[(i+1)%lines]
		buf[perm[i]*stride] = next * stride
	}

	const hops = 4_000_000
	idx := int32(0)
	start := time.Now()
	for i := 0; i < hops; i++ {
		idx = buf[idx]
		if i&0x3ffff == 0 && ctx.Err() != nil {
			return 60.0
		}
	}
	elapsedNs := float64(time.Since(start).Nanoseconds())
	sinkUint64.Add(uint64(idx))
	return elapsedNs / float64(hops)
}

// --- 3. Disk I/O Benchmark ---

func benchmarkDisk(ctx context.Context) scoring.DiskResult {
	startAll := time.Now()
	const sizeMB = 64
	const chunkSize = 1024 * 1024 // 1 MB

	tmpFile, err := os.CreateTemp("", "pc-pulse-bench-*.tmp")
	if err != nil {
		return scoring.DiskResult{
			TestSizeMB: sizeMB,
			DurationMs: time.Since(startAll).Milliseconds(),
			Note:       fmt.Sprintf("無法建立暫存測試檔: %v", err),
		}
	}
	tmpPath := tmpFile.Name()
	defer func() {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
	}()

	// Deterministic non-compressible-ish payload
	block := make([]byte, chunkSize)
	rng := rand.New(rand.NewPCG(2026, 99))
	for i := 0; i < chunkSize; i += 8 {
		binary.LittleEndian.PutUint64(block[i:], rng.Uint64())
	}

	// Sequential Write + Sync
	wStart := time.Now()
	var written int64
	for i := 0; i < sizeMB; i++ {
		if ctx.Err() != nil {
			break
		}
		block[0] = byte(i)
		n, err := tmpFile.Write(block)
		written += int64(n)
		if err != nil {
			break
		}
	}
	_ = tmpFile.Sync()
	wDur := time.Since(wStart).Seconds()
	seqWriteMBs := float64(written) / (1024 * 1024) / math.Max(wDur, 1e-6)

	// Sequential Read
	_, _ = tmpFile.Seek(0, io.SeekStart)
	rBuf := make([]byte, chunkSize)
	rStart := time.Now()
	var totalRead int64
	for {
		if ctx.Err() != nil {
			break
		}
		n, err := tmpFile.Read(rBuf)
		totalRead += int64(n)
		if err != nil {
			break
		}
	}
	rDur := time.Since(rStart).Seconds()
	seqReadMBs := float64(totalRead) / (1024 * 1024) / math.Max(rDur, 1e-6)

	// Random 4KB Read/Write mixed (70% read, 30% write)
	const block4K = 4096
	const opsCount = 2000
	maxBlocks := int64(sizeMB*1024*1024) / block4K
	buf4K := make([]byte, block4K)
	copy(buf4K, block[:block4K])

	randStart := time.Now()
	completedOps := 0
	for i := 0; i < opsCount; i++ {
		if ctx.Err() != nil {
			break
		}
		off := int64(rng.Int64N(maxBlocks)) * block4K
		if i%10 < 7 {
			_, _ = tmpFile.ReadAt(buf4K, off)
		} else {
			buf4K[0] = byte(i)
			_, _ = tmpFile.WriteAt(buf4K, off)
		}
		completedOps++
	}
	_ = tmpFile.Sync()
	randDur := time.Since(randStart).Seconds()
	iops := float64(completedOps) / math.Max(randDur, 1e-6)
	latMs := (randDur * 1000.0) / math.Max(float64(completedOps), 1)

	res := scoring.DiskResult{
		SeqWriteMBs:     seqWriteMBs,
		SeqReadMBs:      seqReadMBs,
		Rand4KIOPS:      iops,
		Rand4KLatencyMs: latMs,
		TestSizeMB:      sizeMB,
		DurationMs:      time.Since(startAll).Milliseconds(),
	}
	scoring.ScoreDisk(&res)
	return res
}

// --- 4. Network Benchmark ---

func benchmarkNetwork(ctx context.Context) scoring.NetworkResult {
	startAll := time.Now()

	// Step A: TCP connect latency test (fast, reliable, works without raw ICMP privileges)
	targets := []struct {
		addr string
		name string
	}{
		{"1.1.1.1:443", "Cloudflare (1.1.1.1)"},
		{"8.8.8.8:443", "Google DNS (8.8.8.8)"},
		{"www.google.com:443", "Google HTTPS"},
	}

	var samples []float64
	activeEndpoint := ""
	attempts := 0
	failures := 0

	dialer := &net.Dialer{Timeout: 1800 * time.Millisecond}
	for _, t := range targets {
		if ctx.Err() != nil {
			break
		}
		// Probe once to pick the fastest reachable target
		s := time.Now()
		conn, err := dialer.DialContext(ctx, "tcp", t.addr)
		if err == nil {
			_ = conn.Close()
			activeEndpoint = t.name
			samples = append(samples, float64(time.Since(s).Microseconds())/1000.0)
			attempts++
			// Run 7 more samples against this reachable endpoint
			for i := 0; i < 7; i++ {
				if ctx.Err() != nil {
					break
				}
				attempts++
				t0 := time.Now()
				c2, err2 := dialer.DialContext(ctx, "tcp", t.addr)
				if err2 != nil {
					failures++
					continue
				}
				_ = c2.Close()
				samples = append(samples, float64(time.Since(t0).Microseconds())/1000.0)
				time.Sleep(40 * time.Millisecond)
			}
			break
		}
	}

	if len(samples) == 0 {
		return scoring.NetworkResult{
			Offline:    true,
			Endpoint:   "無可用外網節點",
			DurationMs: time.Since(startAll).Milliseconds(),
			Note:       "無法連線至外部測試節點（離線或防火牆限制），此項不計入總分扣分。",
		}
	}

	sort.Float64s(samples)
	minPing := samples[0]
	var sumPing float64
	for _, s := range samples {
		sumPing += s
	}
	avgPing := sumPing / float64(len(samples))

	var jitterSum float64
	for i := 1; i < len(samples); i++ {
		jitterSum += math.Abs(samples[i] - samples[i-1])
	}
	jitter := 0.0
	if len(samples) > 1 {
		jitter = jitterSum / float64(len(samples)-1)
	}
	lossPct := float64(failures) / math.Max(float64(attempts), 1) * 100.0

	// Step B: Timed HTTP download speed test (4s cap, 10MB max)
	dlMbps, note := measureDownloadSpeed(ctx)

	res := scoring.NetworkResult{
		AvgPingMs:     avgPing,
		MinPingMs:     minPing,
		JitterMs:      jitter,
		DownloadMbps:  dlMbps,
		PacketLossPct: lossPct,
		Endpoint:      activeEndpoint,
		DurationMs:    time.Since(startAll).Milliseconds(),
		Note:          note,
	}
	scoring.ScoreNetwork(&res)
	return res
}

func measureDownloadSpeed(ctx context.Context) (float64, string) {
	urls := []string{
		"https://speed.cloudflare.com/__down?bytes=10000000",
		"https://proof.ovh.net/files/10Mb.dat",
	}
	client := &http.Client{Timeout: 5 * time.Second}
	buf := make([]byte, 32*1024)

	for _, u := range urls {
		reqCtx, cancel := context.WithTimeout(ctx, 4500*time.Millisecond)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u, nil)
		if err != nil {
			cancel()
			continue
		}
		req.Header.Set("User-Agent", "PC-Pulse/1.0")
		t0 := time.Now()
		resp, err := client.Do(req)
		if err != nil {
			cancel()
			continue
		}
		if resp.StatusCode != http.StatusOK {
			_ = resp.Body.Close()
			cancel()
			continue
		}
		var totalBytes int64
		for {
			n, rerr := resp.Body.Read(buf)
			totalBytes += int64(n)
			if rerr != nil || time.Since(t0) >= 3800*time.Millisecond {
				break
			}
		}
		_ = resp.Body.Close()
		cancel()

		elapsed := time.Since(t0).Seconds()
		if totalBytes > 64*1024 && elapsed > 0.05 {
			mbps := (float64(totalBytes) * 8.0) / (elapsed * 1e6)
			return mbps, ""
		}
	}
	return 0, "延遲測試成功，但下載測速端點受網路環境限制無法完成"
}
