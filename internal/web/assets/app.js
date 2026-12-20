(() => {
  const tokenMeta = document.querySelector('meta[name="cic-session-token"]');
  const sessionToken = tokenMeta ? tokenMeta.getAttribute("content") || "" : "";
  let scanMode = "live";
  let lastReport = null;
  let heartbeatTimer = null;

  const modeLiveBtn = document.getElementById("modeLiveBtn");
  const modeSimBtn = document.getElementById("modeSimBtn");
  const liveFields = document.getElementById("liveFields");
  const simFields = document.getElementById("simFields");
  const portSelect = document.getElementById("portSelect");
  const portHint = document.getElementById("portHint");
  const refreshPortsBtn = document.getElementById("refreshPortsBtn");
  const baudSelect = document.getElementById("baudSelect");
  const simProfileSelect = document.getElementById("simProfileSelect");
  const protocolSelect = document.getElementById("protocolSelect");
  const framingSelect = document.getElementById("framingSelect");
  const ecuInput = document.getElementById("ecuInput");
  const scanForm = document.getElementById("scanForm");
  const scanBtn = document.getElementById("scanBtn");
  const statusBanner = document.getElementById("statusBanner");
  const resultsSection = document.getElementById("resultsSection");
  const traceDetails = document.getElementById("traceDetails");
  const traceOutput = document.getElementById("traceOutput");
  const quitBtn = document.getElementById("quitBtn");
  const downloadJsonBtn = document.getElementById("downloadJsonBtn");
  const copySummaryBtn = document.getElementById("copySummaryBtn");

  function setMode(mode) {
    scanMode = mode;
    const isLive = mode === "live";
    modeLiveBtn.classList.toggle("active", isLive);
    modeSimBtn.classList.toggle("active", !isLive);
    liveFields.classList.toggle("hidden", !isLive);
    simFields.classList.toggle("hidden", isLive);
  }

  function showStatus(kind, message) {
    statusBanner.className = "status-banner " + kind;
    statusBanner.textContent = message;
    statusBanner.classList.remove("hidden");
  }

  function clearStatus() {
    statusBanner.classList.add("hidden");
    statusBanner.textContent = "";
  }

  function renderTrace(trace) {
    if (!trace || trace.length === 0) {
      traceOutput.textContent = "No trace entries recorded.";
      return;
    }
    traceOutput.textContent = trace
      .map((entry) => `[${entry.timestamp}] ${entry.direction.padEnd(4, " ")} ${entry.message}`)
      .join("\n");
  }

  async function sendHeartbeat() {
    if (!sessionToken) return;
    try {
      await fetch("/api/heartbeat", {
        method: "POST",
        headers: { "X-Session-Token": sessionToken },
      });
    } catch {
      // Ignore transient errors while server shuts down
    }
  }

  async function refreshPorts() {
    refreshPortsBtn.disabled = true;
    try {
      const res = await fetch("/api/ports");
      const data = await res.json();
      const ports = data.ports || [];

      while (portSelect.options.length > 0) {
        portSelect.remove(0);
      }

      const autoOpt = document.createElement("option");
      autoOpt.value = "";
      autoOpt.textContent = "Auto-detect OBDLink EX";
      portSelect.appendChild(autoOpt);

      let obdMatch = "";
      for (const p of ports) {
        const opt = document.createElement("option");
        opt.value = p.name;
        let label = p.name;
        if (p.friendlyName && p.friendlyName !== p.name) {
          label += ` — ${p.friendlyName}`;
        }
        if (p.isObdLinkHint) {
          label += " [OBDLink/FTDI]";
          if (!obdMatch) obdMatch = p.name;
        }
        opt.textContent = label;
        portSelect.appendChild(opt);
      }

      if (ports.length === 0) {
        portHint.textContent = "No COM/serial ports found right now. Plug in OBDLink EX via USB and click Refresh.";
      } else if (obdMatch) {
        portSelect.value = obdMatch;
        portHint.textContent = `Detected likely OBDLink EX / FTDI adapter on ${obdMatch}.`;
      } else {
        portHint.textContent = `Found ${ports.length} serial port(s). Leave on Auto-detect or pick a port.`;
      }
    } catch (err) {
      portHint.textContent = "Failed to scan serial ports: " + err.message;
    } finally {
      refreshPortsBtn.disabled = false;
    }
  }

  function renderReport(report) {
    lastReport = report;
    resultsSection.classList.remove("hidden");

    const cp = report.firmware.carPlay;
    const cpCard = document.getElementById("carplayCard");
    cpCard.className = "card carplay-card";
    if (cp.status === "ready_c1a" || cp.status === "ready_c13") {
      cpCard.classList.add("status-ready");
    } else if (cp.status === "too_old") {
      cpCard.classList.add("status-warn");
    } else if (cp.status === "not_supported") {
      cpCard.classList.add("status-bad");
    } else {
      cpCard.classList.add("status-info");
    }

    document.getElementById("carplayBadge").textContent = cp.badge;
    document.getElementById("carplayHeadline").textContent = cp.headline;
    document.getElementById("carplayDetails").textContent = cp.details;
    document.getElementById("carplayNextStep").textContent = "Next step: " + cp.nextStep;

    document.getElementById("huVariant").textContent = report.firmware.headUnitVariant;
    document.getElementById("huNotes").textContent = report.firmware.headUnitNotes || "ECU " + report.ecuAddress;
    document.getElementById("fwLevel").textContent = report.firmware.firmwareLevel;
    document.getElementById("iLevelHint").textContent = report.firmware.iLevelHint
      ? "I-Level era: " + report.firmware.iLevelHint
      : "No I-Level mapping for this SWFL";

    const isKwp = report.protocol === "kwp2000" && report.eSeries;
    const svkCard = document.getElementById("svkCard");
    const eSeriesCard = document.getElementById("eSeriesCard");

    document.getElementById("progDate").textContent = isKwp
      ? report.eSeries.programmingDate || "Unavailable"
      : report.svk.programmingDate || "Unavailable";
    document.getElementById("svkMeta").textContent = isKwp
      ? `KWP2000 • CI ${report.eSeries.primaryCodingIndex || "?"} • ${report.eSeries.modules.length} module(s)`
      : `UDS SVK v${report.svk.svkVersion} • progDepChecked=${report.svk.progDepChecked} • ${report.svk.declaredCount} entries`;

    const stiPart = report.adapter.sti ? `${report.adapter.sti}` : `${report.adapter.ati} (non-STN)`;
    document.getElementById("adapterInfo").textContent = `${stiPart} (${report.connection})`;
    document.getElementById("framingInfo").textContent = report.adapter.framing;

    const didList = document.getElementById("didList");
    while (didList.firstChild) {
      didList.removeChild(didList.firstChild);
    }
    const didPairs = [
      ["VIN (F190)", report.dids.vin],
      ["Part No (F187)", report.dids.sparePartNumber],
      ["Serial (F18C)", report.dids.ecuSerial],
      ["Mfg Date (F18B)", report.dids.manufacturingDate],
      ["Supplier (F18A)", report.dids.systemSupplier],
      ["SVK Supplier (F102)", report.dids.svkSupplierSummary || report.dids.svkSupplierHex],
    ];
    for (const [label, val] of didPairs) {
      const box = document.createElement("div");
      box.className = "did-item";
      const dt = document.createElement("dt");
      dt.textContent = label;
      const dd = document.createElement("dd");
      dd.textContent = val || "—";
      box.appendChild(dt);
      box.appendChild(dd);
      didList.appendChild(box);
    }

    if (isKwp) {
      svkCard.classList.add("hidden");
      eSeriesCard.classList.remove("hidden");
      document.getElementById("eSeriesPill").textContent =
        `CI ${report.eSeries.primaryCodingIndex || "?"}` +
        (report.eSeries.primaryZbNumber ? ` • ZB ${report.eSeries.primaryZbNumber}` : "");

      const eBody = document.getElementById("eSeriesTableBody");
      while (eBody.firstChild) {
        eBody.removeChild(eBody.firstChild);
      }
      for (const mod of report.eSeries.modules) {
        const tr = document.createElement("tr");
        const id = mod.ident || {};
        const aif = mod.aif || {};
        const versions = [id.mcvVersion, id.fsvVersion, id.osvVersion].filter(Boolean).join(" / ") || "—";
        const note = mod.zbMapped
          ? `${mod.zbLabel}${mod.zbNotes ? " — " + mod.zbNotes : ""}`
          : "Raw IDENT/AIF";

        const cells = [
          [mod.ecuAddress, "mono"],
          [mod.role, ""],
          [id.codingIndexHex || "—", "mono"],
          [aif.zbNumber || "—", "mono"],
          [id.bmwPartNumber || "—", "mono"],
          [aif.programmingDate || id.manufacturingDate || "—", "mono"],
          [versions, "mono"],
          [note, mod.zbMapped ? "tag-mapped" : "tag-unmapped"],
        ];
        for (const [text, cls] of cells) {
          const td = document.createElement("td");
          if (cls) td.className = cls;
          td.textContent = text;
          tr.appendChild(td);
        }
        eBody.appendChild(tr);
      }
    } else {
      eSeriesCard.classList.add("hidden");
      svkCard.classList.remove("hidden");
      const unmappedPill = document.getElementById("unmappedPill");
      unmappedPill.textContent =
        report.firmware.unmappedCount === 0
          ? "All SGBM entries mapped"
          : `${report.firmware.unmappedCount} unmapped SGBM entries (raw IDs shown)`;

      const tbody = document.getElementById("svkTableBody");
      while (tbody.firstChild) {
        tbody.removeChild(tbody.firstChild);
      }

      for (const entry of report.firmware.entries) {
        const tr = document.createElement("tr");

        const tdClass = document.createElement("td");
        tdClass.className = "mono";
        tdClass.textContent = entry.class;

        const tdId = document.createElement("td");
        tdId.className = "mono";
        tdId.textContent = entry.id;

        const tdVer = document.createElement("td");
        tdVer.className = "mono";
        tdVer.textContent = entry.version;

        const tdFull = document.createElement("td");
        tdFull.className = "mono";
        tdFull.textContent = entry.formattedId;

        const tdMatch = document.createElement("td");
        if (entry.mapped) {
          tdMatch.className = "tag-mapped";
          tdMatch.textContent = entry.notes ? `${entry.label} — ${entry.notes}` : entry.label;
        } else {
          tdMatch.className = "tag-unmapped";
          tdMatch.textContent = `[Unmapped] ${entry.role}`;
        }

        tr.appendChild(tdClass);
        tr.appendChild(tdId);
        tr.appendChild(tdVer);
        tr.appendChild(tdFull);
        tr.appendChild(tdMatch);
        tbody.appendChild(tr);
      }
    }

    renderTrace(report.trace || []);
  }

  scanForm.addEventListener("submit", async (e) => {
    e.preventDefault();
    const ecuClean = (ecuInput.value.trim() || "63").replace(/^0x/i, "").toUpperCase();
    clearStatus();
    scanBtn.disabled = true;
    scanBtn.textContent = `Reading ECU 0x${ecuClean}...`;

    try {
      const payload = {
        mode: scanMode,
        protocol: protocolSelect.value,
        simProfile: simProfileSelect.value,
        port: portSelect.value,
        baud: Number(baudSelect.value) || 0,
        ecuHex: ecuClean,
        rawIsoTp: framingSelect.value === "raw",
      };

      const res = await fetch("/api/scan", {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          "X-Session-Token": sessionToken,
        },
        body: JSON.stringify(payload),
      });

      const data = await res.json();
      if (!res.ok) {
        resultsSection.classList.add("hidden");
        renderTrace(data.trace || []);
        traceDetails.open = true;
        showStatus("error", data.error || "Scan failed");
        return;
      }

      traceDetails.open = false;
      renderReport(data);
    } catch (err) {
      showStatus("error", "Request failed: " + err.message);
    } finally {
      scanBtn.disabled = false;
      scanBtn.textContent = "Check CIC Firmware";
    }
  });

  downloadJsonBtn.addEventListener("click", () => {
    if (!lastReport) return;
    const rawTag = lastReport.dids.vin || lastReport.connection;
    const tag = String(rawTag).replace(/[^a-zA-Z0-9_-]/g, "_");
    const blob = new Blob([JSON.stringify(lastReport, null, 2)], { type: "application/json" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `cic-report-${tag}.json`;
    document.body.appendChild(a);
    a.click();
    a.remove();
    URL.revokeObjectURL(url);
  });

  copySummaryBtn.addEventListener("click", async () => {
    if (!lastReport) return;
    const isKwp = lastReport.protocol === "kwp2000" && lastReport.eSeries;
    const detailLines = isKwp
      ? lastReport.eSeries.modules.map((m) => {
          const ci = m.ident ? m.ident.codingIndexHex : "?";
          const zb = m.aif && m.aif.zbNumber ? m.aif.zbNumber : "—";
          return `${m.ecuAddress} (${m.role})  CI=${ci}  ZB=${zb}  ${m.zbMapped ? m.zbLabel : "Raw IDENT/AIF"}`;
        })
      : lastReport.firmware.entries.map((e) => `${e.formattedId}  ${e.mapped ? e.label : "[Unmapped] " + e.role}`);
    const lines = [
      `BMW CIC Report (${lastReport.connection}, ${lastReport.protocol.toUpperCase()})`,
      `Head Unit: ${lastReport.firmware.headUnitVariant}`,
      `Firmware Level: ${lastReport.firmware.firmwareLevel}`,
      `CarPlay Readiness: ${lastReport.firmware.carPlay.badge} — ${lastReport.firmware.carPlay.headline}`,
      `Programming Date: ${(isKwp ? lastReport.eSeries.programmingDate : lastReport.svk.programmingDate) || "Unavailable"}`,
      `VIN: ${lastReport.dids.vin || "Unavailable"}`,
      "",
      ...detailLines,
    ];
    try {
      await navigator.clipboard.writeText(lines.join("\n"));
      showStatus("info", "Summary copied to clipboard.");
    } catch {
      showStatus("info", "Clipboard blocked by browser; use Download JSON Report instead.");
    }
  });

  quitBtn.addEventListener("click", async () => {
    if (heartbeatTimer) {
      clearInterval(heartbeatTimer);
      heartbeatTimer = null;
    }
    try {
      await fetch("/api/shutdown", {
        method: "POST",
        headers: { "X-Session-Token": sessionToken },
      });
      showStatus("info", "Application stopped. You can close this browser tab.");
      scanBtn.disabled = true;
      quitBtn.disabled = true;
    } catch {
      showStatus("info", "Application stopped.");
    }
  });

  modeLiveBtn.addEventListener("click", () => setMode("live"));
  modeSimBtn.addEventListener("click", () => setMode("sim"));
  refreshPortsBtn.addEventListener("click", refreshPorts);

  refreshPorts();
  sendHeartbeat();
  heartbeatTimer = setInterval(sendHeartbeat, 10000);
})();
