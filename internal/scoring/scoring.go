package scoring

import (
	"fmt"
	"math"
	"strings"
)

// CPUResult holds single-core and multi-core native compute benchmark metrics.
type CPUResult struct {
	SingleCoreScore int     `json:"singleCoreScore"`
	MultiCoreScore  int     `json:"multiCoreScore"`
	ScalingFactor   float64 `json:"scalingFactor"`
	SingleIntMops   float64 `json:"singleIntMops"`
	MultiIntMops    float64 `json:"multiIntMops"`
	SingleFP64MFlops float64 `json:"singleFp64Mflops"`
	MultiFP64MFlops  float64 `json:"multiFp64Mflops"`
	SHA256MBs       float64 `json:"sha256MBs"`
	Threads         int     `json:"threads"`
	Score           int     `json:"score"`
	DurationMs      int64   `json:"durationMs"`
}

// RAMResult holds memory bandwidth and pointer-chase latency metrics.
type RAMResult struct {
	WriteGBs   float64 `json:"writeGBs"`
	ReadGBs    float64 `json:"readGBs"`
	CopyGBs    float64 `json:"copyGBs"`
	LatencyNs  float64 `json:"latencyNs"`
	BufferMB   int     `json:"bufferMB"`
	Score      int     `json:"score"`
	DurationMs int64   `json:"durationMs"`
}

// DiskResult holds sequential throughput and random 4KB IOPS metrics.
type DiskResult struct {
	SeqWriteMBs     float64 `json:"seqWriteMBs"`
	SeqReadMBs      float64 `json:"seqReadMBs"`
	Rand4KIOPS      float64 `json:"rand4kIops"`
	Rand4KLatencyMs float64 `json:"rand4kLatencyMs"`
	TestSizeMB      int     `json:"testSizeMB"`
	Score           int     `json:"score"`
	DurationMs      int64   `json:"durationMs"`
	Note            string  `json:"note,omitempty"`
}

// GPUResult holds browser WebGL2/Canvas graphics stress test metrics.
type GPUResult struct {
	Renderer        string  `json:"renderer"`
	Vendor          string  `json:"vendor"`
	API             string  `json:"api"`
	AvgFPS          float64 `json:"avgFps"`
	Low1FPS         float64 `json:"low1Fps"`
	FrameTimeMs     float64 `json:"frameTimeMs"`
	FillrateMPixSec float64 `json:"fillrateMPixSec"`
	Score           int     `json:"score"`
	DurationMs      int64   `json:"durationMs"`
	Skipped         bool    `json:"skipped,omitempty"`
	Note            string  `json:"note,omitempty"`
}

// NetworkResult holds TCP/HTTPS ping, jitter, and download speed metrics.
type NetworkResult struct {
	AvgPingMs     float64 `json:"avgPingMs"`
	MinPingMs     float64 `json:"minPingMs"`
	JitterMs      float64 `json:"jitterMs"`
	DownloadMbps  float64 `json:"downloadMbps"`
	PacketLossPct float64 `json:"packetLossPct"`
	Endpoint      string  `json:"endpoint"`
	Score         int     `json:"score"`
	DurationMs    int64   `json:"durationMs"`
	Offline       bool    `json:"offline,omitempty"`
	Note          string  `json:"note,omitempty"`
}

// BenchmarkResults aggregates all subsystem benchmark outputs.
type BenchmarkResults struct {
	CPU     *CPUResult     `json:"cpu,omitempty"`
	RAM     *RAMResult     `json:"ram,omitempty"`
	Disk    *DiskResult    `json:"disk,omitempty"`
	GPU     *GPUResult     `json:"gpu,omitempty"`
	Network *NetworkResult `json:"network,omitempty"`
	Summary *Summary       `json:"summary,omitempty"`
}

// RadarScores stores normalized 0-100 subsystem ratings for radar charting.
type RadarScores struct {
	CPU     int `json:"cpu"`
	RAM     int `json:"ram"`
	Disk    int `json:"disk"`
	GPU     int `json:"gpu"`
	Network int `json:"network"`
}

// Summary provides the composite score, tier grade, bottleneck analysis, and advice.
type Summary struct {
	OverallScore    int         `json:"overallScore"`
	Grade           string      `json:"grade"`
	GradeLabel      string      `json:"gradeLabel"`
	Radar           RadarScores `json:"radar"`
	Bottleneck      string      `json:"bottleneck"`
	Recommendations []string    `json:"recommendations"`
}

// SanitizeFloat clamps NaN/Inf/out-of-range values into [minVal, maxVal].
func SanitizeFloat(v, minVal, maxVal float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return minVal
	}
	if v < minVal {
		return minVal
	}
	if v > maxVal {
		return maxVal
	}
	return v
}

// Round2 rounds a float safely to 2 decimal places.
func Round2(v float64) float64 {
	v = SanitizeFloat(v, -1e12, 1e12)
	return math.Round(v*100) / 100
}

// clampScore maps a raw float score into [0, 10000].
func clampScore(v float64) int {
	v = SanitizeFloat(v, 0, 10000)
	return int(math.Round(v))
}

// logCurve provides a smooth saturating curve where ref maps to ~5000 and 4*ref maps to ~8000.
func logCurve(val, ref float64) float64 {
	val = SanitizeFloat(val, 0, 1e12)
	if val <= 0 || ref <= 0 {
		return 0
	}
	ratio := val / ref
	// Smooth diminishing returns: 10000 * (1 - exp(-0.7 * ratio^0.65))
	return 10000.0 * (1.0 - math.Exp(-0.72*math.Pow(ratio, 0.65)))
}

// ScoreCPU computes calibrated single-core, multi-core, and combined CPU scores.
func ScoreCPU(r *CPUResult) {
	if r == nil {
		return
	}
	r.SingleIntMops = Round2(SanitizeFloat(r.SingleIntMops, 0, 1e9))
	r.MultiIntMops = Round2(SanitizeFloat(r.MultiIntMops, 0, 1e9))
	r.SingleFP64MFlops = Round2(SanitizeFloat(r.SingleFP64MFlops, 0, 1e9))
	r.MultiFP64MFlops = Round2(SanitizeFloat(r.MultiFP64MFlops, 0, 1e9))
	r.SHA256MBs = Round2(SanitizeFloat(r.SHA256MBs, 0, 1e7))

	singleInt := logCurve(r.SingleIntMops, 60.0)
	singleFP := logCurve(r.SingleFP64MFlops, 1200.0)
	r.SingleCoreScore = clampScore(0.5*singleInt + 0.5*singleFP)

	multiInt := logCurve(r.MultiIntMops, 360.0)
	multiFP := logCurve(r.MultiFP64MFlops, 7200.0)
	shaScore := logCurve(r.SHA256MBs, 1800.0)
	r.MultiCoreScore = clampScore(0.4*multiInt + 0.4*multiFP + 0.2*shaScore)

	if r.SingleIntMops > 0 {
		r.ScalingFactor = Round2(SanitizeFloat(r.MultiIntMops/r.SingleIntMops, 0, 512))
	} else {
		r.ScalingFactor = 1.0
	}
	r.Score = clampScore(0.35*float64(r.SingleCoreScore) + 0.65*float64(r.MultiCoreScore))
}

// ScoreRAM computes a calibrated memory bandwidth & latency score.
func ScoreRAM(r *RAMResult) {
	if r == nil {
		return
	}
	r.WriteGBs = Round2(SanitizeFloat(r.WriteGBs, 0, 2000))
	r.ReadGBs = Round2(SanitizeFloat(r.ReadGBs, 0, 2000))
	r.CopyGBs = Round2(SanitizeFloat(r.CopyGBs, 0, 2000))
	r.LatencyNs = Round2(SanitizeFloat(r.LatencyNs, 0, 100000))

	bwScore := 0.35*logCurve(r.ReadGBs, 25.0) + 0.30*logCurve(r.WriteGBs, 18.0) + 0.35*logCurve(r.CopyGBs, 20.0)
	latScore := 5000.0
	if r.LatencyNs > 0 {
		// Lower latency is better: ~60ns -> ~6500, ~25ns -> ~8800, ~150ns -> ~3200
		latScore = logCurve(1000.0/r.LatencyNs, 16.0)
	}
	r.Score = clampScore(0.75*bwScore + 0.25*latScore)
}

// ScoreDisk computes a calibrated storage throughput & random IOPS score.
func ScoreDisk(r *DiskResult) {
	if r == nil {
		return
	}
	r.SeqReadMBs = Round2(SanitizeFloat(r.SeqReadMBs, 0, 50000))
	r.SeqWriteMBs = Round2(SanitizeFloat(r.SeqWriteMBs, 0, 50000))
	r.Rand4KIOPS = Round2(SanitizeFloat(r.Rand4KIOPS, 0, 5000000))
	r.Rand4KLatencyMs = Round2(SanitizeFloat(r.Rand4KLatencyMs, 0, 10000))

	seqR := logCurve(r.SeqReadMBs, 1500.0)
	seqW := logCurve(r.SeqWriteMBs, 1200.0)
	iops := logCurve(r.Rand4KIOPS, 15000.0)
	r.Score = clampScore(0.35*seqR + 0.30*seqW + 0.35*iops)
}

// ScoreGPU computes a calibrated GPU shader/rendering score from WebGL2 results.
func ScoreGPU(r *GPUResult) {
	if r == nil {
		return
	}
	r.Renderer = strings.TrimSpace(r.Renderer)
	r.Vendor = strings.TrimSpace(r.Vendor)
	r.API = strings.TrimSpace(r.API)
	r.AvgFPS = Round2(SanitizeFloat(r.AvgFPS, 0, 10000))
	r.Low1FPS = Round2(SanitizeFloat(r.Low1FPS, 0, 10000))
	r.FrameTimeMs = Round2(SanitizeFloat(r.FrameTimeMs, 0, 10000))
	r.FillrateMPixSec = Round2(SanitizeFloat(r.FillrateMPixSec, 0, 1e7))
	if r.Skipped {
		r.Score = 0
		return
	}

	fpsScore := logCurve(r.AvgFPS, 50.0)
	lowScore := logCurve(r.Low1FPS, 35.0)
	fillScore := logCurve(r.FillrateMPixSec, 40.0)
	r.Score = clampScore(0.45*fpsScore + 0.25*lowScore + 0.30*fillScore)
}

// ScoreNetwork computes a calibrated latency, stability, and download throughput score.
func ScoreNetwork(r *NetworkResult) {
	if r == nil {
		return
	}
	r.AvgPingMs = Round2(SanitizeFloat(r.AvgPingMs, 0, 10000))
	r.MinPingMs = Round2(SanitizeFloat(r.MinPingMs, 0, 10000))
	r.JitterMs = Round2(SanitizeFloat(r.JitterMs, 0, 10000))
	r.DownloadMbps = Round2(SanitizeFloat(r.DownloadMbps, 0, 100000))
	r.PacketLossPct = Round2(SanitizeFloat(r.PacketLossPct, 0, 100))
	if r.Offline {
		r.Score = 0
		return
	}

	dlScore := logCurve(r.DownloadMbps, 100.0)
	pingScore := 0.0
	if r.AvgPingMs > 0 {
		// 10ms -> ~8900, 30ms -> ~6700, 100ms -> ~4000
		pingScore = logCurve(1000.0/r.AvgPingMs, 30.0)
	}
	jitterPenalty := SanitizeFloat(r.JitterMs*25.0, 0, 2000)
	lossPenalty := SanitizeFloat(r.PacketLossPct*60.0, 0, 4000)

	raw := 0.60*dlScore + 0.40*pingScore - jitterPenalty - lossPenalty
	r.Score = clampScore(raw)
}

// ComputeSummary evaluates all available subsystem results and generates grade & recommendations.
func ComputeSummary(res *BenchmarkResults) *Summary {
	if res == nil {
		return &Summary{
			OverallScore:    0,
			Grade:           "N/A",
			GradeLabel:      "尚未執行跑分",
			Bottleneck:      "無資料",
			Recommendations: []string{"請點擊「一鍵完整跑分」開始全方位硬體檢測。"},
		}
	}

	type weightedCat struct {
		name   string
		zhName string
		score  int
		weight float64
		active bool
	}

	cats := []weightedCat{
		{name: "cpu", zhName: "CPU 運算效能", weight: 0.30},
		{name: "gpu", zhName: "GPU 圖形渲染", weight: 0.25},
		{name: "disk", zhName: "磁碟讀寫 I/O", weight: 0.20},
		{name: "ram", zhName: "記憶體頻寬", weight: 0.15},
		{name: "network", zhName: "網路連線品質", weight: 0.10},
	}

	radar := RadarScores{}
	if res.CPU != nil {
		cats[0].score = clampScore(float64(res.CPU.Score))
		cats[0].active = true
		radar.CPU = int(math.Round(float64(cats[0].score) / 100.0))
	}
	if res.GPU != nil && !res.GPU.Skipped {
		cats[1].score = clampScore(float64(res.GPU.Score))
		cats[1].active = true
		radar.GPU = int(math.Round(float64(cats[1].score) / 100.0))
	}
	if res.Disk != nil {
		cats[2].score = clampScore(float64(res.Disk.Score))
		cats[2].active = true
		radar.Disk = int(math.Round(float64(cats[2].score) / 100.0))
	}
	if res.RAM != nil {
		cats[3].score = clampScore(float64(res.RAM.Score))
		cats[3].active = true
		radar.RAM = int(math.Round(float64(cats[3].score) / 100.0))
	}
	if res.Network != nil && !res.Network.Offline {
		cats[4].score = clampScore(float64(res.Network.Score))
		cats[4].active = true
		radar.Network = int(math.Round(float64(cats[4].score) / 100.0))
	}

	totalWeight := 0.0
	weightedSum := 0.0
	minScore := 10001
	bottleneck := "均衡配置"
	activeCount := 0

	for _, c := range cats {
		if !c.active {
			continue
		}
		activeCount++
		totalWeight += c.weight
		weightedSum += float64(c.score) * c.weight
		if c.score < minScore {
			minScore = c.score
			bottleneck = c.zhName
		}
	}

	overall := 0
	if totalWeight > 0 {
		overall = clampScore(weightedSum / totalWeight)
	}
	if activeCount == 0 {
		bottleneck = "無有效測試項目"
	} else if minScore >= 7500 {
		bottleneck = "無明顯瓶頸（各子系統表現優異）"
	}

	grade, label := gradeFromScore(overall)
	recs := buildRecommendations(res, overall)

	return &Summary{
		OverallScore:    overall,
		Grade:           grade,
		GradeLabel:      label,
		Radar:           radar,
		Bottleneck:      bottleneck,
		Recommendations: recs,
	}
}

func gradeFromScore(score int) (string, string) {
	switch {
	case score >= 8800:
		return "S+", "旗艦級工作站效能"
	case score >= 7600:
		return "S", "高階電競與創作水準"
	case score >= 6200:
		return "A", "中高階流暢多工表現"
	case score >= 4600:
		return "B", "標準日常辦公與影音"
	case score >= 3000:
		return "C", "入門輕量級使用配置"
	default:
		return "D", "效能偏低，建議進行系統優化"
	}
}

func buildRecommendations(res *BenchmarkResults, overall int) []string {
	var recs []string
	if res.Disk != nil && res.Disk.SeqReadMBs > 0 && res.Disk.SeqReadMBs < 600 {
		recs = append(recs, fmt.Sprintf("磁碟循序讀取僅 %.0f MB/s，若仍使用傳統硬碟或 SATA SSD，升級 NVMe M.2 SSD 可大幅縮短開機與載入時間。", res.Disk.SeqReadMBs))
	}
	if res.RAM != nil && res.RAM.CopyGBs > 0 && res.RAM.CopyGBs < 16 {
		recs = append(recs, fmt.Sprintf("記憶體複製頻寬為 %.1f GB/s，建議檢查是否已開啟雙通道模式或 BIOS 中的 XMP/EXPO 記憶體超頻設定。", res.RAM.CopyGBs))
	}
	if res.CPU != nil && res.CPU.Score < 4500 {
		recs = append(recs, "CPU 綜合運算分數偏低，建議檢查電源計畫是否設為「高效能」並關閉背景高耗能常駐程式。")
	}
	if res.GPU != nil && !res.GPU.Skipped && res.GPU.AvgFPS < 30 {
		recs = append(recs, fmt.Sprintf("GPU 測試平均 %.1f FPS，請確認瀏覽器已開啟「硬體加速」且系統已切換至獨立顯示卡。", res.GPU.AvgFPS))
	}
	if res.Network != nil {
		if res.Network.Offline {
			recs = append(recs, "網路測試目前為離線或受限狀態，連上網路後可重新單獨測試延遲與頻寬。")
		} else if res.Network.AvgPingMs > 60 || res.Network.JitterMs > 15 {
			recs = append(recs, fmt.Sprintf("網路延遲 %.1f ms（抖動 %.1f ms），若進行線上遊戲或視訊會議建議改用有線乙太網路。", res.Network.AvgPingMs, res.Network.JitterMs))
		}
	}
	if len(recs) == 0 {
		if overall >= 7600 {
			recs = append(recs, "系統各項硬體配置非常均衡且效能充沛，可輕鬆應對高負載運算、開發編譯與多工影音處理。")
		} else {
			recs = append(recs, "系統整體運作正常，建議定期清理磁碟暫存檔並保持驅動程式為最新版本以維持最佳效能。")
		}
	}
	return recs
}
