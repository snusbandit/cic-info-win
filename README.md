# CIC-Info Windows (`CIC-Info-Windows-x64.exe`)

Standalone, zero-dependency, **strictly read-only** Windows 64-bit utility to check an **F-series BMW `HU_CIC` (`0x63`)** firmware level and **CarPlay (`cic_cpl`) readiness** using an **OBDLink EX** USB cable.

## Safety Guarantee
- Only UDS services `0x22` (`ReadDataByIdentifier`) and `0x3E` (`TesterPresent`) are permitted. All write, security, reset, routine, and flashing service IDs are rejected before touching the wire.
- Local web server binds only to loopback (`127.0.0.1`), validates `Host` / `Origin` / `Sec-Fetch-Site`, and requires a per-session CSRF token injected into the HTML page.

## Windows Quick Start
1. Download the latest `CIC-Info-Windows-x64.exe` from [GitHub Releases](https://github.com/snusbandit/cic-info-win/releases/latest).
2. Plug your **OBDLink EX** into the car's OBD-II port and your laptop's USB port (Windows Update normally installs the FTDI VCP driver automatically; if no COM port appears in Device Manager under *Ports (COM & LPT)*, install the official FTDI VCP driver).
3. Turn the **ignition ON (Terminal 15)** and verify the **iDrive/CIC screen is awake**.
4. Double-click `CIC-Info-Windows-x64.exe` — it opens the offline dashboard automatically in your browser, prioritizes FTDI/OBDLink EX COM ports, reads UDS `22 F1 01` (SVK) and `F1xx` DIDs, and shows your firmware level + `cic_cpl` CarPlay readiness.
5. Click **Quit App** when finished (or simply close the browser tab — the app automatically exits after 90 seconds of inactivity).

## Troubleshooting in the Car
- **`NO DATA` from ECU `0x63`:** Make sure ignition is ON (not just accessory radio) and the iDrive display is awake.
- **Multi-frame SVK fails:** Switch **ISO-TP Framing** from `STN Hardware ISO-TP` to `Software Raw ISO-TP (Fallback)` and expand **Wire Trace Log** to inspect the raw CAN frames.
- **No car nearby?** Switch the dashboard to **Offline Simulator** to test all profiles (`F10 CIC Late C1A`, `Mid C13`, `Early Pre-C13`, `F30 CHAMP2`, `Asleep`).

## CLI Flags (Optional)
- `--addr 127.0.0.1:0` — HTTP listen address (default: ephemeral loopback port)
- `--no-browser` — do not auto-open the browser
- `--db path/to/custom.json` — merge a custom firmware DB JSON override (schema version 1; CLI-only)
- `--idle-timeout 90s` — auto-exit after browser tab stops heartbeating (`0` disables)

## Rebuilding on macOS / Linux / Windows
```bash
./build-windows.sh
```
