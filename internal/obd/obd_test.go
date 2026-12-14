package obd

import (
	"encoding/hex"
	"reflect"
	"strings"
	"testing"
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
	if err := EnsureReadOnlySID(0x3E); err != nil {
		t.Fatal(err)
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
