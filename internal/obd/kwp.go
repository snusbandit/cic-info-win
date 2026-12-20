package obd

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"
)

type KwpIdent struct {
	BmwPartNumber     string `json:"bmwPartNumber,omitempty"`
	CodingIndex       uint8  `json:"codingIndex"`
	CodingIndexHex    string `json:"codingIndexHex"`
	DiagIndex         uint16 `json:"diagIndex"`
	BusIndex          uint8  `json:"busIndex"`
	ManufacturingDate string `json:"manufacturingDate,omitempty"`
	SupplierID        string `json:"supplierId,omitempty"`
	HardwareVersion   string `json:"hardwareVersion,omitempty"`
	McvVersion        string `json:"mcvVersion,omitempty"`
	FsvVersion        string `json:"fsvVersion,omitempty"`
	OsvVersion        string `json:"osvVersion,omitempty"`
	RawHex            string `json:"rawHex"`
}

type KwpAif struct {
	ShortVin        string `json:"shortVin,omitempty"`
	ProgrammingDate string `json:"programmingDate,omitempty"`
	ZbNumber        string `json:"zbNumber,omitempty"`
	DealerCode      string `json:"dealerCode,omitempty"`
	RawHex          string `json:"rawHex"`
}

type ESeriesModuleReport struct {
	EcuAddress string    `json:"ecuAddress"`
	Role       string    `json:"role"`
	Present    bool      `json:"present"`
	Ident      *KwpIdent `json:"ident,omitempty"`
	Aif        *KwpAif   `json:"aif,omitempty"`
	ZbMapped   bool      `json:"zbMapped"`
	ZbLabel    string    `json:"zbLabel,omitempty"`
	ZbNotes    string    `json:"zbNotes,omitempty"`
}

type ESeriesReport struct {
	PrimaryCodingIndex string                `json:"primaryCodingIndex,omitempty"`
	PrimaryZbNumber    string                `json:"primaryZbNumber,omitempty"`
	ProgrammingDate    string                `json:"programmingDate,omitempty"`
	Vin                string                `json:"vin,omitempty"`
	Modules            []ESeriesModuleReport `json:"modules"`
}

func decodeIdentDate(b []byte) string {
	if len(b) < 3 {
		return ""
	}
	allBcd := true
	var v [3]int
	for i := 0; i < 3; i++ {
		hi := int(b[i] >> 4)
		lo := int(b[i] & 0x0F)
		if hi > 9 || lo > 9 {
			allBcd = false
			break
		}
		v[i] = hi*10 + lo
	}
	if !allBcd {
		return ""
	}
	// BMW KWP2000 1A 80 commonly encodes DD MM YY; fall back to YY MM DD if first byte > 31.
	if v[0] >= 1 && v[0] <= 31 && v[1] >= 1 && v[1] <= 12 && v[2] <= 99 {
		if v[0] > 12 || v[2] <= 29 {
			return fmt.Sprintf("20%02d-%02d-%02d", v[2], v[1], v[0])
		}
	}
	if d, ok := DecodeBcdDate(b); ok {
		return d
	}
	return ""
}

func decodeBcdDigits(b []byte) (string, bool) {
	var sb strings.Builder
	for _, c := range b {
		hi := c >> 4
		lo := c & 0x0F
		if hi > 9 || lo > 9 {
			return "", false
		}
		sb.WriteByte('0' + hi)
		sb.WriteByte('0' + lo)
	}
	return sb.String(), true
}

func ParseKwpIdent(payload []byte) (KwpIdent, error) {
	if len(payload) < 12 {
		return KwpIdent{}, ErrSvkParse(fmt.Sprintf("KWP2000 IDENT (5A 80) payload too short (%d bytes, minimum 12): %s", len(payload), strings.ToUpper(hex.EncodeToString(payload))))
	}

	ident := KwpIdent{
		BmwPartNumber:  decodeAsciiOrHex(payload[0:7]),
		CodingIndex:    payload[7],
		CodingIndexHex: fmt.Sprintf("C%02X", payload[7]),
		DiagIndex:      binary.BigEndian.Uint16(payload[8:10]),
		BusIndex:       payload[10],
		RawHex:         strings.ToUpper(hex.EncodeToString(payload)),
	}

	if len(payload) >= 14 {
		ident.ManufacturingDate = decodeIdentDate(payload[11:14])
	}
	if len(payload) >= 15 {
		if payload[14] == 0x20 {
			ident.SupplierID = "0x20 (Harman/Becker)"
		} else {
			ident.SupplierID = fmt.Sprintf("0x%02X", payload[14])
		}
	}
	if len(payload) >= 16 {
		ident.HardwareVersion = fmt.Sprintf("%02X", payload[15])
	}
	if len(payload) >= 25 {
		ident.McvVersion = fmt.Sprintf("%d.%d.%d", payload[16], payload[17], payload[18])
		ident.FsvVersion = fmt.Sprintf("%d.%d.%d", payload[19], payload[20], payload[21])
		ident.OsvVersion = fmt.Sprintf("%d.%d.%d", payload[22], payload[23], payload[24])
	}

	return ident, nil
}

func ParseKwpAif(payload []byte) (KwpAif, error) {
	if len(payload) < 15 {
		return KwpAif{}, ErrSvkParse(fmt.Sprintf("KWP2000 AIF payload too short (%d bytes, minimum 15): %s", len(payload), strings.ToUpper(hex.EncodeToString(payload))))
	}

	aif := KwpAif{
		ShortVin: decodeAsciiOrHex(payload[0:7]),
		RawHex:   strings.ToUpper(hex.EncodeToString(payload)),
	}

	// Standard BMW 18-byte AIF: [0..7] Short VIN, [7..11] 4-byte BCD YYYYMMDD, [11..15] 4-byte BCD ZB, [15..18] dealer code.
	if len(payload) >= 11 {
		if digits, ok := decodeBcdDigits(payload[7:11]); ok {
			year := digits[0:4]
			month := digits[4:6]
			day := digits[6:8]
			if month >= "01" && month <= "12" && day >= "01" && day <= "31" {
				aif.ProgrammingDate = fmt.Sprintf("%s-%s-%s", year, month, day)
			}
		} else if d, ok := DecodeBcdDate(payload[7:10]); ok {
			aif.ProgrammingDate = d
		}
	}

	if len(payload) >= 15 {
		zbBytes := payload[11:15]
		if digits, ok := decodeBcdDigits(zbBytes); ok {
			trimmed := strings.TrimLeft(digits, "0")
			if trimmed == "" {
				trimmed = "0"
			}
			aif.ZbNumber = trimmed
		} else {
			aif.ZbNumber = decodeAsciiOrHex(zbBytes)
		}
	}

	if len(payload) >= 18 {
		aif.DealerCode = decodeAsciiOrHex(payload[15:18])
	}

	return aif, nil
}

type KwpClient struct {
	stn *StnClient
}

func NewKwpClient(stn *StnClient) *KwpClient {
	return &KwpClient{stn: stn}
}

func (k *KwpClient) sendRead(req []byte) ([]byte, error) {
	if len(req) == 0 {
		return nil, ErrIsoTp("empty KWP2000 request")
	}
	if err := EnsureReadOnlySID(req[0]); err != nil {
		return nil, err
	}
	resp, err := k.stn.ExchangeUDS(req)
	if err != nil {
		return nil, err
	}
	if len(resp) >= 3 && resp[0] == 0x7F {
		return nil, ErrUdsNegative(resp[1], resp[2], DecodeNRC(resp[2]))
	}
	return resp, nil
}

func (k *KwpClient) ReadIdent() (KwpIdent, error) {
	resp, err := k.sendRead([]byte{0x1A, 0x80})
	if err != nil {
		return KwpIdent{}, err
	}
	if len(resp) < 2 || resp[0] != 0x5A || resp[1] != 0x80 {
		return KwpIdent{}, ErrIsoTp(fmt.Sprintf("unexpected KWP2000 IDENT response: %s", strings.ToUpper(hex.EncodeToString(resp))))
	}
	return ParseKwpIdent(resp[2:])
}

func (k *KwpClient) ReadAif() (*KwpAif, error) {
	for _, option := range []uint8{0x86, 0x81} {
		resp, err := k.sendRead([]byte{0x1A, option})
		if err != nil {
			if cicErr, ok := err.(*CicError); ok && cicErr.Code == "UDS_NRC" {
				switch cicErr.NRC {
				case 0x31, 0x11, 0x12, 0x22:
					continue
				}
			}
			return nil, err
		}
		if len(resp) < 2 || resp[0] != 0x5A || resp[1] != option {
			continue
		}
		aif, err := ParseKwpAif(resp[2:])
		if err != nil {
			return nil, err
		}
		return &aif, nil
	}
	return nil, nil
}

func (k *KwpClient) ReadVinOptional() string {
	if resp, err := k.sendRead([]byte{0x1A, 0x90}); err == nil && len(resp) >= 3 && resp[0] == 0x5A && resp[1] == 0x90 {
		return decodeAsciiOrHex(resp[2:])
	}
	if resp, err := k.sendRead([]byte{0x22, 0xF1, 0x90}); err == nil && len(resp) >= 4 && resp[0] == 0x62 && resp[1] == 0xF1 && resp[2] == 0x90 {
		return decodeAsciiOrHex(resp[3:])
	}
	return ""
}

func eSeriesRole(addr uint8) string {
	switch addr {
	case 0x63:
		return "CI63F1 — CIC Main Application"
	case 0x62:
		return "CI62F1 — CIC Gateway / MOSTGW"
	case 0xA0:
		return "CIA0F1 — CIC Bootloader / Storage"
	default:
		return fmt.Sprintf("E-Series ECU 0x%02X", addr)
	}
}

func (k *KwpClient) QueryESeriesCic(primaryAddr uint8, db *FirmwareDb) (ESeriesReport, error) {
	primaryIdent, err := k.ReadIdent()
	if err != nil {
		return ESeriesReport{}, err
	}
	primaryAif, err := k.ReadAif()
	if err != nil {
		return ESeriesReport{}, err
	}
	vin := k.ReadVinOptional()
	if vin == "" && primaryAif != nil {
		vin = primaryAif.ShortVin
	}

	primaryMod := buildESeriesModule(primaryAddr, primaryIdent, primaryAif, db)
	report := ESeriesReport{
		PrimaryCodingIndex: primaryIdent.CodingIndexHex,
		Vin:                vin,
		Modules:            []ESeriesModuleReport{primaryMod},
	}
	if primaryAif != nil {
		report.PrimaryZbNumber = primaryAif.ZbNumber
		report.ProgrammingDate = primaryAif.ProgrammingDate
	}
	if report.ProgrammingDate == "" {
		report.ProgrammingDate = primaryIdent.ManufacturingDate
	}

	if primaryAddr == 0x63 {
		for _, secAddr := range []uint8{0x62, 0xA0} {
			if err := k.stn.SetTargetECU(secAddr); err != nil {
				addTrace(k.stn.trace, "INFO", fmt.Sprintf("Could not retarget adapter to 0x%02X: %v", secAddr, err))
				continue
			}
			secIdent, err := k.ReadIdent()
			if err != nil {
				addTrace(k.stn.trace, "INFO", fmt.Sprintf("Secondary ECU 0x%02X not reachable (%v)", secAddr, err))
				continue
			}
			secAif, _ := k.ReadAif()
			report.Modules = append(report.Modules, buildESeriesModule(secAddr, secIdent, secAif, db))
		}
		_ = k.stn.SetTargetECU(primaryAddr)
	}

	return report, nil
}

func buildESeriesModule(addr uint8, ident KwpIdent, aif *KwpAif, db *FirmwareDb) ESeriesModuleReport {
	idCopy := ident
	mod := ESeriesModuleReport{
		EcuAddress: fmt.Sprintf("0x%02X", addr),
		Role:       eSeriesRole(addr),
		Present:    true,
		Ident:      &idCopy,
		Aif:        aif,
	}
	if aif != nil && aif.ZbNumber != "" && db != nil {
		if rule := db.MatchESeriesZB(fmt.Sprintf("%02X", addr), aif.ZbNumber); rule != nil {
			mod.ZbMapped = true
			mod.ZbLabel = rule.Label
			mod.ZbNotes = rule.Notes
		}
	}
	return mod
}
