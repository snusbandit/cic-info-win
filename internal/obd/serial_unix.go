//go:build !windows

package obd

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

type unixSerial struct {
	file     *os.File
	portName string
	baudRate uint32
	pending  []byte
}

func ValidatePortName(port string) error {
	clean := strings.TrimSpace(port)
	if clean == "" {
		return fmt.Errorf("serial port cannot be empty")
	}
	if strings.HasPrefix(clean, "-") || strings.Contains(clean, "..") {
		return fmt.Errorf("invalid serial port %q", port)
	}
	for _, r := range clean {
		if r <= 0x20 || r == 0x7F {
			return fmt.Errorf("invalid control or whitespace character in serial port %q", port)
		}
	}
	if !strings.HasPrefix(clean, "/dev/cu.") &&
		!strings.HasPrefix(clean, "/dev/ttyUSB") &&
		!strings.HasPrefix(clean, "/dev/ttyACM") {
		return fmt.Errorf("unsupported serial port %q (expected /dev/cu.*, /dev/ttyUSB*, or /dev/ttyACM*)", port)
	}
	return nil
}

func OpenSerial(portName string, baud uint32) (ByteTransport, error) {
	if err := ValidatePortName(portName); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(portName, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", portName, err)
	}

	// Best-effort stty setup on macOS/Linux for local testing
	flag := "-F"
	if runtime.GOOS == "darwin" {
		flag = "-f"
	}
	cmd := exec.Command("stty", flag, portName, fmt.Sprintf("%d", baud), "cs8", "-cstopb", "-parenb", "raw", "-echo", "min", "0", "time", "1")
	if out, err := cmd.CombinedOutput(); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("stty %s @ %d: %v (%s)", portName, baud, err, strings.TrimSpace(string(out)))
	}

	return &unixSerial{
		file:     f,
		portName: portName,
		baudRate: baud,
	}, nil
}

func (u *unixSerial) WriteAll(data []byte) error {
	_, err := u.file.Write(data)
	return err
}

func (u *unixSerial) ReadUntilPrompt(timeout time.Duration) (string, error) {
	deadline := time.Now().Add(timeout)
	var out bytes.Buffer

	if len(u.pending) > 0 {
		if idx := bytes.IndexByte(u.pending, '>'); idx >= 0 {
			for _, b := range u.pending[:idx] {
				if b != 0 {
					out.WriteByte(b)
				}
			}
			u.pending = append([]byte(nil), u.pending[idx+1:]...)
			return out.String(), nil
		}
		for _, b := range u.pending {
			if b != 0 {
				out.WriteByte(b)
			}
		}
		u.pending = nil
	}

	buf := make([]byte, 256)
	for {
		n, err := u.file.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			for i, b := range chunk {
				if b == 0 {
					continue
				}
				if b == '>' {
					if i+1 < len(chunk) {
						u.pending = append(u.pending[:0], chunk[i+1:]...)
					}
					return out.String(), nil
				}
				out.WriteByte(b)
			}
		}
		if err != nil {
			return "", err
		}
		if time.Now().After(deadline) {
			return "", ErrTimeout("serial read on "+u.portName, strings.TrimSpace(out.String()))
		}
		if n == 0 {
			time.Sleep(10 * time.Millisecond)
		}
	}
}

func (u *unixSerial) ClearBuffers() error {
	u.pending = nil
	return nil
}

func (u *unixSerial) Description() string {
	return fmt.Sprintf("%s @ %d baud", u.portName, u.baudRate)
}

func (u *unixSerial) Close() error {
	return u.file.Close()
}

func ListCandidatePorts() ([]PortInfo, error) {
	var candidates []PortInfo
	entries, err := os.ReadDir("/dev")
	if err != nil {
		if os.IsPermission(err) {
			return candidates, nil
		}
		return nil, err
	}

	for _, entry := range entries {
		name := entry.Name()
		if runtime.GOOS == "darwin" {
			if !strings.HasPrefix(name, "cu.") {
				continue
			}
			if strings.Contains(name, "Bluetooth-Incoming-Port") || strings.Contains(name, "debug-console") {
				continue
			}
		} else {
			if !strings.HasPrefix(name, "ttyUSB") && !strings.HasPrefix(name, "ttyACM") {
				continue
			}
		}

		full := filepath.Join("/dev", name)
		prio := 3
		isObd := false
		lower := strings.ToLower(name)
		if strings.Contains(lower, "obd") || strings.Contains(lower, "stn") {
			prio = 0
			isObd = true
		} else if strings.Contains(lower, "usbserial") || strings.Contains(lower, "usbmodem") || strings.HasPrefix(name, "ttyUSB") {
			prio = 1
		}

		candidates = append(candidates, PortInfo{
			Name:          full,
			FriendlyName:  name,
			IsOBDLinkHint: isObd,
			Priority:      prio,
		})
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Priority != candidates[j].Priority {
			return candidates[i].Priority < candidates[j].Priority
		}
		return candidates[i].Name < candidates[j].Name
	})

	return candidates, nil
}
