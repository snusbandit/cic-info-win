package obd

import (
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

const (
	SimF10CicLate  = "f10-cic-late"
	SimF10CicMid   = "f10-cic-mid"
	SimF10CicEarly = "f10-cic-early"
	SimF30Champ2   = "f30-champ2"
	SimAsleep      = "asleep"
)

type SimTransport struct {
	profile           string
	caf               bool
	headers           bool
	spaces            bool
	dlc               bool
	sh                string
	cra               string
	ceaSet            bool
	cea               uint8
	fcSh              string
	fcSd              string
	fcSm              int
	earlyPendingSent  bool
	pendingCfChunks   [][]byte
	nextCfSn          uint8
	outQueue          []string
}

func NewSimTransport(profile string) (*SimTransport, error) {
	switch profile {
	case SimF10CicLate, SimF10CicMid, SimF10CicEarly, SimF30Champ2, SimAsleep:
		return &SimTransport{
			profile: profile,
			caf:     true,
			sh:      "7DF",
		}, nil
	default:
		return nil, fmt.Errorf("unknown simulator profile %q", profile)
	}
}

func (s *SimTransport) resetState() {
	s.caf = true
	s.headers = false
	s.spaces = false
	s.dlc = false
	s.sh = "7DF"
	s.cra = ""
	s.ceaSet = false
	s.cea = 0
	s.fcSh = ""
	s.fcSd = ""
	s.fcSm = 0
	s.pendingCfChunks = nil
	s.nextCfSn = 1
	s.outQueue = nil
}

func (s *SimTransport) WriteAll(data []byte) error {
	cmd := strings.TrimSpace(string(data))
	if cmd == "" {
		return nil
	}
	upper := strings.ToUpper(cmd)
	if strings.HasPrefix(upper, "AT") || strings.HasPrefix(upper, "ST") {
		s.outQueue = append(s.outQueue, s.handleAT(cmd))
	} else {
		s.handleUdsTX(cmd)
	}
	return nil
}

func (s *SimTransport) ReadUntilPrompt(_ time.Duration) (string, error) {
	if len(s.outQueue) == 0 {
		return "", nil
	}
	resp := s.outQueue[0]
	s.outQueue = s.outQueue[1:]
	return resp, nil
}

func (s *SimTransport) ClearBuffers() error {
	s.outQueue = nil
	return nil
}

func (s *SimTransport) Description() string {
	return "sim:" + s.profile
}

func (s *SimTransport) Close() error {
	return nil
}

func (s *SimTransport) handleAT(cmd string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(strings.TrimSpace(cmd)) {
		if r != ' ' && r != '\t' {
			b.WriteRune(r)
		}
	}
	norm := b.String()

	switch {
	case norm == "ATZ":
		s.resetState()
		return "ELM327 v1.4b"
	case norm == "ATE0" || norm == "ATL0" || norm == "ATAL" || norm == "ATAT0" || norm == "ATSP6" || norm == "ATTAF1":
		return "OK"
	case norm == "ATH0":
		s.headers = false
		return "OK"
	case norm == "ATH1":
		s.headers = true
		return "OK"
	case norm == "ATS0":
		s.spaces = false
		return "OK"
	case norm == "ATS1":
		s.spaces = true
		return "OK"
	case norm == "ATD1":
		s.dlc = true
		return "OK"
	case norm == "ATCAF0":
		s.caf = false
		return "OK"
	case norm == "ATCAF1":
		s.caf = true
		return "OK"
	case norm == "ATCEA":
		s.ceaSet = false
		return "OK"
	case norm == "ATI":
		return "ELM327 v1.4b"
	case norm == "STI":
		return "STN2230 v5.6.19 (OBDLink EX)"
	case strings.HasPrefix(norm, "ATST"):
		return "OK"
	case strings.HasPrefix(norm, "ATSH"):
		s.sh = norm[4:]
		return "OK"
	case strings.HasPrefix(norm, "ATCRA"):
		s.cra = norm[5:]
		return "OK"
	case strings.HasPrefix(norm, "ATCEA"):
		var v uint8
		if _, err := fmt.Sscanf(norm[5:], "%x", &v); err == nil {
			s.cea = v
			s.ceaSet = true
		}
		return "OK"
	case strings.HasPrefix(norm, "ATFCSH"):
		s.fcSh = norm[6:]
		return "OK"
	case strings.HasPrefix(norm, "ATFCSD"):
		s.fcSd = norm[6:]
		return "OK"
	case strings.HasPrefix(norm, "ATFCSM"):
		_, _ = fmt.Sscanf(norm[6:], "%d", &s.fcSm)
		return "OK"
	default:
		return "?"
	}
}

func (s *SimTransport) handleUdsTX(line string) {
	var clean strings.Builder
	for _, r := range strings.TrimSpace(line) {
		if r != ' ' && r != '\t' {
			clean.WriteRune(r)
		}
	}
	raw, err := hex.DecodeString(clean.String())
	if err != nil {
		s.outQueue = append(s.outQueue, "?")
		return
	}

	if s.caf {
		if s.sh != "6F1" || s.cra != "663" || !s.ceaSet || s.cea != 0x63 || s.fcSm != 1 || s.fcSd != "63300000" {
			s.outQueue = append(s.outQueue, "CAN ERROR")
			return
		}
		if s.profile == SimF10CicEarly && len(raw) == 3 && raw[0] == 0x22 && raw[1] == 0xF1 && raw[2] == 0x01 && !s.earlyPendingSent {
			s.earlyPendingSent = true
			s.outQueue = append(s.outQueue, "7F2278")
			if full, ok := s.handleUdsPayload(raw); ok {
				s.outQueue = append(s.outQueue, formatHwIsoTp(full))
			}
			return
		}
		if resp, ok := s.handleUdsPayload(raw); ok {
			s.outQueue = append(s.outQueue, formatHwIsoTp(resp))
		} else {
			s.outQueue = append(s.outQueue, "NO DATA")
		}
		return
	}

	// Raw ISO-TP mode
	if !s.headers || !s.spaces || !s.dlc || s.ceaSet || s.sh != "6F1" || s.cra != "663" {
		s.outQueue = append(s.outQueue, "CAN ERROR")
		return
	}
	if len(raw) < 2 || raw[0] != 0x63 {
		s.outQueue = append(s.outQueue, "NO DATA")
		return
	}
	pci := raw[1]
	if (pci >> 4) == 0x3 {
		var lines []string
		for _, chunk := range s.pendingCfChunks {
			var frame [8]byte
			frame[0] = 0xF1
			frame[1] = 0x20 | (s.nextCfSn & 0x0F)
			s.nextCfSn = (s.nextCfSn + 1) & 0x0F
			copy(frame[2:], chunk)
			lines = append(lines, formatRawCanLine(frame))
		}
		s.pendingCfChunks = nil
		s.outQueue = append(s.outQueue, strings.Join(lines, "\n"))
		return
	}
	if (pci >> 4) != 0x0 {
		s.outQueue = append(s.outQueue, "?")
		return
	}
	length := int(pci & 0x0F)
	if len(raw) < 2+length {
		s.outQueue = append(s.outQueue, "?")
		return
	}
	udsReq := raw[2 : 2+length]

	if s.profile == SimF10CicEarly && len(udsReq) == 3 && udsReq[0] == 0x22 && udsReq[1] == 0xF1 && udsReq[2] == 0x01 && !s.earlyPendingSent {
		s.earlyPendingSent = true
		frame78 := [8]byte{0xF1, 0x03, 0x7F, 0x22, 0x78}
		s.outQueue = append(s.outQueue, formatRawCanLine(frame78))
		if full, ok := s.handleUdsPayload(udsReq); ok {
			s.outQueue = append(s.outQueue, s.queueRawResponse(full))
		}
		return
	}

	if resp, ok := s.handleUdsPayload(udsReq); ok {
		s.outQueue = append(s.outQueue, s.queueRawResponse(resp))
	} else {
		s.outQueue = append(s.outQueue, "NO DATA")
	}
}

func (s *SimTransport) handleUdsPayload(req []byte) ([]byte, bool) {
	if s.profile == SimAsleep {
		return nil, false
	}
	if len(req) < 3 || req[0] != 0x22 {
		sid := uint8(0)
		if len(req) > 0 {
			sid = req[0]
		}
		return []byte{0x7F, sid, 0x11}, true
	}

	did := (uint16(req[1]) << 8) | uint16(req[2])
	var payload []byte

	switch s.profile {
	case SimF10CicLate:
		switch did {
		case 0xF101:
			payload, _ = hex.DecodeString("010100071208158F04D201000010000000010000018A003002060000045E002001080000046208040105000000F90070020C00000511002000A000000777001000A100000888001001")
		case 0xF102:
			return []byte{0x7F, 0x22, 0x31}, true
		case 0xF190:
			payload = []byte("WBAFR7C52CDX12345")
		case 0xF18C:
			payload = []byte("HB9281726354")
		case 0xF18B:
			payload = []byte{0x12, 0x07, 0x19}
		case 0xF187:
			payload = []byte("65129283420")
		case 0xF18A:
			payload = []byte("Harman/Becker")
		default:
			return []byte{0x7F, 0x22, 0x31}, true
		}

	case SimF10CicMid:
		switch did {
		case 0xF101:
			payload, _ = hex.DecodeString("010100051106208F04D201000010000000010000018A002001060000045E001002080000046205020005000000F90050010C00000510001002")
		case 0xF190:
			payload = []byte("WBAFR7C50BC123456")
		case 0xF18C:
			payload = []byte("HB9188776655")
		case 0xF18B:
			payload = []byte{0x11, 0x05, 0x12}
		case 0xF187:
			payload = []byte("65129258111")
		case 0xF18A:
			payload = []byte("Harman/Becker")
		default:
			return []byte{0x7F, 0x22, 0x31}, true
		}

	case SimF10CicEarly:
		switch did {
		case 0xF101:
			payload, _ = hex.DecodeString("010100051004228F04D201000010000000010000018A001001060000045E001000080000046202010005000000F90030010C00000510001000")
		case 0xF102:
			payload = []byte{0x01, 0x00, 0x01, 0x8A}
		case 0xF190:
			payload = []byte("WBAFR11000C254321")
		case 0xF18C:
			payload = []byte("HB9112233445")
		case 0xF18B:
			payload = []byte{0x10, 0x03, 0x11}
		case 0xF187:
			payload = []byte("65129224411")
		case 0xF18A:
			payload = []byte("Harman/Becker")
		default:
			return []byte{0x7F, 0x22, 0x31}, true
		}

	case SimF30Champ2:
		switch did {
		case 0xF101:
			payload, _ = hex.DecodeString("010100041211088F04D20100001000000001000006E10020010600000799002000080000079B06020105000003CA004000")
		case 0xF190:
			payload = []byte("WBA3B1C50DF498765")
		case 0xF18C:
			payload = []byte("MM7766554433")
		case 0xF18B:
			payload = []byte{0x12, 0x10, 0x28}
		case 0xF187:
			payload = []byte("65129289910")
		case 0xF18A:
			payload = []byte("Magneti Marelli")
		default:
			return []byte{0x7F, 0x22, 0x31}, true
		}
	}

	resp := make([]byte, 3+len(payload))
	resp[0] = 0x62
	resp[1] = req[1]
	resp[2] = req[2]
	copy(resp[3:], payload)
	return resp, true
}

func (s *SimTransport) queueRawResponse(resp []byte) string {
	if len(resp) <= 6 {
		var f [8]byte
		f[0] = 0xF1
		f[1] = uint8(len(resp))
		copy(f[2:], resp)
		return formatRawCanLine(f)
	}

	total := len(resp)
	var ff [8]byte
	ff[0] = 0xF1
	ff[1] = 0x10 | (uint8(total>>8) & 0x0F)
	ff[2] = uint8(total & 0xFF)
	copy(ff[3:], resp[:5])

	s.pendingCfChunks = nil
	for i := 5; i < len(resp); i += 6 {
		end := i + 6
		if end > len(resp) {
			end = len(resp)
		}
		chunk := make([]byte, end-i)
		copy(chunk, resp[i:end])
		s.pendingCfChunks = append(s.pendingCfChunks, chunk)
	}
	s.nextCfSn = 1
	return formatRawCanLine(ff)
}

func formatHwIsoTp(resp []byte) string {
	if len(resp) <= 7 {
		return strings.ToUpper(hex.EncodeToString(resp))
	}
	var lines []string
	lines = append(lines, fmt.Sprintf("%03X", len(resp)))
	for i, idx := 0, 0; i < len(resp); i, idx = i+7, idx+1 {
		end := i + 7
		if end > len(resp) {
			end = len(resp)
		}
		lines = append(lines, fmt.Sprintf("%X:%s", idx&0x0F, strings.ToUpper(hex.EncodeToString(resp[i:end]))))
	}
	return strings.Join(lines, "\n")
}

func formatRawCanLine(b [8]byte) string {
	parts := make([]string, 8)
	for i := 0; i < 8; i++ {
		parts[i] = fmt.Sprintf("%02X", b[i])
	}
	return "663 8 " + strings.Join(parts, " ")
}
