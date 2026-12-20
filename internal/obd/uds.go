package obd

import (
	"encoding/hex"
	"fmt"
	"strings"
)

func EnsureReadOnlySID(sid uint8) error {
	if sid == 0x22 || sid == 0x1A || sid == 0x3E {
		return nil
	}
	return ErrReadOnlyViolation(sid)
}

func DecodeNRC(nrc uint8) string {
	switch nrc {
	case 0x10:
		return "generalReject"
	case 0x11:
		return "serviceNotSupported"
	case 0x12:
		return "subFunctionNotSupported"
	case 0x13:
		return "incorrectMessageLengthOrInvalidFormat"
	case 0x14:
		return "responseTooLong"
	case 0x21:
		return "busyRepeatRequest"
	case 0x22:
		return "conditionsNotCorrect"
	case 0x24:
		return "requestSequenceError"
	case 0x25:
		return "noResponseFromSubnetComponent"
	case 0x26:
		return "failurePreventsExecutionOfRequestedAction"
	case 0x31:
		return "requestOutOfRange"
	case 0x33:
		return "securityAccessDenied"
	case 0x35:
		return "invalidKey"
	case 0x36:
		return "exceededNumberOfAttempts"
	case 0x37:
		return "requiredTimeDelayNotExpired"
	case 0x72:
		return "generalProgrammingFailure"
	case 0x78:
		return "requestCorrectlyReceivedResponsePending"
	case 0x7E:
		return "subFunctionNotSupportedInActiveSession"
	case 0x7F:
		return "serviceNotSupportedInActiveSession"
	default:
		return "unknownNegativeResponseCode"
	}
}

type CicDidSnapshot struct {
	SvkRaw             []byte `json:"-"`
	SvkSupplierHex     string `json:"svkSupplierHex,omitempty"`
	SvkSupplierSummary string `json:"svkSupplierSummary,omitempty"`
	Vin                string `json:"vin,omitempty"`
	EcuSerial          string `json:"ecuSerial,omitempty"`
	ManufacturingDate  string `json:"manufacturingDate,omitempty"`
	SparePartNumber    string `json:"sparePartNumber,omitempty"`
	SystemSupplier     string `json:"systemSupplier,omitempty"`
}

type UdsClient struct {
	stn *StnClient
}

func NewUdsClient(stn *StnClient) *UdsClient {
	return &UdsClient{stn: stn}
}

func (u *UdsClient) SendReadOnly(req []byte) ([]byte, error) {
	if len(req) == 0 {
		return nil, ErrIsoTp("empty UDS request")
	}
	if err := EnsureReadOnlySID(req[0]); err != nil {
		return nil, err
	}
	resp, err := u.stn.ExchangeUDS(req)
	if err != nil {
		return nil, err
	}
	if len(resp) >= 3 && resp[0] == 0x7F {
		return nil, ErrUdsNegative(resp[1], resp[2], DecodeNRC(resp[2]))
	}
	return resp, nil
}

func (u *UdsClient) ReadDID(did uint16) ([]byte, error) {
	hi := uint8(did >> 8)
	lo := uint8(did & 0xFF)
	resp, err := u.SendReadOnly([]byte{0x22, hi, lo})
	if err != nil {
		return nil, err
	}
	if len(resp) < 3 || resp[0] != 0x62 || resp[1] != hi || resp[2] != lo {
		return nil, ErrIsoTp(fmt.Sprintf("unexpected UDS response for DID 0x%04X: %s", did, strings.ToUpper(hex.EncodeToString(resp))))
	}
	return resp[3:], nil
}

func (u *UdsClient) ReadDIDOptional(did uint16) ([]byte, bool, error) {
	data, err := u.ReadDID(did)
	if err == nil {
		return data, true, nil
	}
	if cicErr, ok := err.(*CicError); ok && cicErr.Code == "UDS_NRC" {
		switch cicErr.NRC {
		case 0x31, 0x11, 0x12, 0x22:
			return nil, false, nil
		}
	}
	return nil, false, err
}

func (u *UdsClient) QueryCicSnapshot() (CicDidSnapshot, error) {
	svkRaw, err := u.ReadDID(0xF101)
	if err != nil {
		return CicDidSnapshot{}, err
	}

	snap := CicDidSnapshot{SvkRaw: svkRaw}

	if d, ok, err := u.ReadDIDOptional(0xF102); err != nil {
		return CicDidSnapshot{}, err
	} else if ok {
		snap.SvkSupplierHex = strings.ToUpper(hex.EncodeToString(d))
		if sup, err := ParseSVK(d); err == nil {
			if sup.ProgrammingDate != "" {
				snap.SvkSupplierSummary = fmt.Sprintf("Factory SVK v%d • %s • %d entries", sup.SvkVersion, sup.ProgrammingDate, sup.DeclaredCount)
			} else {
				snap.SvkSupplierSummary = fmt.Sprintf("Factory SVK v%d • %d entries", sup.SvkVersion, sup.DeclaredCount)
			}
		}
	}

	if d, ok, err := u.ReadDIDOptional(0xF190); err != nil {
		return CicDidSnapshot{}, err
	} else if ok {
		snap.Vin = decodeAsciiOrHex(d)
	}

	if d, ok, err := u.ReadDIDOptional(0xF18C); err != nil {
		return CicDidSnapshot{}, err
	} else if ok {
		snap.EcuSerial = decodeAsciiOrHex(d)
	}

	if d, ok, err := u.ReadDIDOptional(0xF18B); err != nil {
		return CicDidSnapshot{}, err
	} else if ok {
		snap.ManufacturingDate = decodeMfgDate(d)
	}

	if d, ok, err := u.ReadDIDOptional(0xF187); err != nil {
		return CicDidSnapshot{}, err
	} else if ok {
		snap.SparePartNumber = decodeAsciiOrHex(d)
	}

	if d, ok, err := u.ReadDIDOptional(0xF18A); err != nil {
		return CicDidSnapshot{}, err
	} else if ok {
		snap.SystemSupplier = decodeAsciiOrHex(d)
	}

	return snap, nil
}

func decodeAsciiOrHex(b []byte) string {
	trimmed := b
	for i, c := range b {
		if c == 0 {
			trimmed = b[:i]
			break
		}
	}
	if len(trimmed) == 0 {
		trimmed = b
	}
	allPrintable := len(trimmed) > 0
	for _, c := range trimmed {
		if c < 0x20 || c > 0x7E {
			allPrintable = false
			break
		}
	}
	if allPrintable {
		return strings.TrimSpace(string(trimmed))
	}
	return strings.ToUpper(hex.EncodeToString(b))
}

func decodeMfgDate(b []byte) string {
	if len(b) == 3 {
		if d, ok := DecodeBcdDate(b); ok {
			return d
		}
	} else if len(b) == 4 {
		allBcd := true
		for _, c := range b {
			if (c>>4) > 9 || (c&0x0F) > 9 {
				allBcd = false
				break
			}
		}
		if allBcd {
			y1 := int(b[0]>>4)*10 + int(b[0]&0x0F)
			y2 := int(b[1]>>4)*10 + int(b[1]&0x0F)
			year := y1*100 + y2
			m := int(b[2]>>4)*10 + int(b[2]&0x0F)
			d := int(b[3]>>4)*10 + int(b[3]&0x0F)
			if m >= 1 && m <= 12 && d >= 1 && d <= 31 {
				return fmt.Sprintf("%04d-%02d-%02d", year, m, d)
			}
		}
	}
	return decodeAsciiOrHex(b)
}
