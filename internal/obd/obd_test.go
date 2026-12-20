package obd

import (
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParseRealWorldBN2020SVK(t *testing.T) {
	payload, err := hex.DecodeString("010100032310048F04D20100001000000001000013F90302020600001B070309000800001B08031D00")
	if err != nil {
		t.Fatal(err)
	}
	svk, err := ParseSVK(payload)
	if err != nil {
		t.Fatalf("ParseSVK failed: %v", err)
	}
	if svk.SvkVersion != 1 || !svk.ProgDepChecked || svk.DeclaredCount != 3 {
		t.Fatalf("unexpected SVK header: %+v", svk)
	}
	if svk.ProgrammingDate != "2023-10-04" {
		t.Fatalf("expected 2023-10-04, got %q", svk.ProgrammingDate)
	}
	if svk.Entries[0].FormattedID != "HWEL_000013F9_003_002_002" {
		t.Fatalf("unexpected entry[0]: %+v", svk.Entries[0])
	}
	if svk.Entries[2].FormattedID != "SWFL_00001B08_003_029_000" {
		t.Fatalf("unexpected entry[2]: %+v", svk.Entries[2])
	}
}

func TestReadOnlyBlocksWriteServices(t *testing.T) {
	for _, sid := range []uint8{0x10, 0x11, 0x27, 0x2E, 0x31, 0x34, 0x36, 0x37} {
		err := EnsureReadOnlySID(sid)
		if err == nil {
			t.Fatalf("expected SID 0x%02X to be blocked", sid)
		}
		cicErr, ok := err.(*CicError)
		if !ok || cicErr.Code != "READ_ONLY_VIOLATION" {
			t.Fatalf("expected READ_ONLY_VIOLATION, got %v", err)
		}
	}
	if err := EnsureReadOnlySID(0x22); err != nil {
		t.Fatal(err)
	}
	if err := EnsureReadOnlySID(0x1A); err != nil {
		t.Fatal(err)
	}
	if err := EnsureReadOnlySID(0x3E); err != nil {
		t.Fatal(err)
	}
	if err := EnsureReadOnlySID(0x3B); err == nil {
		t.Fatal("expected KWP write service 0x3B to be blocked")
	}
}

func TestSimParityAndCarPlayAssessments(t *testing.T) {
	cases := []struct {
		profile      string
		wantCarPlay  string
		wantVin      string
		wantUnmapped int
	}{
		{SimF10CicLate, "ready_c1a", "WBAFR7C52CDX12345", 4},
		{SimF10CicMid, "ready_c13", "WBAFR7C50BC123456", 2},
		{SimF10CicEarly, "too_old", "WBAFR11000C254321", 2},
		{SimF30Champ2, "not_supported", "WBA3B1C50DF498765", 1},
	}

	for _, tc := range cases {
		hw, hwTrace, err := RunScan(ScanOptions{
			Mode:       "sim",
			SimProfile: tc.profile,
			EcuHex:     "63",
			RawIsoTp:   false,
		})
		if err != nil {
			t.Fatalf("%s hw failed: %v", tc.profile, err)
		}

		raw, rawTrace, err := RunScan(ScanOptions{
			Mode:       "sim",
			SimProfile: tc.profile,
			EcuHex:     "63",
			RawIsoTp:   true,
		})
		if err != nil {
			t.Fatalf("%s raw failed: %v", tc.profile, err)
		}

		if len(hwTrace) == 0 || len(rawTrace) == 0 {
			t.Fatalf("%s expected trace output", tc.profile)
		}
		if !reflect.DeepEqual(hw.Svk, raw.Svk) {
			t.Fatalf("%s hw vs raw SVK mismatch", tc.profile)
		}
		if hw.SvkRawHex != raw.SvkRawHex {
			t.Fatalf("%s raw hex mismatch", tc.profile)
		}
		if hw.Firmware.CarPlay.Status != tc.wantCarPlay {
			t.Fatalf("%s CarPlay status got %q, want %q", tc.profile, hw.Firmware.CarPlay.Status, tc.wantCarPlay)
		}
		if hw.Dids.Vin != tc.wantVin {
			t.Fatalf("%s VIN got %q, want %q", tc.profile, hw.Dids.Vin, tc.wantVin)
		}
		if hw.Firmware.UnmappedCount != tc.wantUnmapped {
			t.Fatalf("%s unmapped got %d, want %d", tc.profile, hw.Firmware.UnmappedCount, tc.wantUnmapped)
		}
	}
}

func TestSimAsleepReturnsNoDataWithTrace(t *testing.T) {
	_, trace, err := RunScan(ScanOptions{
		Mode:       "sim",
		SimProfile: SimAsleep,
		EcuHex:     "63",
	})
	if err == nil {
		t.Fatal("expected NO_DATA error")
	}
	cicErr, ok := err.(*CicError)
	if !ok || cicErr.Code != "NO_DATA" {
		t.Fatalf("expected NO_DATA, got %v", err)
	}
	if !strings.Contains(cicErr.Hint, "ignition") {
		t.Fatalf("expected ignition hint, got %q", cicErr.Hint)
	}
	if len(trace) == 0 {
		t.Fatal("expected trace entries even on NO_DATA failure")
	}
}

func TestRealF10CaptureSVKMapping(t *testing.T) {
	payload, err := hex.DecodeString("010100101106078BFFFFFF00000000000001000000F70128280100000332014B2206000003FC081102080000041608110208000004170811020800000415081102080000042B081102A0000002E8010B02A100005C4AFF0957080000045E081102080000053E0811020C0000043F0811020C0000044008110208000003A6081102080000045D08110205000000F90608CF")
	if err != nil {
		t.Fatal(err)
	}
	svk, err := ParseSVK(payload)
	if err != nil {
		t.Fatalf("ParseSVK failed: %v", err)
	}
	db, err := LoadFirmwareDb("")
	if err != nil {
		t.Fatalf("LoadFirmwareDb failed: %v", err)
	}
	report := db.Annotate(svk)

	if !strings.Contains(report.HeadUnitVariant, "HU_CIC") {
		t.Fatalf("expected HU_CIC head unit, got %q", report.HeadUnitVariant)
	}
	if !strings.Contains(report.FirmwareLevel, "008.017.002") {
		t.Fatalf("expected 008.017.002 firmware level, got %q", report.FirmwareLevel)
	}
	if report.CarPlay.Status != "ready_c13" {
		t.Fatalf("expected ready_c13 CarPlay status, got %+v", report.CarPlay)
	}
	if svk.ProgrammingDate != "2011-06-07" {
		t.Fatalf("expected 2011-06-07 programming date, got %q", svk.ProgrammingDate)
	}
	if report.UnmappedCount != 0 {
		t.Fatalf("expected 0 unmapped entries, got %d", report.UnmappedCount)
	}
}

func TestParseHwIsoTpWraparoundAndErrors(t *testing.T) {
	// Build 17 lines (0..F..0) carrying 102 bytes
	var lines []string
	lines = append(lines, "SEARCHING...")
	lines = append(lines, fmt.Sprintf("%03X", 102))
	for i := 0; i < 17; i++ {
		lines = append(lines, fmt.Sprintf("%X:%s", i&0x0F, strings.Repeat("AA", 6)))
	}
	out, err := ParseHwIsoTpResponse(strings.Join(lines, "\n"), "22F101", 0x63)
	if err != nil {
		t.Fatalf("expected wraparound parse success, got %v", err)
	}
	if len(out) != 102 {
		t.Fatalf("expected 102 bytes, got %d", len(out))
	}

	// Sequence gap must fail
	gap := "00C\n0:62F101010203\n2:040506070809"
	if _, err := ParseHwIsoTpResponse(gap, "22F101", 0x63); err == nil {
		t.Fatal("expected sequence mismatch error")
	}

	// Truncation must fail
	trunc := "020\n0:62F101010203\n1:040506070809"
	if _, err := ParseHwIsoTpResponse(trunc, "22F101", 0x63); err == nil {
		t.Fatal("expected truncation error")
	}

	// Adapter error strings must fail cleanly
	for _, msg := range []string{"BUFFER FULL", "CAN ERROR"} {
		if _, err := ParseHwIsoTpResponse(msg, "22F101", 0x63); err == nil {
			t.Fatalf("expected adapter error for %q", msg)
		}
	}
}

func TestRawCanConsumeCFWraparoundAndMismatch(t *testing.T) {
	frames, err := ParseRawCanLines("SEARCHING...\n663 8 F1 2F 01 02 03 04 05 06\n663 8 F1 20 07 08 09 0A 0B 0C", 0x63)
	if err != nil {
		t.Fatalf("ParseRawCanLines failed: %v", err)
	}
	expectedSN := uint8(0x0F)
	var payload []byte
	if err := consumeCF(frames[0], &expectedSN, &payload); err != nil {
		t.Fatal(err)
	}
	if err := consumeCF(frames[1], &expectedSN, &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload) != 12 || expectedSN != 0x01 {
		t.Fatalf("unexpected wraparound result len=%d sn=%d", len(payload), expectedSN)
	}
	if err := consumeCF(frames[0], &expectedSN, &payload); err == nil {
		t.Fatal("expected sequence mismatch error")
	}
}

func TestLoadFirmwareDbOverrideAndInvalidSchema(t *testing.T) {
	dir := t.TempDir()
	goodPath := filepath.Join(dir, "override.json")
	goodJSON := `{
		"schema_version": 1,
		"head_unit": [{"class": "HWEL", "id": "0000018A", "variant": "Custom Test HU_CIC", "notes": "override"}],
		"firmware": [{"class": "ENTD", "id": "00000777", "level": "Custom ENTD"}]
	}`
	if err := os.WriteFile(goodPath, []byte(goodJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	db, err := LoadFirmwareDb(goodPath)
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := hex.DecodeString("0101000212081500000000000000000000010000018A003002A000000777001000")
	svk, _ := ParseSVK(payload)
	report := db.Annotate(svk)
	if report.HeadUnitVariant != "Custom Test HU_CIC" || report.UnmappedCount != 0 {
		t.Fatalf("override not applied cleanly: %+v", report)
	}

	badPath := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badPath, []byte(`{"schema_version": 99}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFirmwareDb(badPath); err == nil {
		t.Fatal("expected error for unsupported schema_version")
	}
}

func TestParseEcuHexStrictValidation(t *testing.T) {
	v, err := ParseEcuHex("0x63")
	if err != nil || v != 0x63 {
		t.Fatalf("expected 0x63, got 0x%02X err=%v", v, err)
	}
	for _, bad := range []string{"63ZZ", "1FF", "-1", "zz"} {
		if _, err := ParseEcuHex(bad); err == nil {
			t.Fatalf("expected error for invalid ECU hex %q", bad)
		}
	}
}

func TestValidatePortNameUnix(t *testing.T) {
	if err := ValidatePortName("/dev/cu.usbserial-110"); err != nil {
		t.Fatalf("expected valid macOS port, got %v", err)
	}
	for _, bad := range []string{"", "-f", "/dev/cu.../../etc/passwd", "/etc/passwd", "/dev/cu.bad name"} {
		if err := ValidatePortName(bad); err == nil {
			t.Fatalf("expected rejection for %q", bad)
		}
	}
}

type scriptedTransport struct {
	replies []string
	idx     int
}

func (s *scriptedTransport) WriteAll(_ []byte) error { return nil }
func (s *scriptedTransport) ReadUntilPrompt(_ time.Duration) (string, error) {
	if s.idx >= len(s.replies) {
		return "NO DATA", nil
	}
	r := s.replies[s.idx]
	s.idx++
	return r, nil
}
func (s *scriptedTransport) ClearBuffers() error { return nil }
func (s *scriptedTransport) Description() string { return "scripted" }
func (s *scriptedTransport) Close() error        { return nil }

func TestReadDIDOptionalSkipsUnsupportedOnly(t *testing.T) {
	tr := &scriptedTransport{replies: []string{"7F2231", "7F2233"}}
	stn := NewStnClient(tr, 0x63, FramingStnHw, nil)
	uds := NewUdsClient(stn)

	if _, ok, err := uds.ReadDIDOptional(0xF102); err != nil || ok {
		t.Fatalf("expected NRC 0x31 to be skipped, got ok=%v err=%v", ok, err)
	}
	if _, _, err := uds.ReadDIDOptional(0xF190); err == nil {
		t.Fatal("expected NRC 0x33 to propagate as error")
	}
}

func TestSupplierSVKSummaryDecoded(t *testing.T) {
	// Valid 2-entry SVK for F101 and 1-entry factory SVK for F102
	f101 := "62F101010100011106078BFFFFFF00000000000001000000F7012828"
	f102 := "62F102010100011106078BFFFFFF00000000000001000000F7012828"
	tr := &scriptedTransport{replies: []string{f101, f102, "7F2231", "7F2231", "7F2231", "7F2231", "7F2231"}}
	stn := NewStnClient(tr, 0x63, FramingStnHw, nil)
	uds := NewUdsClient(stn)

	snap, err := uds.QueryCicSnapshot()
	if err != nil {
		t.Fatalf("QueryCicSnapshot failed: %v", err)
	}
	if !strings.Contains(snap.SvkSupplierSummary, "2011-06-07") || !strings.Contains(snap.SvkSupplierSummary, "1 entries") {
		t.Fatalf("unexpected SvkSupplierSummary: %q", snap.SvkSupplierSummary)
	}
}

func TestParseKwpIdentAndAif(t *testing.T) {
	identRaw := buildSimIdent("9283418", 0x1A, [3]byte{0x20, 0x08, 0x12}, 0x08, [3]byte{0, 12, 6}, [3]byte{2, 6, 4}, [3]byte{3, 3, 0})
	ident, err := ParseKwpIdent(identRaw)
	if err != nil {
		t.Fatalf("ParseKwpIdent failed: %v", err)
	}
	if ident.BmwPartNumber != "9283418" || ident.CodingIndexHex != "C1A" || ident.ManufacturingDate != "2012-08-20" || ident.FsvVersion != "2.6.4" {
		t.Fatalf("unexpected KWP IDENT: %+v", ident)
	}

	aifRaw := buildSimAif("A123456", [4]byte{0x20, 0x12, 0x08, 0x20}, [4]byte{0x09, 0x28, 0x34, 0x18}, "BMW")
	aif, err := ParseKwpAif(aifRaw)
	if err != nil {
		t.Fatalf("ParseKwpAif failed: %v", err)
	}
	if aif.ShortVin != "A123456" || aif.ProgrammingDate != "2012-08-20" || aif.ZbNumber != "9283418" || aif.DealerCode != "BMW" {
		t.Fatalf("unexpected KWP AIF: %+v", aif)
	}
}

func TestESeriesAutoFallbackParity(t *testing.T) {
	cases := []struct {
		profile     string
		wantCarPlay string
		wantCI      string
		wantModules int
		wantZB      string
	}{
		{SimE90CicC1A, "ready_c1a", "C1A", 3, "9283418"},
		{SimE90CicC13, "ready_c13", "C13", 1, "9273158"},
		{SimE60CicC08, "too_old", "C08", 1, "9185555"},
	}

	for _, tc := range cases {
		hw, _, err := RunScan(ScanOptions{
			Mode:       "sim",
			Protocol:   "auto",
			SimProfile: tc.profile,
			EcuHex:     "63",
			RawIsoTp:   false,
		})
		if err != nil {
			t.Fatalf("%s hw failed: %v", tc.profile, err)
		}
		raw, _, err := RunScan(ScanOptions{
			Mode:       "sim",
			Protocol:   "auto",
			SimProfile: tc.profile,
			EcuHex:     "63",
			RawIsoTp:   true,
		})
		if err != nil {
			t.Fatalf("%s raw failed: %v", tc.profile, err)
		}
		if hw.Protocol != "kwp2000" || raw.Protocol != "kwp2000" {
			t.Fatalf("%s expected kwp2000 fallback, got hw=%s raw=%s", tc.profile, hw.Protocol, raw.Protocol)
		}
		if !reflect.DeepEqual(hw.ESeries, raw.ESeries) {
			t.Fatalf("%s hw vs raw E-series mismatch", tc.profile)
		}
		if hw.Firmware.CarPlay.Status != tc.wantCarPlay {
			t.Fatalf("%s CarPlay got %q want %q", tc.profile, hw.Firmware.CarPlay.Status, tc.wantCarPlay)
		}
		if hw.ESeries.PrimaryCodingIndex != tc.wantCI || hw.ESeries.PrimaryZbNumber != tc.wantZB || len(hw.ESeries.Modules) != tc.wantModules {
			t.Fatalf("%s unexpected E-series report: %+v", tc.profile, hw.ESeries)
		}
	}
}
