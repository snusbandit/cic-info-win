package obd

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"
)

func ProcessClassName(b uint8) string {
	switch b {
	case 0x01:
		return "HWEL"
	case 0x02:
		return "HWAP"
	case 0x03:
		return "HWFR"
	case 0x04:
		return "GWTB"
	case 0x05:
		return "CAFD"
	case 0x06:
		return "BTLD"
	case 0x07:
		return "FLSL"
	case 0x08:
		return "SWFL"
	case 0x09:
		return "SWFF"
	case 0x0A:
		return "SWPF"
	case 0x0B:
		return "ONPS"
	case 0x0C:
		return "IBAD"
	case 0x0D:
		return "SWFK"
	case 0x0F:
		return "FAFP"
	case 0x10:
		return "FCFA"
	case 0x1A:
		return "TLRT"
	case 0x1B:
		return "TPRG"
	case 0x1C:
		return "BLUP"
	case 0x1D:
		return "FLUP"
	case 0xA0:
		return "ENTD"
	case 0xA1:
		return "NAVD"
	case 0xA2:
		return "FCFN"
	default:
		return fmt.Sprintf("UNK(0x%02X)", b)
	}
}

type SgbmEntry struct {
	ClassByte    uint8  `json:"classByte"`
	Class        string `json:"class"`
	ID           uint32 `json:"id"`
	IDHex        string `json:"idHex"`
	MainVersion  uint8  `json:"mainVersion"`
	SubVersion   uint8  `json:"subVersion"`
	PatchVersion uint8  `json:"patchVersion"`
	Version      string `json:"version"`
	FormattedID  string `json:"formattedId"`
}

type Svk struct {
	SvkVersion      uint8       `json:"svkVersion"`
	ProgDepChecked  bool        `json:"progDepChecked"`
	DeclaredCount   uint16      `json:"declaredCount"`
	ProgrammingDate string      `json:"programmingDate,omitempty"`
	FingerprintHex  string      `json:"fingerprintHex,omitempty"`
	Entries         []SgbmEntry `json:"entries"`
}

func DecodeBcdDate(b []byte) (string, bool) {
	if len(b) < 3 {
		return "", false
	}
	var vals [3]int
	for i := 0; i < 3; i++ {
		hi := int(b[i] >> 4)
		lo := int(b[i] & 0x0F)
		if hi > 9 || lo > 9 {
			return "", false
		}
		vals[i] = hi*10 + lo
	}
	yy, mm, dd := vals[0], vals[1], vals[2]
	if mm < 1 || mm > 12 || dd < 1 || dd > 31 {
		return "", false
	}
	return fmt.Sprintf("20%02d-%02d-%02d", yy, mm, dd), true
}

func ParseSVK(payload []byte) (Svk, error) {
	if len(payload) < 4 {
		return Svk{}, ErrSvkParse(fmt.Sprintf("SVK payload too short (%d bytes, minimum 4): %s", len(payload), strings.ToUpper(hex.EncodeToString(payload))))
	}

	svkVersion := payload[0]
	progDepChecked := payload[1] != 0
	declaredCount := binary.BigEndian.Uint16(payload[2:4])
	entriesBytes := int(declaredCount) * 8

	var fp []byte
	var entriesSlice []byte

	switch {
	case len(payload) == 17+entriesBytes:
		fp = payload[4:17]
		entriesSlice = payload[17:]
	case len(payload) == 4+entriesBytes:
		entriesSlice = payload[4:]
	case len(payload) > 4+entriesBytes:
		fpLen := len(payload) - 4 - entriesBytes
		fp = payload[4 : 4+fpLen]
		entriesSlice = payload[4+fpLen:]
	default:
		return Svk{}, ErrSvkParse(fmt.Sprintf(
			"SVK length %d cannot hold %d SGBM entries (%d bytes needed): %s",
			len(payload), declaredCount, 4+entriesBytes, strings.ToUpper(hex.EncodeToString(payload)),
		))
	}

	if len(entriesSlice) != entriesBytes || len(entriesSlice)%8 != 0 {
		return Svk{}, ErrSvkParse(fmt.Sprintf("unaligned SGBM section (%d bytes)", len(entriesSlice)))
	}

	entries := make([]SgbmEntry, 0, int(declaredCount))
	for i := 0; i < len(entriesSlice); i += 8 {
		chunk := entriesSlice[i : i+8]
		clsByte := chunk[0]
		clsName := ProcessClassName(clsByte)
		id := binary.BigEndian.Uint32(chunk[1:5])
		idHex := fmt.Sprintf("%08X", id)
		maj, sub, pat := chunk[5], chunk[6], chunk[7]
		entries = append(entries, SgbmEntry{
			ClassByte:    clsByte,
			Class:        clsName,
			ID:           id,
			IDHex:        idHex,
			MainVersion:  maj,
			SubVersion:   sub,
			PatchVersion: pat,
			Version:      fmt.Sprintf("%03d.%03d.%03d", maj, sub, pat),
			FormattedID:  fmt.Sprintf("%s_%s_%03d_%03d_%03d", clsName, idHex, maj, sub, pat),
		})
	}

	var progDate string
	var fpHex string
	if len(fp) > 0 {
		fpHex = strings.ToUpper(hex.EncodeToString(fp))
		if d, ok := DecodeBcdDate(fp); ok {
			progDate = d
		}
	}

	return Svk{
		SvkVersion:      svkVersion,
		ProgDepChecked:  progDepChecked,
		DeclaredCount:   declaredCount,
		ProgrammingDate: progDate,
		FingerprintHex:  fpHex,
		Entries:         entries,
	}, nil
}
