package obd

import (
	"fmt"
	"strings"
	"time"
)

var DefaultProbeBauds = []uint32{115200, 2000000, 500000, 38400}

type ByteTransport interface {
	WriteAll(data []byte) error
	ReadUntilPrompt(timeout time.Duration) (string, error)
	ClearBuffers() error
	Description() string
	Close() error
}

type PortInfo struct {
	Name          string `json:"name"`
	FriendlyName  string `json:"friendlyName"`
	IsOBDLinkHint bool   `json:"isObdLinkHint"`
	Priority      int    `json:"priority"`
}

type DiscoveredAdapter struct {
	Port         string `json:"port"`
	Baud         uint32 `json:"baud"`
	Banner       string `json:"banner"`
	FriendlyName string `json:"friendlyName,omitempty"`
}

func looksLikeElmOrStn(banner string) bool {
	lower := strings.ToLower(banner)
	return strings.Contains(lower, "elm327") ||
		strings.Contains(lower, "obdlink") ||
		strings.Contains(lower, "stn")
}

func addTrace(trace *[]TraceEntry, dir, msg string) {
	if trace == nil {
		return
	}
	*trace = append(*trace, TraceEntry{
		Timestamp: time.Now().Format("15:04:05.000"),
		Direction: dir,
		Message:   msg,
	})
}

func AutoConnect(
	portOverride string,
	baudOverride uint32,
	trace *[]TraceEntry,
) (ByteTransport, DiscoveredAdapter, error) {
	var candidates []PortInfo
	if strings.TrimSpace(portOverride) != "" {
		cleanPort := strings.TrimSpace(portOverride)
		if err := ValidatePortName(cleanPort); err != nil {
			return nil, DiscoveredAdapter{}, err
		}
		candidates = []PortInfo{{
			Name:     cleanPort,
			Priority: 0,
		}}
	} else {
		var err error
		candidates, err = ListCandidatePorts()
		if err != nil {
			return nil, DiscoveredAdapter{}, err
		}
	}

	if len(candidates) == 0 {
		return nil, DiscoveredAdapter{}, ErrNoAdapterFound("No candidate serial/COM ports detected. Check USB cable & FTDI drivers.")
	}

	bauds := DefaultProbeBauds
	if baudOverride > 0 {
		bauds = []uint32{baudOverride}
	}

	var notes []string
	for _, cand := range candidates {
		for _, baud := range bauds {
			addTrace(trace, "INFO", fmt.Sprintf("Probing %s @ %d baud", cand.Name, baud))
			tr, err := OpenSerial(cand.Name, baud)
			if err != nil {
				notes = append(notes, fmt.Sprintf("%s @ %d: open failed (%v)", cand.Name, baud, err))
				continue
			}

			_ = tr.ClearBuffers()
			if err := tr.WriteAll([]byte("\r")); err != nil {
				_ = tr.Close()
				continue
			}
			_, _ = tr.ReadUntilPrompt(250 * time.Millisecond)
			_ = tr.ClearBuffers()

			if err := tr.WriteAll([]byte("ATI\r")); err != nil {
				_ = tr.Close()
				continue
			}
			resp, err := tr.ReadUntilPrompt(450 * time.Millisecond)
			if err != nil {
				notes = append(notes, fmt.Sprintf("%s @ %d: %v", cand.Name, baud, err))
				_ = tr.Close()
				continue
			}

			banner := cleanAtBanner(resp)
			if looksLikeElmOrStn(banner) {
				addTrace(trace, "INFO", fmt.Sprintf("Matched %s @ %d: %s", cand.Name, baud, banner))
				return tr, DiscoveredAdapter{
					Port:         cand.Name,
					Baud:         baud,
					Banner:       banner,
					FriendlyName: cand.FriendlyName,
				}, nil
			}

			notes = append(notes, fmt.Sprintf("%s @ %d: unexpected ATI response %q", cand.Name, baud, banner))
			_ = tr.Close()
		}
	}

	return nil, DiscoveredAdapter{}, ErrNoAdapterFound(strings.Join(notes, "; "))
}

func cleanAtBanner(resp string) string {
	norm := strings.ReplaceAll(resp, "\r", "\n")
	var parts []string
	for _, line := range strings.Split(norm, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.EqualFold(t, "ATI") {
			continue
		}
		parts = append(parts, t)
	}
	return strings.Join(parts, " ")
}
