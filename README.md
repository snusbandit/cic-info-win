# CIC-Info Windows (`CIC-Info-Windows-x64.exe`)

Standalone, zero-dependency, strictly read-only Windows 64-bit utility to check an **F-series BMW `HU_CIC` (`0x63`)** firmware level and **CarPlay (`cic_cpl`) readiness** using an **OBDLink EX** USB cable.

## Windows Quick Start
1. Copy `dist/CIC-Info-Windows-x64.exe` to your Windows laptop.
2. Plug your **OBDLink EX** into the car's OBD-II port and your laptop's USB port (Windows Update normally installs the FTDI VCP driver automatically; if no COM port appears in Device Manager under *Ports (COM & LPT)*, install the official FTDI VCP driver).
3. Turn the **ignition ON (Terminal 15)** and verify the **iDrive/CIC screen is awake**.
4. Double-click `CIC-Info-Windows-x64.exe` — it opens the dashboard automatically in your browser, prioritizes FTDI/OBDLink EX COM ports, reads UDS `22 F1 01` (SVK) and `F1xx` DIDs, and shows your firmware level + `cic_cpl` CarPlay readiness.
5. Click **Quit App** when finished to exit cleanly.

## Troubleshooting in the Car
- **`NO DATA` from ECU `0x63`:** Make sure ignition is ON (not just accessory radio) and the iDrive display is awake.
- **Multi-frame SVK fails:** Switch **ISO-TP Framing** from `STN Hardware ISO-TP` to `Software Raw ISO-TP (Fallback)` and expand **Wire Trace Log** to inspect the raw CAN frames.
- **No car nearby?** Switch the dashboard to **Offline Simulator** to test all profiles (`F10 CIC Late C1A`, `Mid C13`, `Early Pre-C13`, `F30 CHAMP2`, `Asleep`).

## Rebuilding on macOS / Linux / Windows
```bash
./build-windows.sh
```
