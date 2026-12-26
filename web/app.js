(() => {
  "use strict";

  const HISTORY_KEY = "pc_pulse_history_v1";
  const THEME_KEY = "pc_pulse_theme_v1";
  const MAX_POINTS = 60;

  const state = {
    specs: null,
    latestMetrics: null,
    lastStatus: null,
    running: false,
    cancelRequested: false,
    pollTimer: null,
    eventSource: null,
    gpuInfo: { renderer: "偵測中...", vendor: "", api: "WebGL 2" },
    series: {
      cpu: [],
      ram: [],
      disk: [],
      net: [],
    },
  };

  const $ = (id) => document.getElementById(id);

  // --- Theme Initialization & Toggle ---
  function initTheme() {
    const saved = localStorage.getItem(THEME_KEY);
    if (saved === "light" || saved === "dark") {
      document.documentElement.setAttribute("data-theme", saved);
    }
    const mq = window.matchMedia("(prefers-color-scheme: dark)");
    mq.addEventListener("change", () => {
      if (!localStorage.getItem(THEME_KEY)) {
        redrawAllSparklines();
        if (state.lastStatus?.results?.summary) {
          renderRadar(state.lastStatus.results.summary.radar);
        }
      }
    });

    $("btn-theme").addEventListener("click", () => {
      const current = document.documentElement.getAttribute("data-theme");
      const sysDark = window.matchMedia("(prefers-color-scheme: dark)").matches;
      const isDark = current ? current === "dark" : sysDark;
      const next = isDark ? "light" : "dark";
      document.documentElement.setAttribute("data-theme", next);
      localStorage.setItem(THEME_KEY, next);
      redrawAllSparklines();
      renderRadar(state.lastStatus?.results?.summary?.radar || { cpu: 0, ram: 0, disk: 0, gpu: 0, network: 0 });
    });
  }

  function cssVar(name) {
    return getComputedStyle(document.documentElement).getPropertyValue(name).trim();
  }

  // --- Formatting Helpers ---
  function formatUptime(sec) {
    if (!sec || sec < 0) return "--";
    const d = Math.floor(sec / 86400);
    const h = Math.floor((sec % 86400) / 3600);
    const m = Math.floor((sec % 3600) / 60);
    if (d > 0) return `${d}天 ${h}時 ${m}分`;
    if (h > 0) return `${h}時 ${m}分`;
    return `${m}分`;
  }

  function formatNet(kbps) {
    if (kbps >= 1024) return `${(kbps / 1024).toFixed(2)} MB/s`;
    return `${kbps.toFixed(1)} KB/s`;
  }

  function escapeHtml(s) {
    return String(s ?? "")
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  // --- Sparkline Renderer ---
  function drawSparkline(canvasId, values, maxVal, colorVar) {
    const canvas = $(canvasId);
    if (!canvas) return;
    const dpr = Math.min(window.devicePixelRatio || 1, 2);
    const rect = canvas.getBoundingClientRect();
    const w = Math.max(120, Math.floor(rect.width || 300));
    const h = Math.max(48, Math.floor(rect.height || 68));
    if (canvas.width !== w * dpr || canvas.height !== h * dpr) {
      canvas.width = w * dpr;
      canvas.height = h * dpr;
    }

    const ctx = canvas.getContext("2d");
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx.clearRect(0, 0, w, h);

    const stroke = cssVar(colorVar) || "#0f766e";
    const gridColor = cssVar("--border-subtle") || "rgba(128,128,128,0.15)";

    // Subtle horizontal reference lines
    ctx.strokeStyle = gridColor;
    ctx.lineWidth = 1;
    [0.25, 0.5, 0.75].forEach((f) => {
      const y = Math.round(h * f) + 0.5;
      ctx.beginPath();
      ctx.moveTo(0, y);
      ctx.lineTo(w, y);
      ctx.stroke();
    });

    if (!values.length) return;
    const ceiling = Math.max(maxVal, ...values, 1);
    const padY = 6;
    const usableH = h - padY * 2;
    const stepX = w / (MAX_POINTS - 1);
    const offset = MAX_POINTS - values.length;

    ctx.beginPath();
    values.forEach((v, i) => {
      const x = (offset + i) * stepX;
      const y = h - padY - (Math.min(v, ceiling) / ceiling) * usableH;
      if (i === 0) ctx.moveTo(x, y);
      else ctx.lineTo(x, y);
    });

    ctx.strokeStyle = stroke;
    ctx.lineWidth = 2;
    ctx.lineJoin = "round";
    ctx.stroke();

    // Soft translucent fill under curve (compatible with rgb/oklch/hex CSS colors)
    const lastX = (offset + values.length - 1) * stepX;
    const firstX = offset * stepX;
    ctx.lineTo(lastX, h);
    ctx.lineTo(firstX, h);
    ctx.closePath();

    ctx.save();
    ctx.globalAlpha = 0.16;
    ctx.fillStyle = stroke;
    ctx.fill();
    ctx.restore();
  }

  function redrawAllSparklines() {
    drawSparkline("chart-cpu", state.series.cpu, 100, "--accent-primary");
    drawSparkline("chart-ram", state.series.ram, 100, "--accent-blue");
    drawSparkline("chart-disk", state.series.disk, 20, "--accent-amber");
    drawSparkline("chart-net", state.series.net, 500, "--accent-green");
  }

  // --- SVG Radar Chart ---
  function renderRadar(radar) {
    const svg = $("radar-svg");
    if (!svg) return;
    const cx = 160, cy = 140, maxR = 96;
    const axes = [
      { key: "cpu", label: "CPU" },
      { key: "ram", label: "RAM" },
      { key: "disk", label: "硬碟" },
      { key: "gpu", label: "GPU" },
      { key: "network", label: "網路" },
    ];
    const n = axes.length;
    const angleFor = (i) => (-Math.PI / 2) + (i * 2 * Math.PI) / n;

    const ringColor = cssVar("--border-strong") || "rgba(128,128,128,0.25)";
    const textColor = cssVar("--text-secondary") || "#9aa5b1";
    const accent = cssVar("--accent-primary") || "#0f766e";

    let html = "";
    // Concentric pentagons
    [0.25, 0.5, 0.75, 1.0].forEach((frac) => {
      const pts = [];
      for (let i = 0; i < n; i++) {
        const a = angleFor(i);
        pts.push(`${(cx + Math.cos(a) * maxR * frac).toFixed(1)},${(cy + Math.sin(a) * maxR * frac).toFixed(1)}`);
      }
      html += `<polygon points="${pts.join(" ")}" fill="none" stroke="${ringColor}" stroke-width="1"/>`;
    });

    // Axis spokes & labels
    axes.forEach((ax, i) => {
      const a = angleFor(i);
      const x2 = cx + Math.cos(a) * maxR;
      const y2 = cy + Math.sin(a) * maxR;
      const lx = cx + Math.cos(a) * (maxR + 24);
      const ly = cy + Math.sin(a) * (maxR + 18);
      const val = Math.max(0, Math.min(100, Number(radar?.[ax.key] || 0)));
      html += `<line x1="${cx}" y1="${cy}" x2="${x2.toFixed(1)}" y2="${y2.toFixed(1)}" stroke="${ringColor}" stroke-width="1"/>`;
      html += `<text x="${lx.toFixed(1)}" y="${ly.toFixed(1)}" text-anchor="middle" dominant-baseline="middle" fill="${textColor}" font-size="12" font-weight="600">${ax.label} (${val})</text>`;
    });

    // Data polygon
    const dataPts = axes.map((ax, i) => {
      const a = angleFor(i);
      const v = Math.max(0, Math.min(100, Number(radar?.[ax.key] || 0))) / 100;
      const r = Math.max(v * maxR, v > 0 ? 6 : 0);
      return [cx + Math.cos(a) * r, cy + Math.sin(a) * r];
    });
    const ptStr = dataPts.map((p) => `${p[0].toFixed(1)},${p[1].toFixed(1)}`).join(" ");
    html += `<polygon points="${ptStr}" fill="${accent}" fill-opacity="0.24" stroke="${accent}" stroke-width="2.2" stroke-linejoin="round"/>`;
    dataPts.forEach(([x, y]) => {
      html += `<circle cx="${x.toFixed(1)}" cy="${y.toFixed(1)}" r="3.8" fill="${accent}"/>`;
    });

    svg.innerHTML = html;
  }

  // --- Specs & Telemetry Rendering ---
  async function loadSpecs() {
    try {
      const resp = await fetch("/api/specs");
      if (!resp.ok) throw new Error("specs failed");
      const specs = await resp.json();
      state.specs = specs;
      renderSpecs(specs);
    } catch (e) {
      $("host-summary").textContent = "無法讀取硬體資訊";
    }
  }

  function renderSpecs(s) {
    $("host-summary").textContent = `${s.hostname || "本機"} · ${s.platform || s.os} (${s.arch}) · ${s.logicalThreads} 執行緒 · ${s.totalRamGB} GB RAM`;
    $("meta-cpu-cores").textContent = `${s.physicalCores} 核 / ${s.logicalThreads} 執行緒`;
    $("val-cpu-mhz").textContent = s.cpuMhz ? `${Math.round(s.cpuMhz)} MHz` : "-- MHz";
    $("meta-ram-total").textContent = `${s.totalRamGB} GB`;
    $("cpu-model-label").textContent = s.cpuModel || "未知處理器";

    $("spec-host").textContent = s.hostname || "--";
    $("spec-os").textContent = `${s.platform || s.os} ${s.platformVersion || ""} (${s.arch})`.trim();
    $("spec-kernel").textContent = s.kernelVersion || "--";
    $("spec-cpu").textContent = s.cpuModel || "--";
    $("spec-cores").textContent = `${s.physicalCores} 實體核心 / ${s.logicalThreads} 邏輯執行緒`;
    $("spec-ram").textContent = `${s.totalRamGB} GB RAM · ${s.totalSwapGB} GB Swap`;
    $("spec-gpu").textContent = (s.gpus && s.gpus.length) ? s.gpus.join(" / ") : "透過瀏覽器偵測";
    $("spec-bat").textContent = s.battery?.label || "電源直供";

    // Disk partitions table
    const tbody = $("disk-table-body");
    if (!s.disks || !s.disks.length) {
      tbody.innerHTML = `<tr><td colspan="5" class="empty-cell">無法取得磁碟分區資訊</td></tr>`;
      return;
    }
    tbody.innerHTML = s.disks.map((d) => {
      const color = d.usedPercent > 88 ? "var(--accent-red)" : d.usedPercent > 72 ? "var(--accent-amber)" : "var(--accent-primary)";
      return `<tr>
        <th scope="row" class="mono">${escapeHtml(d.mountpoint)}</th>
        <td data-label="檔案系統" class="mono">${escapeHtml(d.fstype || "--")}</td>
        <td data-label="已用 / 總容量" class="mono">${d.usedGB.toFixed(1)} / ${d.totalGB.toFixed(1)} GB</td>
        <td data-label="剩餘空間" class="mono">${d.freeGB.toFixed(1)} GB</td>
        <td data-label="使用率">
          <span class="usage-pill mono">
            <span class="usage-mini-track" aria-hidden="true">
              <span class="usage-mini-fill" style="inline-size:${Math.min(100, d.usedPercent)}%;background:${color}"></span>
            </span>
            ${d.usedPercent.toFixed(1)}%
          </span>
        </td>
      </tr>`;
    }).join("");
  }

  function pushSeries(arr, val) {
    arr.push(val);
    if (arr.length > MAX_POINTS) arr.shift();
  }

  function renderMetrics(m) {
    state.latestMetrics = m;
    $("val-cpu").textContent = `${m.cpuPercent.toFixed(1)}%`;
    $("val-ram").textContent = `${m.ramPercent.toFixed(1)}%`;
    $("val-ram-used").textContent = `${m.ramUsedGB.toFixed(1)} / ${m.ramTotalGB.toFixed(1)} GB`;

    const totalDisk = m.diskReadMBs + m.diskWriteMBs;
    $("val-disk-io").textContent = `${totalDisk.toFixed(1)} MB/s`;
    $("val-disk-rw").textContent = `R ${m.diskReadMBs.toFixed(1)} · W ${m.diskWriteMBs.toFixed(1)}`;

    const totalNet = m.netRecvKBs + m.netSentKBs;
    $("val-net-io").textContent = formatNet(totalNet);
    $("val-net-du").textContent = `↓ ${formatNet(m.netRecvKBs)} · ↑ ${formatNet(m.netSentKBs)}`;

    $("val-temp").textContent = m.tempAvailable ? `${m.tempCelsius.toFixed(1)} °C` : "感測器未公開";
    $("val-battery").textContent = m.battery?.label || "AC 供電";
    $("val-uptime").textContent = formatUptime(m.uptimeSec);

    pushSeries(state.series.cpu, m.cpuPercent);
    pushSeries(state.series.ram, m.ramPercent);
    pushSeries(state.series.disk, totalDisk);
    pushSeries(state.series.net, totalNet);
    redrawAllSparklines();

    renderPerCore(m.perCore || []);
  }

  function renderPerCore(cores) {
    const grid = $("core-grid");
    if (!cores.length) return;
    if (grid.children.length !== cores.length) {
      grid.innerHTML = cores.map((_, i) => `
        <div class="core-cell">
          <div class="core-cell-top mono">
            <span>Core ${i}</span>
            <strong id="core-val-${i}">0%</strong>
          </div>
          <div class="core-bar-track"><div class="core-bar-fill" id="core-bar-${i}"></div></div>
        </div>
      `).join("");
    }
    cores.forEach((pct, i) => {
      const valEl = $(`core-val-${i}`);
      const barEl = $(`core-bar-${i}`);
      if (valEl) valEl.textContent = `${pct.toFixed(0)}%`;
      if (barEl) {
        barEl.style.inlineSize = `${Math.min(100, Math.max(0, pct))}%`;
        barEl.style.background = pct >= 85 ? "var(--accent-red)" : pct >= 60 ? "var(--accent-amber)" : "var(--accent-primary)";
      }
    });
  }

  function connectStream() {
    const badge = $("conn-badge");
    const text = $("conn-text");
    if (state.eventSource) {
      state.eventSource.close();
    }
    const es = new EventSource("/api/stream");
    state.eventSource = es;

    es.onopen = () => {
      badge.className = "conn-badge connected";
      text.textContent = "即時監控運行中 (1Hz)";
    };

    es.onmessage = (ev) => {
      try {
        const data = JSON.parse(ev.data);
        renderMetrics(data);
      } catch (_) {}
    };

    es.onerror = () => {
      badge.className = "conn-badge error";
      text.textContent = "重新連線中...";
    };
  }

  // --- GPU Detection & WebGL 2 Procedural Raymarching Benchmark ---
  function detectWebGLInfo() {
    const canvas = document.createElement("canvas");
    const gl = canvas.getContext("webgl2") || canvas.getContext("webgl");
    if (!gl) {
      state.gpuInfo = { renderer: "Canvas 2D 軟體渲染模式", vendor: "Browser", api: "Canvas 2D" };
    } else {
      const api = gl instanceof WebGL2RenderingContext ? "WebGL 2" : "WebGL 1";
      const dbg = gl.getExtension("WEBGL_debug_renderer_info");
      const renderer = dbg ? gl.getParameter(dbg.UNMASKED_RENDERER_WEBGL) : gl.getParameter(gl.RENDERER);
      const vendor = dbg ? gl.getParameter(dbg.UNMASKED_VENDOR_WEBGL) : gl.getParameter(gl.VENDOR);
      state.gpuInfo = { renderer: String(renderer || "WebGL GPU"), vendor: String(vendor || ""), api };
    }
    $("gpu-renderer-line").textContent = `${state.gpuInfo.api} · ${state.gpuInfo.renderer}`;
  }

  async function runGPUBenchmark(durationMs = 3000) {
    const canvas = $("gpu-canvas");
    const overlay = $("gpu-overlay");
    const liveFpsEl = $("gpu-live-fps");
    overlay.classList.add("hidden");

    const gl = canvas.getContext("webgl2", { antialias: false, powerPreference: "high-performance" })
      || canvas.getContext("webgl", { antialias: false, powerPreference: "high-performance" });

    if (!gl) {
      return runCanvas2DFallback(canvas, overlay, liveFpsEl, durationMs);
    }

    const isGL2 = typeof WebGL2RenderingContext !== "undefined" && gl instanceof WebGL2RenderingContext;
    const vsSrc = `
      attribute vec2 a_pos;
      void main() { gl_Position = vec4(a_pos, 0.0, 1.0); }
    `;
    // Heavy procedural raymarch + fractal surface detail shader to exercise GPU ALU & fillrate
    const fsSrc = `
      precision highp float;
      uniform vec2 u_res;
      uniform float u_time;

      float mapScene(vec3 p) {
        vec3 q = p;
        float s = 1.0;
        for (int i = 0; i < 4; i++) {
          q = abs(q) - vec3(0.42, 0.38, 0.44);
          float a = u_time * 0.28 + float(i) * 0.4;
          float c = cos(a), sn = sin(a);
          q.xz = mat2(c, -sn, sn, c) * q.xz;
          q.xy = mat2(c, sn, -sn, c) * q.xy;
          q *= 1.35;
          s *= 1.35;
        }
        float d1 = (length(q) - 0.85) / s;
        float d2 = length(p) - 1.15;
        return max(d1, d2);
      }

      vec3 calcNormal(vec3 p) {
        vec2 e = vec2(0.0025, 0.0);
        return normalize(vec3(
          mapScene(p + e.xyy) - mapScene(p - e.xyy),
          mapScene(p + e.yxy) - mapScene(p - e.yxy),
          mapScene(p + e.yyx) - mapScene(p - e.yyx)
        ));
      }

      void main() {
        vec2 uv = (gl_FragCoord.xy - 0.5 * u_res) / u_res.y;
        vec3 ro = vec3(0.0, 0.0, 3.1);
        vec3 rd = normalize(vec3(uv, -1.45));
        float t = 0.0;
        float hit = 0.0;
        for (int i = 0; i < 56; i++) {
          vec3 p = ro + rd * t;
          float d = mapScene(p);
          if (d < 0.002) { hit = 1.0; break; }
          if (t > 6.5) break;
          t += d * 0.85;
        }
        vec3 col = vec3(0.05, 0.07, 0.09) + 0.06 * uv.y;
        if (hit > 0.5) {
          vec3 p = ro + rd * t;
          vec3 n = calcNormal(p);
          vec3 l1 = normalize(vec3(0.8, 0.9, 0.6));
          vec3 l2 = normalize(vec3(-0.7, -0.4, 0.5));
          float diff1 = max(dot(n, l1), 0.0);
          float diff2 = max(dot(n, l2), 0.0);
          float spec = pow(max(dot(reflect(-l1, n), -rd), 0.0), 28.0);
          vec3 base = mix(vec3(0.08, 0.55, 0.52), vec3(0.18, 0.58, 0.85), 0.5 + 0.5 * n.y);
          col = base * (0.22 + 0.85 * diff1) + vec3(0.95, 0.72, 0.32) * diff2 * 0.25 + vec3(0.9) * spec * 0.6;
          col *= exp(-0.14 * t);
        }
        gl_FragColor = vec4(pow(col, vec3(0.88)), 1.0);
      }
    `;

    function compile(type, src) {
      const sh = gl.createShader(type);
      gl.shaderSource(sh, src);
      gl.compileShader(sh);
      if (!gl.getShaderParameter(sh, gl.COMPILE_STATUS)) {
        throw new Error(gl.getShaderInfoLog(sh));
      }
      return sh;
    }

    const prog = gl.createProgram();
    gl.attachShader(prog, compile(gl.VERTEX_SHADER, vsSrc));
    gl.attachShader(prog, compile(gl.FRAGMENT_SHADER, fsSrc));
    gl.linkProgram(prog);
    gl.useProgram(prog);

    const buf = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, buf);
    gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-1, -1, 1, -1, -1, 1, 1, 1]), gl.STATIC_DRAW);
    const posLoc = gl.getAttribLocation(prog, "a_pos");
    gl.enableVertexAttribArray(posLoc);
    gl.vertexAttribPointer(posLoc, 2, gl.FLOAT, false, 0, 0);

    const uRes = gl.getUniformLocation(prog, "u_res");
    const uTime = gl.getUniformLocation(prog, "u_time");

    // Fixed internal stress resolution (640x360 = 230,400 pixels per frame) for cross-display fairness
    canvas.width = 640;
    canvas.height = 360;
    gl.viewport(0, 0, canvas.width, canvas.height);

    const frameTimes = [];
    const start = performance.now();
    let last = start;

    await new Promise((resolve) => {
      function tick(now) {
        if (state.cancelRequested || now - start >= durationMs) {
          resolve();
          return;
        }
        const dt = now - last;
        last = now;
        if (dt > 0 && dt < 1000) frameTimes.push(dt);

        gl.uniform2f(uRes, canvas.width, canvas.height);
        gl.uniform1f(uTime, (now - start) * 0.001);
        gl.drawArrays(gl.TRIANGLE_STRIP, 0, 4);
        gl.finish();

        if (frameTimes.length % 6 === 0 && dt > 0) {
          liveFpsEl.textContent = `${(1000 / dt).toFixed(1)} FPS`;
        }
        requestAnimationFrame(tick);
      }
      requestAnimationFrame(tick);
    });

    const elapsed = Math.max(1, performance.now() - start);
    const totalFrames = Math.max(1, frameTimes.length);
    const avgFrameMs = frameTimes.reduce((a, b) => a + b, 0) / totalFrames;
    const avgFps = 1000 / Math.max(avgFrameMs, 0.1);
    const sorted = [...frameTimes].sort((a, b) => b - a);
    const p99Idx = Math.max(0, Math.floor(sorted.length * 0.01));
    const low1Fps = 1000 / Math.max(sorted[p99Idx] || avgFrameMs, 0.1);
    const fillrate = (canvas.width * canvas.height * avgFps) / 1e6;

    liveFpsEl.textContent = `完成 · ${avgFps.toFixed(1)} FPS`;
    overlay.classList.remove("hidden");
    $("gpu-overlay-text").textContent = `GPU 測試完成：平均 ${avgFps.toFixed(1)} FPS (1% Low: ${low1Fps.toFixed(1)} FPS)`;

    return {
      renderer: state.gpuInfo.renderer,
      vendor: state.gpuInfo.vendor,
      api: isGL2 ? "WebGL 2" : "WebGL 1",
      avgFps: Number(avgFps.toFixed(2)),
      low1Fps: Number(low1Fps.toFixed(2)),
      frameTimeMs: Number(avgFrameMs.toFixed(2)),
      fillrateMPixSec: Number(fillrate.toFixed(2)),
      durationMs: Math.round(elapsed),
    };
  }

  async function runCanvas2DFallback(canvas, overlay, liveFpsEl, durationMs) {
    canvas.width = 640;
    canvas.height = 360;
    const ctx = canvas.getContext("2d");
    const frameTimes = [];
    const start = performance.now();
    let last = start;
    await new Promise((resolve) => {
      function tick(now) {
        if (state.cancelRequested || now - start >= durationMs) {
          resolve();
          return;
        }
        const dt = now - last;
        last = now;
        if (dt > 0 && dt < 1000) frameTimes.push(dt);
        ctx.fillStyle = "#0e1318";
        ctx.fillRect(0, 0, 640, 360);
        const t = (now - start) * 0.002;
        for (let i = 0; i < 420; i++) {
          const x = 320 + Math.cos(t + i * 0.11) * (40 + (i % 140));
          const y = 180 + Math.sin(t * 1.3 + i * 0.09) * (30 + (i % 120));
          ctx.fillStyle = i % 2 === 0 ? "rgba(45,212,191,0.45)" : "rgba(56,189,248,0.45)";
          ctx.fillRect(x, y, 8, 8);
        }
        requestAnimationFrame(tick);
      }
      requestAnimationFrame(tick);
    });
    const avgMs = frameTimes.length ? frameTimes.reduce((a, b) => a + b, 0) / frameTimes.length : 33;
    const avgFps = 1000 / Math.max(avgMs, 0.1);
    liveFpsEl.textContent = `完成 · ${avgFps.toFixed(1)} FPS`;
    overlay.classList.remove("hidden");
    $("gpu-overlay-text").textContent = `Canvas 2D 回退測試完成：${avgFps.toFixed(1)} FPS`;
    return {
      renderer: "Canvas 2D Software Renderer",
      vendor: "Browser",
      api: "Canvas 2D",
      avgFps: Number(avgFps.toFixed(2)),
      low1Fps: Number((avgFps * 0.85).toFixed(2)),
      frameTimeMs: Number(avgMs.toFixed(2)),
      fillrateMPixSec: Number(((640 * 360 * avgFps) / 1e6).toFixed(2)),
      durationMs: Math.round(performance.now() - start),
    };
  }

  // --- Benchmark Orchestration ---
  function setControlsRunning(running, keepProgressVisible = false) {
    state.running = running;
    $("btn-run-all").disabled = running;
    $("btn-cancel").hidden = !running;
    document.querySelectorAll(".single-run-bar button").forEach((b) => {
      b.disabled = running;
    });
    if (!keepProgressVisible) {
      $("progress-panel").hidden = !running && !state.lastStatus;
    }
  }

  async function startBenchmark(target) {
    if (state.running) return;
    state.cancelRequested = false;
    setControlsRunning(true);
    $("progress-panel").hidden = false;

    if (target === "gpu") {
      updateProgress("正在執行 GPU WebGL 2 即時著色器壓力測試...", 45);
      const gpuRes = await runGPUBenchmark(3200);
      if (!state.cancelRequested) {
        const resp = await fetch("/api/benchmark/gpu", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(gpuRes),
        });
        if (!resp.ok) {
          updateProgress(`GPU 結果送出失敗 (HTTP ${resp.status})`, 0);
          setControlsRunning(false, true);
          return;
        }
        const snap = await resp.json();
        applyBenchmarkSnapshot(snap, false);
        updateProgress("GPU 測試完成", 100);
      }
      setControlsRunning(false, true);
      return;
    }

    updateProgress("正在啟動原生硬體跑分引擎...", 5);
    const resp = await fetch("/api/benchmark/start", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ target }),
    });
    if (!resp.ok) {
      const err = await resp.json().catch(() => ({}));
      updateProgress(`無法啟動測試: ${err.error || `HTTP ${resp.status}`}`, 0);
      setControlsRunning(false, true);
      return;
    }

    // Poll until backend completes
    await new Promise((resolve) => {
      const poll = async () => {
        try {
          const r = await fetch("/api/benchmark/status");
          const snap = await r.json();
          const scaledPct = target === "all" ? Math.min(82, Math.round(snap.progress * 0.82)) : snap.progress;
          updateProgress(snap.phaseLabel || "執行中...", scaledPct);
          applyBenchmarkSnapshot(snap, false);
          if (!snap.running) {
            resolve();
            return;
          }
        } catch (_) {}
        state.pollTimer = setTimeout(poll, 250);
      };
      poll();
    });

    // If running full suite and not cancelled, run WebGL2 GPU stage next!
    if (target === "all" && !state.cancelRequested && state.lastStatus?.phase !== "cancelled") {
      updateProgress("正在執行 GPU WebGL 2 即時著色器壓力測試...", 88);
      const gpuRes = await runGPUBenchmark(3200);
      if (!state.cancelRequested) {
        const r2 = await fetch("/api/benchmark/gpu", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(gpuRes),
        });
        const finalSnap = await r2.json();
        applyBenchmarkSnapshot(finalSnap, true);
        updateProgress("全方位電腦性能檢測已完成！", 100);
      }
    } else if (state.lastStatus?.phase === "done") {
      updateProgress("單項測試已完成", 100);
    }

    setControlsRunning(false);
  }

  async function cancelBenchmark() {
    state.cancelRequested = true;
    clearTimeout(state.pollTimer);
    await fetch("/api/benchmark/cancel", { method: "POST" }).catch(() => {});
    updateProgress("已手動中止測試", 0);
    setControlsRunning(false);
  }

  function updateProgress(label, pct) {
    $("progress-phase").textContent = label;
    $("progress-pct").textContent = `${pct}%`;
    $("bench-progress").value = pct;
  }

  function applyBenchmarkSnapshot(snap, saveToHistory) {
    state.lastStatus = snap;
    const res = snap?.results || {};

    if (res.cpu) {
      $("score-cpu").textContent = res.cpu.score.toLocaleString();
      $("cpu-single").textContent = res.cpu.singleCoreScore.toLocaleString();
      $("cpu-multi").textContent = res.cpu.multiCoreScore.toLocaleString();
      $("cpu-scale").textContent = `${res.cpu.scalingFactor.toFixed(2)}x (${res.cpu.threads}T)`;
      $("cpu-int").textContent = `${res.cpu.multiIntMops.toFixed(1)} Mops/s`;
      $("cpu-fp64").textContent = `${res.cpu.multiFp64Mflops.toFixed(0)} MFLOPS`;
      $("cpu-sha").textContent = `${res.cpu.sha256MBs.toFixed(1)} MB/s`;
    }

    if (res.ram) {
      $("score-ram").textContent = res.ram.score.toLocaleString();
      $("ram-read").textContent = `${res.ram.readGBs.toFixed(2)} GB/s`;
      $("ram-write").textContent = `${res.ram.writeGBs.toFixed(2)} GB/s`;
      $("ram-copy").textContent = `${res.ram.copyGBs.toFixed(2)} GB/s`;
      $("ram-lat").textContent = `${res.ram.latencyNs.toFixed(1)} ns`;
      $("ram-buf").textContent = `${res.ram.bufferMB} MB`;
    }

    if (res.disk) {
      $("score-disk").textContent = res.disk.score.toLocaleString();
      $("disk-read").textContent = `${res.disk.seqReadMBs.toFixed(1)} MB/s`;
      $("disk-write").textContent = `${res.disk.seqWriteMBs.toFixed(1)} MB/s`;
      $("disk-iops").textContent = `${Math.round(res.disk.rand4kIops).toLocaleString()} IOPS`;
      $("disk-lat").textContent = `${res.disk.rand4kLatencyMs.toFixed(3)} ms`;
      $("disk-size").textContent = `${res.disk.testSizeMB} MB`;
    }

    if (res.gpu) {
      $("score-gpu").textContent = res.gpu.skipped ? "略過" : res.gpu.score.toLocaleString();
      $("gpu-api").textContent = res.gpu.api || "--";
      $("gpu-fps").textContent = `${res.gpu.avgFps.toFixed(1)} FPS`;
      $("gpu-low1").textContent = `${res.gpu.low1Fps.toFixed(1)} FPS`;
      $("gpu-ft").textContent = `${res.gpu.frameTimeMs.toFixed(2)} ms`;
      $("gpu-fill").textContent = `${res.gpu.fillrateMPixSec.toFixed(1)} MPix/s`;
    }

    if (res.network) {
      $("score-net").textContent = res.network.offline ? "離線" : res.network.score.toLocaleString();
      $("net-ping").textContent = res.network.offline ? "無法連線" : `${res.network.avgPingMs.toFixed(1)} ms`;
      $("net-min-ping").textContent = res.network.offline ? "--" : `${res.network.minPingMs.toFixed(1)} ms`;
      $("net-jitter").textContent = res.network.offline ? "--" : `${res.network.jitterMs.toFixed(1)} ms`;
      $("net-dl").textContent = res.network.downloadMbps > 0 ? `${res.network.downloadMbps.toFixed(1)} Mbps` : "受限 / 未測";
      $("net-ep").textContent = res.network.endpoint || "--";
      const noteEl = $("net-note");
      if (res.network.note) {
        noteEl.textContent = res.network.note;
        noteEl.hidden = false;
      } else {
        noteEl.hidden = true;
      }
    }

    if (res.summary) {
      $("overall-score").textContent = res.summary.overallScore.toLocaleString();
      $("grade-badge").textContent = res.summary.grade;
      $("grade-label").textContent = res.summary.gradeLabel;
      $("bottleneck-val").textContent = res.summary.bottleneck;
      renderRadar(res.summary.radar);

      const recUl = $("rec-list");
      recUl.innerHTML = (res.summary.recommendations || [])
        .map((r) => `<li>${escapeHtml(r)}</li>`)
        .join("");

      $("btn-export-json").disabled = false;
      $("btn-export-html").disabled = false;

      if (saveToHistory && res.summary.overallScore > 0) {
        saveHistoryEntry(res);
      }
    }
  }

  // --- History Management ---
  function loadHistory() {
    try {
      return JSON.parse(localStorage.getItem(HISTORY_KEY) || "[]");
    } catch {
      return [];
    }
  }

  function saveHistoryEntry(res) {
    const list = loadHistory();
    list.unshift({
      time: new Date().toLocaleString("zh-TW", { hour12: false }),
      grade: res.summary.grade,
      overall: res.summary.overallScore,
      cpu: res.cpu?.score ?? 0,
      ram: res.ram?.score ?? 0,
      disk: res.disk?.score ?? 0,
      gpu: res.gpu?.score ?? 0,
      net: res.network?.offline ? null : (res.network?.score ?? 0),
    });
    localStorage.setItem(HISTORY_KEY, JSON.stringify(list.slice(0, 15)));
    renderHistory();
  }

  function renderHistory() {
    const list = loadHistory();
    const tbody = $("history-table-body");
    if (!list.length) {
      tbody.innerHTML = `<tr><td colspan="8" class="empty-cell">尚無歷史紀錄，完成跑分後將自動記錄。</td></tr>`;
      return;
    }
    tbody.innerHTML = list.map((item, idx) => {
      const prev = list[idx + 1];
      let deltaHtml = "";
      if (prev && typeof prev.overall === "number") {
        const diff = item.overall - prev.overall;
        if (diff > 0) deltaHtml = `<span class="delta-pos">+${diff}</span>`;
        else if (diff < 0) deltaHtml = `<span class="delta-neg">${diff}</span>`;
      }
      return `<tr>
        <th scope="row" class="mono">${escapeHtml(item.time)}</th>
        <td data-label="等級" class="mono"><strong>${escapeHtml(item.grade)}</strong></td>
        <td data-label="總分" class="mono">${item.overall.toLocaleString()}${deltaHtml}</td>
        <td data-label="CPU" class="mono">${item.cpu ? item.cpu.toLocaleString() : "--"}</td>
        <td data-label="RAM" class="mono">${item.ram ? item.ram.toLocaleString() : "--"}</td>
        <td data-label="磁碟" class="mono">${item.disk ? item.disk.toLocaleString() : "--"}</td>
        <td data-label="GPU" class="mono">${item.gpu ? item.gpu.toLocaleString() : "--"}</td>
        <td data-label="網路" class="mono">${item.net === null ? "離線" : (item.net ? item.net.toLocaleString() : "--")}</td>
      </tr>`;
    }).join("");
  }

  // --- Export JSON & Standalone HTML Report ---
  function downloadFile(filename, content, mime) {
    const blob = new Blob([content], { type: mime });
    const a = document.createElement("a");
    a.href = URL.createObjectURL(blob);
    a.download = filename;
    document.body.appendChild(a);
    a.click();
    setTimeout(() => {
      URL.revokeObjectURL(a.href);
      a.remove();
    }, 500);
  }

  function exportJSON() {
    if (!state.lastStatus) return;
    const payload = {
      generatedAt: new Date().toISOString(),
      tool: "PC Pulse 1.0",
      specs: state.specs,
      benchmark: state.lastStatus.results,
    };
    downloadFile(`pc-pulse-report-${Date.now()}.json`, JSON.stringify(payload, null, 2), "application/json");
  }

  function exportHTMLReport() {
    if (!state.lastStatus?.results?.summary) return;
    const r = state.lastStatus.results;
    const s = state.specs || {};
    const sum = r.summary;
    const now = new Date().toLocaleString("zh-TW", { hour12: false });

    const html = `<!DOCTYPE html>
<html lang="zh-Hant">
<head>
<meta charset="UTF-8"><title>PC Pulse 性能檢測報告 - ${escapeHtml(s.hostname || "本機")}</title>
<style>
  body{font-family:-apple-system,BlinkMacSystemFont,"Noto Sans TC",sans-serif;max-width:860px;margin:2rem auto;padding:0 1.25rem;color:#111827;line-height:1.6}
  h1,h2{letter-spacing:-0.02em} .meta{color:#6b7280;font-size:.9rem}
  .hero{display:flex;justify-content:space-between;align-items:center;padding:1.25rem 1.5rem;border:1px solid #d1d5db;border-radius:12px;margin:1.25rem 0;background:#f9fafb}
  .score{font-size:2.4rem;font-weight:800;font-family:monospace} .grade{font-size:2rem;font-weight:800;color:#0f766e;padding:.4rem 1rem;border:2px solid #0f766e;border-radius:10px}
  table{width:100%;border-collapse:collapse;margin:1rem 0} th,td{text-align:left;padding:.6rem .75rem;border-bottom:1px solid #e5e7eb} th{color:#4b5563}
</style>
</head>
<body>
  <h1>PC Pulse 電腦性能檢測報告</h1>
  <p class="meta">產生時間：${escapeHtml(now)} ｜ 主機：${escapeHtml(s.hostname || "--")} ｜ 系統：${escapeHtml(s.platform || s.os || "")} (${escapeHtml(s.arch || "")})</p>
  <div class="hero">
    <div><div class="score">${sum.overallScore.toLocaleString()} / 10,000</div><div>${escapeHtml(sum.gradeLabel)} · 瓶頸分析：${escapeHtml(sum.bottleneck)}</div></div>
    <div class="grade">${escapeHtml(sum.grade)}</div>
  </div>
  <h2>各子系統跑分明細</h2>
  <table>
    <thead><tr><th>項目</th><th>分數</th><th>核心實測數據</th></tr></thead>
    <tbody>
      <tr><td>CPU 運算</td><td>${r.cpu ? r.cpu.score : "--"}</td><td>單核 ${r.cpu?.singleCoreScore ?? "--"} / 多核 ${r.cpu?.multiCoreScore ?? "--"} / SHA-256 ${r.cpu?.sha256MBs ?? "--"} MB/s</td></tr>
      <tr><td>記憶體 RAM</td><td>${r.ram ? r.ram.score : "--"}</td><td>讀 ${r.ram?.readGBs ?? "--"} / 寫 ${r.ram?.writeGBs ?? "--"} / 複製 ${r.ram?.copyGBs ?? "--"} GB/s · 延遲 ${r.ram?.latencyNs ?? "--"} ns</td></tr>
      <tr><td>硬碟 I/O</td><td>${r.disk ? r.disk.score : "--"}</td><td>循序讀 ${r.disk?.seqReadMBs ?? "--"} / 寫 ${r.disk?.seqWriteMBs ?? "--"} MB/s · 4K ${r.disk ? Math.round(r.disk.rand4kIops) : "--"} IOPS</td></tr>
      <tr><td>GPU 渲染</td><td>${r.gpu ? r.gpu.score : "--"}</td><td>${escapeHtml(r.gpu?.renderer || "--")} · 平均 ${r.gpu?.avgFps ?? "--"} FPS (1% Low ${r.gpu?.low1Fps ?? "--"})</td></tr>
      <tr><td>網路品質</td><td>${r.network?.offline ? "離線" : (r.network?.score ?? "--")}</td><td>Ping ${r.network?.avgPingMs ?? "--"} ms · 抖動 ${r.network?.jitterMs ?? "--"} ms · 下載 ${r.network?.downloadMbps ?? "--"} Mbps</td></tr>
    </tbody>
  </table>
  <h2>診斷與最佳化建議</h2>
  <ul>${(sum.recommendations || []).map((rec) => `<li>${escapeHtml(rec)}</li>`).join("")}</ul>
</body></html>`;
    downloadFile(`pc-pulse-report-${Date.now()}.html`, html, "text/html;charset=utf-8");
  }

  // --- Bootstrap ---
  function init() {
    initTheme();
    detectWebGLInfo();
    renderRadar({ cpu: 0, ram: 0, disk: 0, gpu: 0, network: 0 });
    renderHistory();
    loadSpecs();
    connectStream();

    $("btn-run-all").addEventListener("click", () => startBenchmark("all"));
    $("btn-cancel").addEventListener("click", cancelBenchmark);
    $("btn-export-json").addEventListener("click", exportJSON);
    $("btn-export-html").addEventListener("click", exportHTMLReport);
    $("btn-clear-history").addEventListener("click", () => {
      localStorage.removeItem(HISTORY_KEY);
      renderHistory();
    });

    document.querySelectorAll(".single-run-bar button").forEach((btn) => {
      btn.addEventListener("click", () => startBenchmark(btn.dataset.target));
    });

    // Load any existing benchmark state on refresh
    fetch("/api/benchmark/status")
      .then((r) => r.json())
      .then((snap) => {
        if (snap && snap.phase !== "idle") {
          applyBenchmarkSnapshot(snap, false);
        }
      })
      .catch(() => {});

    window.addEventListener("resize", redrawAllSparklines);
  }

  init();
})();
