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
}

func OpenSerial(portName string, baud uint32) (ByteTransport, error) {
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
	buf := make([]byte, 256)

	for {
		n, err := u.file.Read(buf)
		if n > 0 {
			for _, b := range buf[:n] {
				if b == 0 {
					continue
				}
				if b == '>' {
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
