# CIC-Info Windows (`CIC-Info-Windows-x64.exe`)

Standalone, zero-dependency, **strictly read-only** Windows 64-bit utility to check **F-series (`HU_CIC` BN2020 UDS)** and **03/2007+ D-CAN E-series (`CICR` BN2000 KWP2000)** BMW CIC firmware levels and **CarPlay (`cic_cpl`) readiness** using an **OBDLink EX** USB cable.

## Compatibility
- **F-series (`F01`/`F07`/`F10`/`F25`/early `F30`):** Supported via UDS `22 F1 01` (SVK) + `F1xx` DIDs.
- **03/2007+ E-series with D-CAN (`E60`/`E61`/`E63`/`E64`/`E70`/`E71`/`E8x`/`E9x`):** Supported via automatic KWP2000 fallback (`1A 80` IDENT + `1A 86`/`1A 81` AIF) across **`0x63` (`CI63F1`)**, **`0x62` (`CI62F1`)**, and **`0xA0` (`CIA0F1`)**.
- **Pre-03/2007 E-series (K-Line on Pin 7):** Not supported with OBDLink EX (requires a K+DCAN cable).

## Safety Guarantee
- Only read-only services `0x22` (UDS `ReadDataByIdentifier`), `0x1A` (KWP2000 `ReadEcuIdentification`), and `0x3E` (`TesterPresent`) are permitted. All write, coding, security, reset, routine, and flashing service IDs are rejected before touching the wire.
- Local web server binds only to loopback (`127.0.0.1`), validates `Host` / `Origin` / `Sec-Fetch-Site`, and requires a per-session CSRF token injected into the HTML page.

## Windows Quick Start
1. Download the latest `CIC-Info-Windows-x64.exe` from [GitHub Releases](https://github.com/snusbandit/cic-info-win/releases/latest).
2. Plug your **OBDLink EX** into the car's OBD-II port and your laptop's USB port (Windows Update normally installs the FTDI VCP driver automatically; if no COM port appears in Device Manager under *Ports (COM & LPT)*, install the official FTDI VCP driver).
3. Turn the **ignition ON (Terminal 15)** and verify the **iDrive/CIC screen is awake**.
4. Double-click `CIC-Info-Windows-x64.exe` — it opens the offline dashboard automatically in your browser, prioritizes FTDI/OBDLink EX COM ports, auto-detects F-series UDS or E-series KWP2000, and displays your firmware level + `cic_cpl` CarPlay readiness.
5. Click **Quit App** when finished (or simply close the browser tab — the app automatically exits after 90 seconds of inactivity).

## Troubleshooting in the Car
- **`NO DATA` from ECU `0x63`:** Make sure ignition is ON (not just accessory radio) and the iDrive display is awake.
- **Multi-frame response fails:** Switch **ISO-TP Framing** from `STN Hardware ISO-TP` to `Software Raw ISO-TP (Fallback)` and expand **Wire Trace Log** to inspect the raw CAN frames.
- **No car nearby?** Switch the dashboard to **Offline Simulator** to test F-series (`F10 CIC Late/Mid/Early`, `F30 CHAMP2`), E-series (`E90 CIC C1A/C13`, `E60 CIC C08`), and `Asleep`.

## CLI Flags (Optional)
- `--addr 127.0.0.1:0` — HTTP listen address (default: ephemeral loopback port)
- `--no-browser` — do not auto-open the browser
- `--db path/to/custom.json` — merge a custom firmware DB JSON override (schema version 1; CLI-only)
- `--idle-timeout 90s` — auto-exit after browser tab stops heartbeating (`0` disables)

## Rebuilding on macOS / Linux / Windows
```bash
./build-windows.sh
```
