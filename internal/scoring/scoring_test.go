package scoring

import (
	"math"
	"math/rand/v2"
	"testing"
)

func TestScoringStress500(t *testing.T) {
	rng := rand.New(rand.NewPCG(42, 2026))
	validGrades := map[string]bool{
		"S+": true, "S": true, "A": true, "B": true, "C": true, "D": true, "N/A": true,
	}

	specialVals := []float64{
		0, -1, -1e9, 1e12, math.NaN(), math.Inf(1), math.Inf(-1), 0.00001, 1e-12,
	}
	dirtyStrings := []string{
		"", "   ", "  \t\nNVIDIA RTX\r\n  ", "　全形空白　",
		"<script>alert(1)</script>🔥測試！＠＃", "\"'\\;DROP TABLE",
	}

	for i := 0; i < 500; i++ {
		mode := i % 10
		var res BenchmarkResults

		if mode < 6 {
			// 60% normal random cases
			res.CPU = &CPUResult{
				SingleIntMops:    rng.Float64()*200 + 10,
				MultiIntMops:     rng.Float64()*1200 + 50,
				SingleFP64MFlops: rng.Float64()*4000 + 200,
				MultiFP64MFlops:  rng.Float64()*24000 + 800,
				SHA256MBs:        rng.Float64()*6000 + 200,
				Threads:          rng.IntN(32) + 1,
			}
			res.RAM = &RAMResult{
				WriteGBs:  rng.Float64()*80 + 5,
				ReadGBs:   rng.Float64()*100 + 5,
				CopyGBs:   rng.Float64()*90 + 5,
				LatencyNs: rng.Float64()*120 + 15,
				BufferMB:  48,
			}
			res.Disk = &DiskResult{
				SeqWriteMBs:     rng.Float64()*6500 + 50,
				SeqReadMBs:      rng.Float64()*7500 + 50,
				Rand4KIOPS:      rng.Float64()*120000 + 500,
				Rand4KLatencyMs: rng.Float64()*5 + 0.01,
				TestSizeMB:      64,
			}
			res.GPU = &GPUResult{
				Renderer:        "RTX 4070",
				Vendor:          "NVIDIA",
				API:             "WebGL 2",
				AvgFPS:          rng.Float64()*180 + 10,
				Low1FPS:         rng.Float64()*120 + 5,
				FrameTimeMs:     rng.Float64()*50 + 2,
				FillrateMPixSec: rng.Float64()*120 + 5,
			}
			res.Network = &NetworkResult{
				AvgPingMs:     rng.Float64()*150 + 1,
				MinPingMs:     rng.Float64()*80 + 1,
				JitterMs:      rng.Float64()*30,
				DownloadMbps:  rng.Float64()*1000 + 5,
				PacketLossPct: rng.Float64() * 5,
				Endpoint:      "Cloudflare",
			}
		} else if mode < 8 {
			// 20% extreme / boundary cases (0, negative, NaN, Inf, skipped, offline)
			pick := func() float64 { return specialVals[rng.IntN(len(specialVals))] }
			res.CPU = &CPUResult{
				SingleIntMops: pick(), MultiIntMops: pick(),
				SingleFP64MFlops: pick(), MultiFP64MFlops: pick(),
				SHA256MBs: pick(), Threads: rng.IntN(3) - 1,
			}
			res.RAM = &RAMResult{WriteGBs: pick(), ReadGBs: pick(), CopyGBs: pick(), LatencyNs: pick()}
			res.Disk = &DiskResult{SeqWriteMBs: pick(), SeqReadMBs: pick(), Rand4KIOPS: pick(), Rand4KLatencyMs: pick()}
			res.GPU = &GPUResult{AvgFPS: pick(), Low1FPS: pick(), FrameTimeMs: pick(), FillrateMPixSec: pick(), Skipped: i%4 == 0}
			res.Network = &NetworkResult{AvgPingMs: pick(), MinPingMs: pick(), JitterMs: pick(), DownloadMbps: pick(), PacketLossPct: pick(), Offline: i%3 == 0}
		} else {
			// 20% dirty strings + partial missing subsystems
			d := func() string { return dirtyStrings[rng.IntN(len(dirtyStrings))] }
			if i%2 == 0 {
				res.CPU = &CPUResult{SingleIntMops: 80, MultiIntMops: 400, SingleFP64MFlops: 1500, MultiFP64MFlops: 8000, SHA256MBs: 2000}
			}
			res.GPU = &GPUResult{Renderer: d(), Vendor: d(), API: d(), AvgFPS: 60, Low1FPS: 45, FillrateMPixSec: 20}
			if i%3 == 0 {
				res.Network = &NetworkResult{Offline: true, Endpoint: d()}
			}
		}

		ScoreCPU(res.CPU)
		ScoreRAM(res.RAM)
		ScoreDisk(res.Disk)
		ScoreGPU(res.GPU)
		ScoreNetwork(res.Network)
		sum := ComputeSummary(&res)

		if sum == nil {
			t.Fatalf("case %d: nil summary", i)
		}
		if sum.OverallScore < 0 || sum.OverallScore > 10000 {
			t.Fatalf("case %d: overall score out of bounds: %d", i, sum.OverallScore)
		}
		if !validGrades[sum.Grade] {
			t.Fatalf("case %d: invalid grade %q", i, sum.Grade)
		}
		if len(sum.Recommendations) == 0 {
			t.Fatalf("case %d: empty recommendations", i)
		}
		for _, rv := range []int{sum.Radar.CPU, sum.Radar.RAM, sum.Radar.Disk, sum.Radar.GPU, sum.Radar.Network} {
			if rv < 0 || rv > 100 {
				t.Fatalf("case %d: radar score out of bounds: %d", i, rv)
			}
		}
	}
}
