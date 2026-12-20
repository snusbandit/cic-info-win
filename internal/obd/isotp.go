package obd

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type RawCanFrame struct {
	ID   uint16
	DLC  uint8
	Data []byte
}

func ParseRawCanLines(response string, ecuAddr uint8) ([]RawCanFrame, error) {
	var frames []RawCanFrame
	for _, rawLine := range strings.Split(response, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		upper := strings.ToUpper(line)
		if upper == "SEARCHING..." || strings.HasPrefix(upper, "BUS INIT") || upper == "OK" {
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
			return nil, ErrAdapter("RAW CAN RX", line)
		}

		tokens := strings.Fields(line)
		if len(tokens) < 3 {
			return nil, ErrIsoTp(fmt.Sprintf("malformed raw CAN line: %q", line))
		}
		id64, err := strconv.ParseUint(tokens[0], 16, 16)
		if err != nil {
			return nil, ErrIsoTp(fmt.Sprintf("invalid CAN ID in line %q", line))
		}

		var dlc uint8
		var dataTokens []string
		if len(tokens[1]) == 1 {
			d64, err := strconv.ParseUint(tokens[1], 16, 8)
			if err != nil {
				return nil, ErrIsoTp(fmt.Sprintf("invalid DLC in line %q", line))
			}
			dlc = uint8(d64)
			dataTokens = tokens[2:]
		} else {
			dataTokens = tokens[1:]
			dlc = uint8(len(dataTokens))
		}

		data := make([]byte, 0, len(dataTokens))
		for _, tok := range dataTokens {
			b64, err := strconv.ParseUint(tok, 16, 8)
			if err != nil {
				return nil, ErrIsoTp(fmt.Sprintf("invalid byte %q in line %q", tok, line))
			}
			data = append(data, uint8(b64))
		}

		frames = append(frames, RawCanFrame{
			ID:   uint16(id64),
			DLC:  dlc,
			Data: data,
		})
	}
	return frames, nil
}

func BuildExtendedSF(ecuAddr uint8, payload []byte) ([8]byte, error) {
	var frame [8]byte
	if len(payload) == 0 || len(payload) > 6 {
		return frame, ErrIsoTp(fmt.Sprintf("BMW extended-addressing SF payload must be 1..6 bytes, got %d", len(payload)))
	}
	frame[0] = ecuAddr
	frame[1] = uint8(len(payload))
	copy(frame[2:], payload)
	return frame, nil
}

func BuildExtendedFC(ecuAddr, blockSize, stMin uint8) [8]byte {
	return [8]byte{ecuAddr, 0x30, blockSize, stMin, 0, 0, 0, 0}
}

func exchangeRawIsoTp(client *StnClient, request []byte) ([]byte, error) {
	ecuAddr := client.EcuAddr()
	expectedRxID := uint16(0x600) + uint16(ecuAddr)
	sf, err := BuildExtendedSF(ecuAddr, request)
	if err != nil {
		return nil, err
	}

	reqHex := strings.ToUpper(hex.EncodeToString(sf[:]))
	reqSid := request[0]

	rawResp, err := client.SendAT(reqHex, 2500*time.Millisecond)
	if err != nil {
		return nil, err
	}

	for retries := 0; retries <= 3; retries++ {
		frames, err := ParseRawCanLines(rawResp, ecuAddr)
		if err != nil {
			return nil, err
		}

		var matching []RawCanFrame
		for _, f := range frames {
			if f.ID == expectedRxID && len(f.Data) >= 3 && f.Data[0] == 0xF1 {
				matching = append(matching, f)
			}
		}
		if len(matching) == 0 {
			return nil, ErrNoData(ecuAddr)
		}

		first := matching[0]
		pci := first.Data[1]
		frameType := pci >> 4

		switch frameType {
		case 0x0:
			length := int(pci & 0x0F)
			if len(first.Data) < 2+length {
				return nil, ErrIsoTp(fmt.Sprintf("truncated SF frame: declared %d bytes, got %d", length, len(first.Data)-2))
			}
			payload := append([]byte(nil), first.Data[2:2+length]...)
			if len(payload) >= 3 && payload[0] == 0x7F && payload[1] == reqSid && payload[2] == 0x78 {
				if retries == 3 {
					return nil, ErrUdsNegative(reqSid, 0x78, "responsePending exceeded retry limit")
				}
				if len(matching) > 1 {
					return reassembleRawFrames(matching[1:], ecuAddr, client)
				}
				nextResp, followErr := client.readFollowUp(2500 * time.Millisecond)
				if followErr == nil && strings.TrimSpace(nextResp) != "" {
					rawResp = nextResp
				} else {
					rawResp, err = client.SendAT(reqHex, 2500*time.Millisecond)
					if err != nil {
						return nil, err
					}
				}
				continue
			}
			return payload, nil
		case 0x1:
			return reassembleRawFrames(matching, ecuAddr, client)
		default:
			return nil, ErrIsoTp(fmt.Sprintf("unexpected initial ISO-TP PCI 0x%02X", pci))
		}
	}

	return nil, ErrIsoTp("unreachable raw ISO-TP retry state")
}

func reassembleRawFrames(initial []RawCanFrame, ecuAddr uint8, client *StnClient) ([]byte, error) {
	expectedRxID := uint16(0x600) + uint16(ecuAddr)
	first := initial[0]
	pci := first.Data[1]

	if (pci >> 4) == 0x0 {
		length := int(pci & 0x0F)
		if len(first.Data) < 2+length {
			return nil, ErrIsoTp("truncated follow-up SF frame")
		}
		return append([]byte(nil), first.Data[2:2+length]...), nil
	}
	if (pci >> 4) != 0x1 {
		return nil, ErrIsoTp(fmt.Sprintf("expected First Frame (0x1x), got 0x%02X", pci))
	}

	totalLen := (int(pci&0x0F) << 8) | int(first.Data[2])
	dataStart := 3
	if totalLen == 0 && len(first.Data) >= 7 {
		totalLen = int(binary.BigEndian.Uint32(first.Data[3:7]))
		dataStart = 7
	}

	usableEnd := len(first.Data)
	if int(first.DLC) < usableEnd {
		usableEnd = int(first.DLC)
	}
	if usableEnd > 8 {
		usableEnd = 8
	}

	payload := make([]byte, 0, totalLen)
	if usableEnd > dataStart {
		payload = append(payload, first.Data[dataStart:usableEnd]...)
	}

	expectedSN := uint8(1)
	for _, cf := range initial[1:] {
		if err := consumeCF(cf, &expectedSN, &payload); err != nil {
			return nil, err
		}
	}

	if len(payload) < totalLen {
		fc := BuildExtendedFC(ecuAddr, 0, 0)
		fcHex := strings.ToUpper(hex.EncodeToString(fc[:]))
		cfResp, err := client.SendAT(fcHex, 2500*time.Millisecond)
		if err != nil {
			return nil, err
		}
		for follow := 0; follow <= 3 && len(payload) < totalLen; follow++ {
			if follow > 0 {
				var fErr error
				cfResp, fErr = client.readFollowUp(1000 * time.Millisecond)
				if fErr != nil || strings.TrimSpace(cfResp) == "" {
					break
				}
			}
			cfFrames, err := ParseRawCanLines(cfResp, ecuAddr)
			if err != nil {
				return nil, err
			}
			for _, f := range cfFrames {
				if f.ID == expectedRxID && len(f.Data) >= 3 && f.Data[0] == 0xF1 {
					if err := consumeCF(f, &expectedSN, &payload); err != nil {
						return nil, err
					}
					if len(payload) >= totalLen {
						break
					}
				}
			}
		}
	}

	if len(payload) < totalLen {
		return nil, ErrIsoTp(fmt.Sprintf("incomplete multi-frame transfer: expected %d bytes, got %d", totalLen, len(payload)))
	}
	return payload[:totalLen], nil
}

func consumeCF(f RawCanFrame, expectedSN *uint8, payload *[]byte) error {
	pci := f.Data[1]
	if (pci >> 4) != 0x2 {
		return ErrIsoTp(fmt.Sprintf("expected Consecutive Frame (0x2x), got 0x%02X", pci))
	}
	sn := pci & 0x0F
	if sn != *expectedSN {
		return ErrIsoTp(fmt.Sprintf("ISO-TP sequence mismatch: expected SN 0x%X, got 0x%X", *expectedSN, sn))
	}
	*expectedSN = (*expectedSN + 1) & 0x0F

	usableEnd := len(f.Data)
	if int(f.DLC) < usableEnd {
		usableEnd = int(f.DLC)
	}
	if usableEnd > 8 {
		usableEnd = 8
	}
	if usableEnd > 2 {
		*payload = append(*payload, f.Data[2:usableEnd]...)
	}
	return nil
}
