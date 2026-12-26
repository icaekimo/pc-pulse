# PC Pulse — 跨平台電腦性能即時監控與跑分工具

無須安裝 Python 或任何執行環境，單一獨立執行檔即可在 Windows、macOS、Linux 上執行本機即時硬體監控儀表板與一鍵全方位基準跑分。

## 功能特色

- **即時系統監控儀表板（1Hz SSE 串流）**
  - CPU 總負載與各邏輯核心即時負載矩陣
  - 記憶體使用率與剩餘空間即時曲線
  - 磁碟即時讀取／寫入速度（MB/s）
  - 網路即時下載／上傳流量（KB/s ~ MB/s）
  - 溫度感測器、電池／供電狀態、開機時間與磁碟分區空間健康表
- **一鍵全方位性能跑分（支援單項重測與隨時取消）**
  - **CPU**：單核與多核整數篩法、FP64 矩陣浮點運算、SHA-256 雜湊吞吐與多核擴展倍率
  - **RAM**：循序讀寫／複製頻寬（GB/s）與隨機指標追蹤延遲（ns）
  - **Disk I/O**：循序寫入（含 Sync）／讀取速度（MB/s）與 4K 隨機混合 IOPS／延遲
  - **GPU**：瀏覽器 WebGL 2 即時 3D 光線步進著色器壓力測試（平均 FPS、1% Low、填充率與顯示卡偵測）
  - **Network**：多節點 TCP 延遲 Ping、抖動 Jitter 與實測下載速度（離線時自動安全略過不扣分）
- **綜合評分與報表匯出**
  - 滿分 10,000 加權綜合分數、`S+ / S / A / B / C / D` 評級與五維雷達圖
  - 自動硬體瓶頸分析與個人化最佳化建議
  - 本機歷史跑分紀錄自動比對（分數增減標記）
  - 一鍵匯出獨立 **HTML 報告** 與 **JSON 原始數據**

## 使用方式（免安裝 Python）

直接下載並執行對應作業系統的預編譯執行檔（位於 `dist/`）：

- **Windows (64-bit)**：雙擊 `pc-pulse-windows-amd64.exe`
- **macOS (Apple Silicon M1–M4)**：在終端機執行 `chmod +x pc-pulse-macos-arm64 && ./pc-pulse-macos-arm64`
- **macOS (Intel)**：在終端機執行 `chmod +x pc-pulse-macos-amd64 && ./pc-pulse-macos-amd64`
- **Linux (64-bit)**：執行 `chmod +x pc-pulse-linux-amd64 && ./pc-pulse-linux-amd64`

啟動後會自動開啟瀏覽器並顯示即時儀表板。

### 命令列參數

```bash
# 指定埠號（若被佔用將自動切換可用埠）
./pc-pulse-linux-amd64 --port 8765

# 僅啟動伺服器不自動開啟瀏覽器
./pc-pulse-linux-amd64 --no-open

# 純終端機 CLI 跑分模式（直接輸出完整 JSON 報告）
./pc-pulse-linux-amd64 --cli
```
