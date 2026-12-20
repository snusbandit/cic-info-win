package obd

import (
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type FramingMode string

const (
	FramingStnHw  FramingMode = "hw"
	FramingRawIso FramingMode = "raw"
)

func (f FramingMode) Label() string {
	if f == FramingRawIso {
		return "Software Raw ISO-TP (AT CAF 0 / AT H1)"
	}
	return "STN Hardware ISO-TP (AT CAF 1 / AT CEA)"
}

type AdapterInfo struct {
	Ati     string `json:"ati"`
	Sti     string `json:"sti,omitempty"`
	IsStn   bool   `json:"isStn"`
	Framing string `json:"framing"`
}

type StnClient struct {
	transport ByteTransport
	ecuAddr   uint8
	framing   FramingMode
	trace     *[]TraceEntry
}

func NewStnClient(tr ByteTransport, ecuAddr uint8, framing FramingMode, trace *[]TraceEntry) *StnClient {
	return &StnClient{
		transport: tr,
		ecuAddr:   ecuAddr,
		framing:   framing,
		trace:     trace,
	}
}

func (c *StnClient) EcuAddr() uint8 {
	return c.ecuAddr
}

func (c *StnClient) SendAT(cmd string, timeout time.Duration) (string, error) {
	addTrace(c.trace, "TX", cmd)
	if err := c.transport.WriteAll([]byte(cmd + "\r")); err != nil {
		return "", err
	}
	raw, err := c.transport.ReadUntilPrompt(timeout)
	if err != nil {
		return "", err
	}
	cleaned := cleanAtResponse(raw, cmd)
	for _, line := range strings.Split(cleaned, "\n") {
		if strings.TrimSpace(line) != "" {
			addTrace(c.trace, "RX", line)
		}
	}
	return cleaned, nil
}

func (c *StnClient) sendAtOK(cmd string, timeout time.Duration) error {
	resp, err := c.SendAT(cmd, timeout)
	if err != nil {
		return err
	}
	for _, line := range strings.Split(resp, "\n") {
		if strings.EqualFold(strings.TrimSpace(line), "OK") {
			return nil
		}
	}
	return ErrAdapter(cmd, resp)
}

func (c *StnClient) readFollowUp(timeout time.Duration) (string, error) {
	raw, err := c.transport.ReadUntilPrompt(timeout)
	if err != nil {
		return "", err
	}
	cleaned := cleanAtResponse(raw, "")
	for _, line := range strings.Split(cleaned, "\n") {
		if strings.TrimSpace(line) != "" {
			addTrace(c.trace, "RX", "(follow-up) "+line)
		}
	}
	return cleaned, nil
}

func (c *StnClient) Initialize() (AdapterInfo, error) {
	_ = c.transport.ClearBuffers()

	resetResp, err := c.SendAT("AT Z", 2500*time.Millisecond)
	if err != nil {
		return AdapterInfo{}, err
	}
	if strings.TrimSpace(resetResp) == "" {
		return AdapterInfo{}, ErrAdapter("AT Z", "empty reset response")
	}

	for _, cmd := range []string{"AT E0", "AT L0", "AT H0", "AT AL", "AT AT0", "AT ST 96"} {
		if err := c.sendAtOK(cmd, 800*time.Millisecond); err != nil {
			return AdapterInfo{}, err
		}
	}

	ati, err := c.SendAT("ATI", 800*time.Millisecond)
	if err != nil {
		return AdapterInfo{}, err
	}
	stiRaw, err := c.SendAT("STI", 800*time.Millisecond)
	if err != nil {
		return AdapterInfo{}, err
	}

	isStn := !strings.Contains(stiRaw, "?") && strings.TrimSpace(stiRaw) != ""
	sti := ""
	if isStn {
		sti = strings.TrimSpace(stiRaw)
	}

	if err := c.sendAtOK("AT SP 6", 800*time.Millisecond); err != nil {
		return AdapterInfo{}, err
	}

	if c.framing == FramingRawIso {
		for _, cmd := range []string{
			"AT S1",
			"AT H1",
			"AT D1",
			"AT CAF 0",
			"AT CEA",
			"AT SH 6F1",
		} {
			if err := c.sendAtOK(cmd, 800*time.Millisecond); err != nil {
				return AdapterInfo{}, err
			}
		}
	} else {
		for _, cmd := range []string{
			"AT S0",
			"AT H0",
			"AT CAF 1",
			"AT TA F1",
			"AT SH 6F1",
			"AT FC SH 6F1",
		} {
			if err := c.sendAtOK(cmd, 800*time.Millisecond); err != nil {
				return AdapterInfo{}, err
			}
		}
	}

	if err := c.applyTargetAddressing(c.ecuAddr); err != nil {
		return AdapterInfo{}, err
	}
	if c.framing == FramingStnHw {
		if err := c.sendAtOK("AT FC SM 1", 800*time.Millisecond); err != nil {
			return AdapterInfo{}, err
		}
	}

	info := AdapterInfo{
		Ati:     strings.TrimSpace(ati),
		Sti:     sti,
		IsStn:   isStn,
		Framing: c.framing.Label(),
	}
	return info, nil
}

func (c *StnClient) applyTargetAddressing(ecuAddr uint8) error {
	rxID := uint16(0x600) + uint16(ecuAddr)
	ecuHex := fmt.Sprintf("%02X", ecuAddr)
	rxHex := fmt.Sprintf("%03X", rxID)

	if c.framing == FramingRawIso {
		return c.sendAtOK("AT CRA "+rxHex, 800*time.Millisecond)
	}
	for _, cmd := range []string{
		"AT CRA " + rxHex,
		"AT CEA " + ecuHex,
		fmt.Sprintf("AT FC SD %s300000", ecuHex),
	} {
		if err := c.sendAtOK(cmd, 800*time.Millisecond); err != nil {
			return err
		}
	}
	return nil
}

func (c *StnClient) SetTargetECU(ecuAddr uint8) error {
	if err := c.applyTargetAddressing(ecuAddr); err != nil {
		return err
	}
	c.ecuAddr = ecuAddr
	return nil
}

func (c *StnClient) ExchangeUDS(request []byte) ([]byte, error) {
	if c.framing == FramingRawIso {
		return exchangeRawIsoTp(c, request)
	}
	return c.exchangeHwIsoTp(request)
}

func (c *StnClient) exchangeHwIsoTp(request []byte) ([]byte, error) {
	if len(request) == 0 {
		return nil, ErrIsoTp("empty UDS request")
	}
	reqHex := strings.ToUpper(hex.EncodeToString(request))
	reqSid := request[0]

	respText, err := c.SendAT(reqHex, 2500*time.Millisecond)
	if err != nil {
		return nil, err
	}

	for attempt := 0; attempt <= 3; attempt++ {
		data, err := ParseHwIsoTpResponse(respText, reqHex, c.ecuAddr)
		if err != nil {
			return nil, err
		}
		if len(data) >= 3 && data[0] == 0x7F && data[1] == reqSid && data[2] == 0x78 {
			if attempt == 3 {
				return nil, ErrUdsNegative(reqSid, 0x78, "responsePending exceeded retry limit")
			}
			next, followErr := c.readFollowUp(1500 * time.Millisecond)
			if followErr == nil && strings.TrimSpace(next) != "" {
				respText = next
			} else {
				respText, err = c.SendAT(reqHex, 2500*time.Millisecond)
				if err != nil {
					return nil, err
				}
			}
			continue
		}
		return data, nil
	}

	return nil, ErrIsoTp("unreachable responsePending state")
}

func cleanAtResponse(raw, echoCmd string) string {
	norm := strings.ReplaceAll(raw, "\r", "\n")
	echoUpper := strings.ToUpper(strings.TrimSpace(echoCmd))
	var lines []string
	for _, l := range strings.Split(norm, "\n") {
		t := strings.TrimSpace(l)
		if t == "" {
			continue
		}
		if echoUpper != "" && strings.ToUpper(t) == echoUpper {
			continue
		}
		lines = append(lines, t)
	}
	return strings.Join(lines, "\n")
}

func ParseHwIsoTpResponse(response, command string, ecuAddr uint8) ([]byte, error) {
	var dataLines []string
	for _, rawLine := range strings.Split(response, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		upper := strings.ToUpper(line)
		if strings.HasPrefix(upper, "SEARCHING") || strings.HasPrefix(upper, "BUS INIT") {
			continue
		}
		if strings.Contains(upper, "NO DATA") {
			return nil, ErrNoData(ecuAddr)
		}
		if strings.Contains(upper, "CAN ERROR") ||
			strings.Contains(upper, "UNABLE TO CONNECT") ||
			strings.Contains(upper, "BUFFER FULL") ||
			strings.Contains(upper, "STOPPED") ||
			upper == "?" {
			return nil, ErrAdapter(command, line)
		}
		dataLines = append(dataLines, line)
	}

	if len(dataLines) == 0 {
		return nil, ErrNoData(ecuAddr)
	}

	hasIndexed := false
	for _, l := range dataLines {
		if _, _, ok := splitIndexedLine(l); ok {
			hasIndexed = true
			break
		}
	}

	if hasIndexed {
		hasDeclared := false
		declaredLen := 0
		expectedIdx := uint8(0)
		var hexBuf strings.Builder

		for _, line := range dataLines {
			if idx, rest, ok := splitIndexedLine(line); ok {
				if idx != expectedIdx {
					return nil, ErrIsoTp(fmt.Sprintf("multi-frame sequence mismatch: expected %X:, got %X:", expectedIdx, idx))
				}
				expectedIdx = (expectedIdx + 1) & 0x0F
				for _, r := range rest {
					if r != ' ' && r != '\t' {
						hexBuf.WriteRune(r)
					}
				}
			} else if len(line) == 3 && isAllHex(line) && !hasDeclared {
				v, err := strconv.ParseInt(line, 16, 32)
				if err == nil {
					declaredLen = int(v)
					hasDeclared = true
				}
			} else {
				return nil, ErrIsoTp(fmt.Sprintf("unexpected line in multi-frame ISO-TP response: %q", line))
			}
		}

		bytesOut, err := hex.DecodeString(hexBuf.String())
		if err != nil {
			return nil, ErrIsoTp("invalid hex in multi-frame ISO-TP: " + err.Error())
		}
		if hasDeclared {
			if len(bytesOut) < declaredLen {
				return nil, ErrIsoTp(fmt.Sprintf("multi-frame response truncated: declared %d bytes, got %d", declaredLen, len(bytesOut)))
			}
			bytesOut = bytesOut[:declaredLen]
		}
		return bytesOut, nil
	}

	var compact strings.Builder
	for _, l := range dataLines {
		for _, r := range l {
			if r != ' ' && r != '\t' {
				compact.WriteRune(r)
			}
		}
	}
	bytesOut, err := hex.DecodeString(compact.String())
	if err != nil {
		return nil, ErrIsoTp(fmt.Sprintf("invalid single-frame hex %q: %v", compact.String(), err))
	}
	return bytesOut, nil
}

func splitIndexedLine(line string) (uint8, string, bool) {
	idx := strings.IndexByte(line, ':')
	if idx <= 0 || idx > 2 {
		return 0, "", false
	}
	prefix := line[:idx]
	if !isAllHex(prefix) {
		return 0, "", false
	}
	v, err := strconv.ParseUint(prefix, 16, 8)
	if err != nil {
		return 0, "", false
	}
	return uint8(v), line[idx+1:], true
}

func isAllHex(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}
