//go:build windows

package obd

import (
	"bytes"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	kernel32               = syscall.NewLazyDLL("kernel32.dll")
	procSetupComm          = kernel32.NewProc("SetupComm")
	procPurgeComm          = kernel32.NewProc("PurgeComm")
	procGetCommState       = kernel32.NewProc("GetCommState")
	procSetCommState       = kernel32.NewProc("SetCommState")
	procSetCommTimeouts    = kernel32.NewProc("SetCommTimeouts")
	procFlushFileBuffers   = kernel32.NewProc("FlushFileBuffers")
	advapi32               = syscall.NewLazyDLL("advapi32.dll")
	procRegEnumValueW      = advapi32.NewProc("RegEnumValueW")
	procRegEnumKeyExW      = advapi32.NewProc("RegEnumKeyExW")
)

const (
	purgeTxAbort        = 0x0001
	purgeRxAbort        = 0x0002
	purgeTxClear        = 0x0004
	purgeRxClear        = 0x0008
	winErrorNoMoreItems = 259
)

type winDCB struct {
	DCBlength  uint32
	BaudRate   uint32
	Flags      uint32
	wReserved  uint16
	XonLim     uint16
	XoffLim    uint16
	ByteSize   byte
	Parity     byte
	StopBits   byte
	XonChar    byte
	XoffChar   byte
	ErrorChar  byte
	EofChar    byte
	EvtChar    byte
	wReserved1 uint16
}

type winCommTimeouts struct {
	ReadIntervalTimeout         uint32
	ReadTotalTimeoutMultiplier  uint32
	ReadTotalTimeoutConstant    uint32
	WriteTotalTimeoutMultiplier uint32
	WriteTotalTimeoutConstant   uint32
}

type windowsSerial struct {
	handle   syscall.Handle
	portName string
	baudRate uint32
	pending  []byte
}

func ValidatePortName(port string) error {
	clean := strings.TrimSpace(port)
	clean = strings.TrimPrefix(clean, `\\.\`)
	if len(clean) < 4 || len(clean) > 6 {
		return fmt.Errorf("invalid Windows COM port %q (expected COM1..COM999)", port)
	}
	if !strings.EqualFold(clean[:3], "COM") {
		return fmt.Errorf("invalid Windows COM port %q (expected COM1..COM999)", port)
	}
	digits := clean[3:]
	if digits[0] < '1' || digits[0] > '9' {
		return fmt.Errorf("invalid Windows COM port %q (expected COM1..COM999)", port)
	}
	for i := 0; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return fmt.Errorf("invalid Windows COM port %q (expected COM1..COM999)", port)
		}
	}
	return nil
}

func OpenSerial(portName string, baud uint32) (ByteTransport, error) {
	if unsafe.Sizeof(winDCB{}) != 28 {
		return nil, fmt.Errorf("internal error: winDCB size %d != 28", unsafe.Sizeof(winDCB{}))
	}

	if err := ValidatePortName(portName); err != nil {
		return nil, err
	}

	cleanPort := strings.ToUpper(strings.TrimPrefix(strings.TrimSpace(portName), `\\.\`))
	devicePath := `\\.\` + cleanPort

	p, err := syscall.UTF16PtrFromString(devicePath)
	if err != nil {
		return nil, err
	}

	h, err := syscall.CreateFile(
		p,
		syscall.GENERIC_READ|syscall.GENERIC_WRITE,
		0,
		nil,
		syscall.OPEN_EXISTING,
		syscall.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		return nil, fmt.Errorf("CreateFile(%s): %w", devicePath, err)
	}

	cleanup := func(e error) (ByteTransport, error) {
		_ = syscall.CloseHandle(h)
		return nil, e
	}

	r1, _, callErr := procSetupComm.Call(uintptr(h), 4096, 4096)
	if r1 == 0 {
		return cleanup(fmt.Errorf("SetupComm: %w", callErr))
	}

	var dcb winDCB
	dcb.DCBlength = uint32(unsafe.Sizeof(dcb))
	r1, _, callErr = procGetCommState.Call(uintptr(h), uintptr(unsafe.Pointer(&dcb)))
	if r1 == 0 {
		return cleanup(fmt.Errorf("GetCommState: %w", callErr))
	}

	dcb.BaudRate = baud
	dcb.ByteSize = 8
	dcb.Parity = 0   // NOPARITY
	dcb.StopBits = 0 // ONESTOPBIT
	// fBinary=1 (bit 0), fDtrControl=DTR_CONTROL_ENABLE (1 << 4), fRtsControl=RTS_CONTROL_ENABLE (1 << 12)
	dcb.Flags = 0x00000001 | (1 << 4) | (1 << 12)

	r1, _, callErr = procSetCommState.Call(uintptr(h), uintptr(unsafe.Pointer(&dcb)))
	if r1 == 0 {
		return cleanup(fmt.Errorf("SetCommState(%d): %w", baud, callErr))
	}

	timeouts := winCommTimeouts{
		ReadIntervalTimeout:         20,
		ReadTotalTimeoutMultiplier:  0,
		ReadTotalTimeoutConstant:    50,
		WriteTotalTimeoutMultiplier: 0,
		WriteTotalTimeoutConstant:   1000,
	}
	r1, _, callErr = procSetCommTimeouts.Call(uintptr(h), uintptr(unsafe.Pointer(&timeouts)))
	if r1 == 0 {
		return cleanup(fmt.Errorf("SetCommTimeouts: %w", callErr))
	}

	_, _, _ = procPurgeComm.Call(uintptr(h), purgeTxAbort|purgeRxAbort|purgeTxClear|purgeRxClear)

	return &windowsSerial{
		handle:   h,
		portName: cleanPort,
		baudRate: baud,
	}, nil
}

func (w *windowsSerial) WriteAll(data []byte) error {
	writtenTotal := 0
	for writtenTotal < len(data) {
		var n uint32
		if err := syscall.WriteFile(w.handle, data[writtenTotal:], &n, nil); err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("serial write returned 0 bytes on %s", w.portName)
		}
		writtenTotal += int(n)
	}
	_, _, _ = procFlushFileBuffers.Call(uintptr(w.handle))
	return nil
}

func (w *windowsSerial) ReadUntilPrompt(timeout time.Duration) (string, error) {
	deadline := time.Now().Add(timeout)
	var out bytes.Buffer

	if len(w.pending) > 0 {
		if idx := bytes.IndexByte(w.pending, '>'); idx >= 0 {
			for _, b := range w.pending[:idx] {
				if b != 0 {
					out.WriteByte(b)
				}
			}
			w.pending = append([]byte(nil), w.pending[idx+1:]...)
			return out.String(), nil
		}
		for _, b := range w.pending {
			if b != 0 {
				out.WriteByte(b)
			}
		}
		w.pending = nil
	}

	buf := make([]byte, 256)
	for {
		var n uint32
		err := syscall.ReadFile(w.handle, buf, &n, nil)
		if err != nil {
			return "", fmt.Errorf("ReadFile(%s): %w", w.portName, err)
		}
		if n > 0 {
			chunk := buf[:n]
			for i, b := range chunk {
				if b == 0 {
					continue
				}
				if b == '>' {
					if i+1 < len(chunk) {
						w.pending = append(w.pending[:0], chunk[i+1:]...)
					}
					return out.String(), nil
				}
				out.WriteByte(b)
			}
		}
		if time.Now().After(deadline) {
			return "", ErrTimeout("serial read on "+w.portName, strings.TrimSpace(out.String()))
		}
	}
}

func (w *windowsSerial) ClearBuffers() error {
	w.pending = nil
	r1, _, callErr := procPurgeComm.Call(uintptr(w.handle), purgeTxAbort|purgeRxAbort|purgeTxClear|purgeRxClear)
	if r1 == 0 {
		return fmt.Errorf("PurgeComm: %w", callErr)
	}
	return nil
}

func (w *windowsSerial) Description() string {
	return fmt.Sprintf("%s @ %d baud", w.portName, w.baudRate)
}

func (w *windowsSerial) Close() error {
	if w.handle != 0 && w.handle != syscall.InvalidHandle {
		err := syscall.CloseHandle(w.handle)
		w.handle = syscall.InvalidHandle
		return err
	}
	return nil
}

func ListCandidatePorts() ([]PortInfo, error) {
	comPorts, err := readSerialCommRegistry()
	if err != nil {
		return nil, err
	}

	ftdiHints := readFtdiHints()
	candidates := make([]PortInfo, 0, len(comPorts))
	for _, port := range comPorts {
		upper := strings.ToUpper(port)
		hint, ok := ftdiHints[upper]
		prio := 2
		friendly := port
		isObd := false
		if ok {
			friendly = hint.friendly
			isObd = hint.isObdLink
			if hint.isObdLink {
				prio = 0
			} else if hint.isFtdi {
				prio = 1
			}
		}
		candidates = append(candidates, PortInfo{
			Name:          upper,
			FriendlyName:  friendly,
			IsOBDLinkHint: isObd,
			Priority:      prio,
		})
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Priority != candidates[j].Priority {
			return candidates[i].Priority < candidates[j].Priority
		}
		ni := comNumber(candidates[i].Name)
		nj := comNumber(candidates[j].Name)
		if ni != nj {
			return ni < nj
		}
		return candidates[i].Name < candidates[j].Name
	})

	return candidates, nil
}

func comNumber(name string) int {
	upper := strings.ToUpper(strings.TrimSpace(name))
	if !strings.HasPrefix(upper, "COM") {
		return 99999
	}
	n, err := strconv.Atoi(strings.TrimPrefix(upper, "COM"))
	if err != nil {
		return 99999
	}
	return n
}

func readSerialCommRegistry() ([]string, error) {
	subkey, err := syscall.UTF16PtrFromString(`HARDWARE\DEVICEMAP\SERIALCOMM`)
	if err != nil {
		return nil, err
	}
	var hKey syscall.Handle
	if err := syscall.RegOpenKeyEx(syscall.HKEY_LOCAL_MACHINE, subkey, 0, syscall.KEY_READ, &hKey); err != nil {
		return nil, fmt.Errorf("RegOpenKeyEx(SERIALCOMM): %w", err)
	}
	defer syscall.RegCloseKey(hKey)

	var ports []string
	nameBuf := make([]uint16, 256)
	dataBuf := make([]byte, 512)

	for idx := uint32(0); ; idx++ {
		nameLen := uint32(len(nameBuf))
		dataLen := uint32(len(dataBuf))
		var valType uint32
		ret, _, _ := procRegEnumValueW.Call(
			uintptr(hKey),
			uintptr(idx),
			uintptr(unsafe.Pointer(&nameBuf[0])),
			uintptr(unsafe.Pointer(&nameLen)),
			0,
			uintptr(unsafe.Pointer(&valType)),
			uintptr(unsafe.Pointer(&dataBuf[0])),
			uintptr(unsafe.Pointer(&dataLen)),
		)
		if ret == winErrorNoMoreItems {
			break
		}
		if ret != 0 {
			continue
		}
		if valType == syscall.REG_SZ && dataLen >= 2 {
			u16 := unsafe.Slice((*uint16)(unsafe.Pointer(&dataBuf[0])), int(dataLen/2))
			val := strings.TrimSpace(syscall.UTF16ToString(u16))
			if strings.HasPrefix(strings.ToUpper(val), "COM") {
				ports = append(ports, val)
			}
		}
	}
	return ports, nil
}

type ftdiHint struct {
	friendly  string
	isFtdi    bool
	isObdLink bool
}

func readFtdiHints() map[string]ftdiHint {
	hints := make(map[string]ftdiHint)
	basePath := `SYSTEM\CurrentControlSet\Enum\FTDIBUS`
	subkey, err := syscall.UTF16PtrFromString(basePath)
	if err != nil {
		return hints
	}
	var hFtdi syscall.Handle
	if err := syscall.RegOpenKeyEx(syscall.HKEY_LOCAL_MACHINE, subkey, 0, syscall.KEY_READ, &hFtdi); err != nil {
		return hints
	}
	defer syscall.RegCloseKey(hFtdi)

	devSubkeys := enumRegSubkeys(hFtdi)
	for _, devKey := range devSubkeys {
		upperDev := strings.ToUpper(devKey)
		isVid0403 := strings.Contains(upperDev, "VID_0403")
		// OBDLink EX uses FT230X (PID_6015) or custom FTDI descriptor
		isPid6015 := strings.Contains(upperDev, "PID_6015")

		devFullPath := basePath + `\` + devKey
		hDev, err := openRegRead(devFullPath)
		if err != nil {
			continue
		}
		instKeys := enumRegSubkeys(hDev)
		_ = syscall.RegCloseKey(hDev)

		for _, inst := range instKeys {
			instPath := devFullPath + `\` + inst
			friendly, _ := queryRegString(instPath, "FriendlyName")
			mfg, _ := queryRegString(instPath, "Mfg")
			desc, _ := queryRegString(instPath, "DeviceDesc")
			portName, err := queryRegString(instPath+`\Device Parameters`, "PortName")
			if err != nil || portName == "" {
				continue
			}

			combined := strings.ToLower(friendly + " " + mfg + " " + desc)
			isObd := strings.Contains(combined, "obdlink") ||
				strings.Contains(combined, "scantool") ||
				strings.Contains(combined, "stn") ||
				(isVid0403 && isPid6015)

			label := friendly
			if label == "" {
				label = desc
			}
			if label == "" {
				label = portName + " (FTDI USB Serial)"
			}
			key := strings.ToUpper(strings.TrimSpace(portName))
			if prev, exists := hints[key]; exists && prev.isObdLink && !isObd {
				continue
			}
			hints[key] = ftdiHint{
				friendly:  label,
				isFtdi:    isVid0403,
				isObdLink: isObd,
			}
		}
	}
	return hints
}

func openRegRead(path string) (syscall.Handle, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var h syscall.Handle
	if err := syscall.RegOpenKeyEx(syscall.HKEY_LOCAL_MACHINE, p, 0, syscall.KEY_READ, &h); err != nil {
		return 0, err
	}
	return h, nil
}

func enumRegSubkeys(hKey syscall.Handle) []string {
	var out []string
	nameBuf := make([]uint16, 256)
	for idx := uint32(0); ; idx++ {
		nameLen := uint32(len(nameBuf))
		ret, _, _ := procRegEnumKeyExW.Call(
			uintptr(hKey),
			uintptr(idx),
			uintptr(unsafe.Pointer(&nameBuf[0])),
			uintptr(unsafe.Pointer(&nameLen)),
			0,
			0,
			0,
			0,
		)
		if ret == winErrorNoMoreItems {
			break
		}
		if ret != 0 {
			continue
		}
		out = append(out, syscall.UTF16ToString(nameBuf[:nameLen]))
	}
	return out
}

func queryRegString(path, valueName string) (string, error) {
	h, err := openRegRead(path)
	if err != nil {
		return "", err
	}
	defer syscall.RegCloseKey(h)

	vName, err := syscall.UTF16PtrFromString(valueName)
	if err != nil {
		return "", err
	}
	var valType uint32
	buf := make([]byte, 512)
	bufLen := uint32(len(buf))
	if err := syscall.RegQueryValueEx(h, vName, nil, &valType, &buf[0], &bufLen); err != nil {
		return "", err
	}
	if bufLen < 2 {
		return "", nil
	}
	u16 := unsafe.Slice((*uint16)(unsafe.Pointer(&buf[0])), int(bufLen/2))
	return strings.TrimSpace(syscall.UTF16ToString(u16)), nil
}
