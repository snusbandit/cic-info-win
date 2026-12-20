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
	SimE90CicC1A   = "e90-cic-c1a"
	SimE90CicC13   = "e90-cic-c13"
	SimE60CicC08   = "e60-cic-c08"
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
	case SimF10CicLate, SimF10CicMid, SimF10CicEarly, SimF30Champ2,
		SimE90CicC1A, SimE90CicC13, SimE60CicC08, SimAsleep:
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

func (s *SimTransport) activeEcuAddr() uint8 {
	if s.ceaSet {
		return s.cea
	}
	if len(s.cra) == 3 && strings.HasPrefix(strings.ToUpper(s.cra), "6") {
		var v uint16
		if _, err := fmt.Sscanf(s.cra, "%x", &v); err == nil {
			return uint8(v - 0x600)
		}
	}
	return 0x63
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
		ecu := s.activeEcuAddr()
		expectedCra := fmt.Sprintf("%03X", 0x600+uint16(ecu))
		expectedFc := fmt.Sprintf("%02X300000", ecu)
		if s.sh != "6F1" || s.cra != expectedCra || !s.ceaSet || s.fcSm != 1 || s.fcSd != expectedFc {
			s.outQueue = append(s.outQueue, "CAN ERROR")
			return
		}
		if s.profile == SimF10CicEarly && len(raw) == 3 && raw[0] == 0x22 && raw[1] == 0xF1 && raw[2] == 0x01 && !s.earlyPendingSent {
			s.earlyPendingSent = true
			s.outQueue = append(s.outQueue, "7F2278")
			if full, ok := s.handleDiagPayload(ecu, raw); ok {
				s.outQueue = append(s.outQueue, formatHwIsoTp(full))
			}
			return
		}
		if resp, ok := s.handleDiagPayload(ecu, raw); ok {
			s.outQueue = append(s.outQueue, formatHwIsoTp(resp))
		} else {
			s.outQueue = append(s.outQueue, "NO DATA")
		}
		return
	}

	// Raw ISO-TP mode
	ecu := s.activeEcuAddr()
	expectedCra := fmt.Sprintf("%03X", 0x600+uint16(ecu))
	rxID := uint16(0x600) + uint16(ecu)
	if !s.headers || !s.spaces || !s.dlc || s.ceaSet || s.sh != "6F1" || s.cra != expectedCra {
		s.outQueue = append(s.outQueue, "CAN ERROR")
		return
	}
	if len(raw) < 2 || raw[0] != ecu {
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
			lines = append(lines, formatRawCanLineForID(rxID, frame))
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
		s.outQueue = append(s.outQueue, formatRawCanLineForID(rxID, frame78))
		if full, ok := s.handleDiagPayload(ecu, udsReq); ok {
			s.outQueue = append(s.outQueue, s.queueRawResponse(rxID, full))
		}
		return
	}

	if resp, ok := s.handleDiagPayload(ecu, udsReq); ok {
		s.outQueue = append(s.outQueue, s.queueRawResponse(rxID, resp))
	} else {
		s.outQueue = append(s.outQueue, "NO DATA")
	}
}

func buildSimIdent(partNo string, ci uint8, ddmmyy [3]byte, hwVer uint8, mcv, fsv, osv [3]byte) []byte {
	out := make([]byte, 25)
	copy(out[0:7], []byte(partNo))
	out[7] = ci
	out[8] = 0x00
	out[9] = 0x10
	out[10] = 0x01
	out[11] = ddmmyy[0]
	out[12] = ddmmyy[1]
	out[13] = ddmmyy[2]
	out[14] = 0x20 // Harman/Becker
	out[15] = hwVer
	copy(out[16:19], mcv[:])
	copy(out[19:22], fsv[:])
	copy(out[22:25], osv[:])
	return out
}

func buildSimAif(shortVin string, yyyymmdd [4]byte, zbBCD [4]byte, dealer string) []byte {
	out := make([]byte, 18)
	copy(out[0:7], []byte(shortVin))
	copy(out[7:11], yyyymmdd[:])
	copy(out[11:15], zbBCD[:])
	copy(out[15:18], []byte(dealer))
	return out
}

func (s *SimTransport) handleDiagPayload(ecu uint8, req []byte) ([]byte, bool) {
	if s.profile == SimAsleep {
		return nil, false
	}
	if len(req) == 0 {
		return []byte{0x7F, 0x00, 0x13}, true
	}

	// E-series profiles reject UDS 22 F1 01 and speak KWP2000 1A xx
	if s.profile == SimE90CicC1A || s.profile == SimE90CicC13 || s.profile == SimE60CicC08 {
		if req[0] == 0x22 {
			if s.profile == SimE60CicC08 {
				return []byte{0x7F, 0x22, 0x31}, true
			}
			return []byte{0x7F, 0x22, 0x11}, true
		}
		if req[0] != 0x1A || len(req) < 2 {
			return []byte{0x7F, req[0], 0x11}, true
		}
		opt := req[1]
		switch s.profile {
		case SimE90CicC1A:
			if ecu != 0x63 && ecu != 0x62 && ecu != 0xA0 {
				return nil, false
			}
			switch opt {
			case 0x80:
				var body []byte
				if ecu == 0x63 {
					body = buildSimIdent("9283418", 0x1A, [3]byte{0x20, 0x08, 0x12}, 0x08, [3]byte{0, 12, 6}, [3]byte{2, 6, 4}, [3]byte{3, 3, 0})
				} else if ecu == 0x62 {
					body = buildSimIdent("9284327", 0x1A, [3]byte{0x20, 0x08, 0x12}, 0x08, [3]byte{0, 12, 6}, [3]byte{2, 6, 4}, [3]byte{3, 3, 0})
				} else {
					body = buildSimIdent("9283420", 0x1A, [3]byte{0x20, 0x08, 0x12}, 0x08, [3]byte{0, 12, 6}, [3]byte{2, 6, 4}, [3]byte{3, 3, 0})
				}
				return append([]byte{0x5A, 0x80}, body...), true
			case 0x86:
				if ecu == 0x63 {
					return append([]byte{0x5A, 0x86}, buildSimAif("A123456", [4]byte{0x20, 0x12, 0x08, 0x20}, [4]byte{0x09, 0x28, 0x34, 0x18}, "BMW")...), true
				}
				if ecu == 0x62 {
					return append([]byte{0x5A, 0x86}, buildSimAif("A123456", [4]byte{0x20, 0x12, 0x08, 0x20}, [4]byte{0x09, 0x28, 0x43, 0x27}, "BMW")...), true
				}
				return append([]byte{0x5A, 0x86}, buildSimAif("A123456", [4]byte{0x20, 0x12, 0x08, 0x20}, [4]byte{0x09, 0x28, 0x34, 0x20}, "BMW")...), true
			case 0x90:
				return append([]byte{0x5A, 0x90}, []byte("WBAPG920X0A123456")...), true
			default:
				return []byte{0x7F, 0x1A, 0x31}, true
			}
		case SimE90CicC13:
			if ecu != 0x63 {
				return nil, false
			}
			switch opt {
			case 0x80:
				return append([]byte{0x5A, 0x80}, buildSimIdent("9273158", 0x13, [3]byte{0x15, 0x04, 0x11}, 0x06, [3]byte{0, 12, 5}, [3]byte{2, 4, 2}, [3]byte{3, 1, 0})...), true
			case 0x86:
				return []byte{0x7F, 0x1A, 0x31}, true
			case 0x81:
				return append([]byte{0x5A, 0x81}, buildSimAif("E654321", [4]byte{0x20, 0x11, 0x04, 0x15}, [4]byte{0x09, 0x27, 0x31, 0x58}, "DLR")...), true
			case 0x90:
				return append([]byte{0x5A, 0x90}, []byte("WBAPM52000E654321")...), true
			default:
				return []byte{0x7F, 0x1A, 0x31}, true
			}
		case SimE60CicC08:
			if ecu != 0x63 {
				return nil, false
			}
			switch opt {
			case 0x80:
				return append([]byte{0x5A, 0x80}, buildSimIdent("9185555", 0x08, [3]byte{0x10, 0x02, 0x09}, 0x04, [3]byte{0, 12, 4}, [3]byte{2, 1, 0}, [3]byte{3, 0, 1})...), true
			case 0x86:
				return append([]byte{0x5A, 0x86}, buildSimAif("C111222", [4]byte{0x20, 0x09, 0x02, 0x10}, [4]byte{0x09, 0x18, 0x55, 0x55}, "BMW")...), true
			default:
				return []byte{0x7F, 0x1A, 0x31}, true
			}
		}
	}

	if len(req) < 3 || req[0] != 0x22 {
		return []byte{0x7F, req[0], 0x11}, true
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

func (s *SimTransport) queueRawResponse(rxID uint16, resp []byte) string {
	if len(resp) <= 6 {
		var f [8]byte
		f[0] = 0xF1
		f[1] = uint8(len(resp))
		copy(f[2:], resp)
		return formatRawCanLineForID(rxID, f)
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
	return formatRawCanLineForID(rxID, ff)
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

func formatRawCanLineForID(rxID uint16, b [8]byte) string {
	parts := make([]string, 8)
	for i := 0; i < 8; i++ {
		parts[i] = fmt.Sprintf("%02X", b[i])
	}
	return fmt.Sprintf("%03X 8 %s", rxID, strings.Join(parts, " "))
}
