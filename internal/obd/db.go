package obd

import (
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
)

//go:embed data/cic_firmware_db.json
var bundledDbJSON []byte

type rawDbFile struct {
	SchemaVersion int                 `json:"schema_version"`
	HeadUnit      []HeadUnitRule      `json:"head_unit"`
	Firmware      []FirmwareRule      `json:"firmware"`
	ComponentRole []ComponentRoleRule `json:"component_role"`
	ESeriesZB     []ESeriesZBRule     `json:"e_series_zb"`
}

type ESeriesZBRule struct {
	ECU         string `json:"ecu"`
	ZB          string `json:"zb"`
	CodingIndex string `json:"coding_index,omitempty"`
	Label       string `json:"label"`
	Source      string `json:"source,omitempty"`
	Notes       string `json:"notes,omitempty"`
}

type HeadUnitRule struct {
	Class   string `json:"class"`
	ID      string `json:"id"`
	Variant string `json:"variant"`
	Source  string `json:"source,omitempty"`
	Notes   string `json:"notes"`
}

type FirmwareRule struct {
	Class       string `json:"class"`
	ID          string `json:"id"`
	Main        *uint8 `json:"main,omitempty"`
	Sub         *uint8 `json:"sub,omitempty"`
	Patch       *uint8 `json:"patch,omitempty"`
	Level       string `json:"level"`
	ILevelHint  string `json:"i_level_hint,omitempty"`
	CarPlayTier string `json:"carplay_tier,omitempty"`
	Source      string `json:"source,omitempty"`
	Notes       string `json:"notes,omitempty"`
}

type ComponentRoleRule struct {
	Class       string `json:"class"`
	Description string `json:"description"`
}

type FirmwareDb struct {
	headUnits []HeadUnitRule
	firmwares []FirmwareRule
	roles     map[string]string
	eSeriesZB []ESeriesZBRule
}

type AnnotatedSgbm struct {
	Class       string `json:"class"`
	ID          string `json:"id"`
	Version     string `json:"version"`
	FormattedID string `json:"formattedId"`
	Role        string `json:"role"`
	Mapped      bool   `json:"mapped"`
	Label       string `json:"label,omitempty"`
	ILevelHint  string `json:"iLevelHint,omitempty"`
	Notes       string `json:"notes,omitempty"`
}

type CarPlayAssessment struct {
	Status   string `json:"status"` // "ready_c1a", "ready_c13", "too_old", "not_supported", "unmapped"
	Badge    string `json:"badge"`
	Headline string `json:"headline"`
	Details  string `json:"details"`
	NextStep string `json:"nextStep"`
}

type FirmwareReport struct {
	HeadUnitVariant string            `json:"headUnitVariant"`
	HeadUnitNotes   string            `json:"headUnitNotes,omitempty"`
	FirmwareLevel   string            `json:"firmwareLevel"`
	ILevelHint      string            `json:"iLevelHint,omitempty"`
	Entries         []AnnotatedSgbm   `json:"entries"`
	UnmappedCount   int               `json:"unmappedCount"`
	CarPlay         CarPlayAssessment `json:"carPlay"`
}

type InspectionReport struct {
	Protocol   string         `json:"protocol"` // "uds" or "kwp2000"
	Connection string         `json:"connection"`
	EcuAddress string         `json:"ecuAddress"`
	Adapter    AdapterInfo    `json:"adapter"`
	Dids       CicDidSnapshot `json:"dids"`
	Svk        Svk            `json:"svk"`
	ESeries    *ESeriesReport `json:"eSeries,omitempty"`
	Firmware   FirmwareReport `json:"firmware"`
	SvkRawHex  string         `json:"svkRawHex,omitempty"`
	Trace      []TraceEntry   `json:"trace,omitempty"`
}

func LoadFirmwareDb(overridePath string) (*FirmwareDb, error) {
	var base rawDbFile
	if err := json.Unmarshal(bundledDbJSON, &base); err != nil {
		return nil, fmt.Errorf("invalid bundled firmware db: %w", err)
	}

	if strings.TrimSpace(overridePath) != "" {
		raw, err := os.ReadFile(overridePath)
		if err != nil {
			return nil, fmt.Errorf("read override db %s: %w", overridePath, err)
		}
		var extra rawDbFile
		if err := json.Unmarshal(raw, &extra); err != nil {
			return nil, fmt.Errorf("parse override db %s: %w", overridePath, err)
		}
		if extra.SchemaVersion != 1 {
			return nil, fmt.Errorf("unsupported schema_version %d in %s", extra.SchemaVersion, overridePath)
		}
		base.HeadUnit = append(extra.HeadUnit, base.HeadUnit...)
		base.Firmware = append(extra.Firmware, base.Firmware...)
		base.ComponentRole = append(base.ComponentRole, extra.ComponentRole...)
		base.ESeriesZB = append(extra.ESeriesZB, base.ESeriesZB...)
	}

	roles := make(map[string]string, len(base.ComponentRole))
	for _, r := range base.ComponentRole {
		roles[strings.ToUpper(strings.TrimSpace(r.Class))] = r.Description
	}

	return &FirmwareDb{
		headUnits: base.HeadUnit,
		firmwares: base.Firmware,
		roles:     roles,
		eSeriesZB: base.ESeriesZB,
	}, nil
}

func (db *FirmwareDb) MatchESeriesZB(ecuHex, zb string) *ESeriesZBRule {
	normEcu := strings.ToUpper(strings.TrimPrefix(strings.TrimSpace(ecuHex), "0x"))
	normZB := strings.TrimLeft(strings.TrimSpace(zb), "0")
	if normZB == "" {
		return nil
	}
	for i := range db.eSeriesZB {
		r := &db.eSeriesZB[i]
		rEcu := strings.ToUpper(strings.TrimPrefix(strings.TrimSpace(r.ECU), "0x"))
		rZB := strings.TrimLeft(strings.TrimSpace(r.ZB), "0")
		if rEcu == normEcu && rZB == normZB {
			return r
		}
	}
	return nil
}

func AssessESeriesCarPlay(codingIndex uint8, ciHex, progDate string) CarPlayAssessment {
	if codingIndex >= 0x1A {
		return CarPlayAssessment{
			Status:   "ready_c1a",
			Badge:    "LIKELY READY (E-SERIES " + ciHex + ")",
			Headline: fmt.Sprintf("E-Series CIC %s — likely compatible with cic_cpl DSP image 2363004", ciHex),
			Details:  "Coding index C1A+ is the final E-series CIC branch with BMW Apps / TerminalUI support. cic_cpl's dspload verifies dvd_dm642.bin safely before modifying flash.",
			NextStep: "Ensure A4A, A4A REMOTE_APPS, TERMINAL_UI, CONNECTED_DRIVE, and REMOTE_HMI are coded aktiv (plus SVS if Combox is fitted), then test cic_cpl and check CICINFO.TXT.",
		}
	}
	if codingIndex >= 0x13 {
		return CarPlayAssessment{
			Status:   "ready_c13",
			Badge:    "LIKELY READY (E-SERIES " + ciHex + ")",
			Headline: fmt.Sprintf("E-Series CIC %s — post-C13 branch (check DSP image with cic_cpl)", ciHex),
			Details:  "C13 introduced the BMW Apps PluginApp host. C13 maps to cic_cpl DSP image 2356132-20100420; C16/C18 builds should confirm their dvd_dm642.bin and HmiMain profile via CICINFO.TXT.",
			NextStep: "Verify BMW Apps coding. If dspload or CPPlugin rejects this build, flash 63 → 62 → A0 to C1A via ICOM-B + WinKFP.",
		}
	}
	if codingIndex > 0 {
		return CarPlayAssessment{
			Status:   "too_old",
			Badge:    "UPDATE REQUIRED (E-SERIES " + ciHex + ")",
			Headline: fmt.Sprintf("Pre-C13 E-series CIC (%s) — missing BMW Apps / TerminalUI host", ciHex),
			Details:  "E-series CIC builds prior to C13 (e.g. C08–C10) lack libAppFramework and TerminalUI, so cic_cpl's CPPlugin.so cannot load.",
			NextStep: "Update the CIC to C1A (WinKFP flash order 63 → 62 → A0 via ICOM-B / MOST with stable power supply) before attempting cic_cpl.",
		}
	}
	return CarPlayAssessment{
		Status:   "unmapped",
		Badge:    "UNMAPPED E-SERIES CIC",
		Headline: "Could not determine E-series CIC Coding Index",
		Details:  "Check the raw KWP2000 IDENT response and programming date (" + progDate + ") below.",
		NextStep: "Verify CIC version in INPA / Tool32 (CICR) before installing cic_cpl.",
	}
}

func (db *FirmwareDb) Annotate(svk Svk) FirmwareReport {
	huVariant := "Unmapped F-series Head Unit (ECU 0x63)"
	huNotes := ""
	fwLevel := "Unmapped (inspect raw SWFL/BTLD entries below)"
	iLevelHint := ""
	carPlayTier := ""
	fwMatched := false
	unmapped := 0

	annotated := make([]AnnotatedSgbm, 0, len(svk.Entries))
	for _, entry := range svk.Entries {
		role := db.roles[entry.Class]
		if role == "" {
			role = "ECU Software/Data Module"
		}

		if hu := db.matchHeadUnit(entry); hu != nil {
			huVariant = hu.Variant
			if hu.Notes != "" {
				huNotes = hu.Notes
			}
			annotated = append(annotated, AnnotatedSgbm{
				Class:       entry.Class,
				ID:          entry.IDHex,
				Version:     entry.Version,
				FormattedID: entry.FormattedID,
				Role:        role,
				Mapped:      true,
				Label:       hu.Variant,
				Notes:       hu.Notes,
			})
			continue
		}

		if fw := db.matchFirmware(entry); fw != nil {
			if entry.Class == "SWFL" && !fwMatched {
				fwLevel = fw.Level
				iLevelHint = fw.ILevelHint
				carPlayTier = fw.CarPlayTier
				fwMatched = true
			}
			annotated = append(annotated, AnnotatedSgbm{
				Class:       entry.Class,
				ID:          entry.IDHex,
				Version:     entry.Version,
				FormattedID: entry.FormattedID,
				Role:        role,
				Mapped:      true,
				Label:       fw.Level,
				ILevelHint:  fw.ILevelHint,
				Notes:       fw.Notes,
			})
			continue
		}

		unmapped++
		annotated = append(annotated, AnnotatedSgbm{
			Class:       entry.Class,
			ID:          entry.IDHex,
			Version:     entry.Version,
			FormattedID: entry.FormattedID,
			Role:        role,
			Mapped:      false,
		})
	}

	return FirmwareReport{
		HeadUnitVariant: huVariant,
		HeadUnitNotes:   huNotes,
		FirmwareLevel:   fwLevel,
		ILevelHint:      iLevelHint,
		Entries:         annotated,
		UnmappedCount:   unmapped,
		CarPlay:         assessCarPlay(huVariant, carPlayTier, svk.ProgrammingDate),
	}
}

func assessCarPlay(huVariant, tier, progDate string) CarPlayAssessment {
	if tier == "champ2" || strings.Contains(strings.ToUpper(huVariant), "CHAMP2") {
		return CarPlayAssessment{
			Status:   "not_supported",
			Badge:    "NOT SUPPORTED (CHAMP2)",
			Headline: "CHAMP2 / Business CIC detected — cic_cpl is not compatible",
			Details:  "cic_cpl targets CIC-HIGH Professional (HU_CIC) with the TI DM642 DVD DSP and Harman/Becker HmiMain plugin host.",
			NextStep: "An external CarPlay MMI box or NBT/HU_CIC retrofit is required for CHAMP2 units.",
		}
	}

	switch tier {
	case "c1a":
		return CarPlayAssessment{
			Status:   "ready_c1a",
			Badge:    "LIKELY READY (C1A ERA)",
			Headline: "C1A-era HU_CIC — likely compatible with cic_cpl DSP image 2363004",
			Details:  "Your head unit appears to be on the late C1A-equivalent firmware branch with BMW Apps (A4A / TerminalUI) support. UDS alone cannot read dvd_dm642.bin; cic_cpl's dspload verifies the exact DSP image before touching flash.",
			NextStep: "Ensure A4A, A4A REMOTE_APPS, TERMINAL_UI, CONNECTED_DRIVE, and REMOTE_HMI are coded aktiv (plus SVS if Combox is fitted), then test cic_cpl and inspect CICINFO.TXT.",
		}
	case "c13":
		return CarPlayAssessment{
			Status:   "ready_c13",
			Badge:    "LIKELY READY (C13 ERA)",
			Headline: "C13/C16-era HU_CIC — likely compatible with cic_cpl DSP image 2356132-20100420",
			Details:  "Your head unit is on the mid-lifecycle C13/C16 firmware branch that introduced the BMW Apps PluginApp host. UDS alone cannot verify dvd_dm642.bin; dspload checks it safely before modifying flash.",
			NextStep: "Verify A4A / TERMINAL_UI / REMOTE_HMI coding. If dspload rejects the DSP image or HmiMain profile, update to C1A or share CICINFO.TXT / CICINFO/HmiMain.",
		}
	case "pre_c13":
		return CarPlayAssessment{
			Status:   "too_old",
			Badge:    "UPDATE REQUIRED (PRE-C13)",
			Headline: "Pre-C13 firmware — missing BMW Apps (A4A / TerminalUI) host",
			Details:  "Early 2009–2010 CIC software lacks libAppFramework / TerminalUI, so CPPlugin.so cannot load and dspload has no DM642 blob for it.",
			NextStep: "Flash HU_CIC to C1A using E-Sys + ENET cable + PSdZData (with stable battery charger) before installing cic_cpl.",
		}
	}

	if progDate != "" && progDate < "2011-03-01" {
		return CarPlayAssessment{
			Status:   "too_old",
			Badge:    "LIKELY TOO OLD (< 2011-03)",
			Headline: fmt.Sprintf("Programming date %s predates BMW Apps (C13)", progDate),
			Details:  "Although the exact SWFL ID is not in the local reference table, CIC builds prior to March 2011 lack the A4A / TerminalUI plugin host.",
			NextStep: "Plan a CIC firmware update to C1A via E-Sys + ENET before attempting cic_cpl.",
		}
	}

	return CarPlayAssessment{
		Status:   "unmapped",
		Badge:    "UNMAPPED SWFL — INSPECT",
		Headline: "Exact SWFL ID not in local reference table",
		Details:  "cic_cpl requires C13+ (ideally C1A) HU_CIC firmware with DM642 DSP image 2356132-20100420 or 2363004 and a matching HmiMain profile.",
		NextStep: "Compare your programming date and raw SWFL IDs below against PSdZData/E-Sys, or test cic_cpl install (dspload checks DSP image before modifying flash).",
	}
}

func (db *FirmwareDb) matchHeadUnit(entry SgbmEntry) *HeadUnitRule {
	for i := range db.headUnits {
		r := &db.headUnits[i]
		if strings.EqualFold(strings.TrimSpace(r.Class), entry.Class) && normalizeHexID(r.ID) == entry.IDHex {
			return r
		}
	}
	return nil
}

func (db *FirmwareDb) matchFirmware(entry SgbmEntry) *FirmwareRule {
	for i := range db.firmwares {
		r := &db.firmwares[i]
		if !strings.EqualFold(strings.TrimSpace(r.Class), entry.Class) || normalizeHexID(r.ID) != entry.IDHex {
			continue
		}
		if r.Main != nil && *r.Main != entry.MainVersion {
			continue
		}
		if r.Sub != nil && *r.Sub != entry.SubVersion {
			continue
		}
		if r.Patch != nil && *r.Patch != entry.PatchVersion {
			continue
		}
		return r
	}
	return nil
}

func normalizeHexID(id string) string {
	clean := strings.TrimSpace(id)
	clean = strings.TrimPrefix(clean, "0x")
	clean = strings.TrimPrefix(clean, "0X")
	clean = strings.ToUpper(clean)
	for len(clean) < 8 {
		clean = "0" + clean
	}
	return clean
}

type ScanOptions struct {
	Mode       string `json:"mode"`     // "live" or "sim"
	Protocol   string `json:"protocol"` // "auto", "uds", or "kwp"
	SimProfile string `json:"simProfile"`
	Port       string `json:"port"`
	Baud       uint32 `json:"baud"`
	EcuHex     string `json:"ecuHex"`
	RawIsoTp   bool   `json:"rawIsoTp"`
	DbOverride string `json:"-"` // CLI-only; never accepted from HTTP body
}

func ParseEcuHex(s string) (uint8, error) {
	clean := strings.TrimSpace(s)
	if clean == "" {
		return 0x63, nil
	}
	clean = strings.TrimPrefix(clean, "0x")
	clean = strings.TrimPrefix(clean, "0X")
	if !isAllHex(clean) {
		return 0, fmt.Errorf("invalid hex ECU address %q", s)
	}
	v, err := strconv.ParseUint(clean, 16, 8)
	if err != nil {
		return 0, fmt.Errorf("invalid hex ECU address %q", s)
	}
	return uint8(v), nil
}

func RunScan(opts ScanOptions) (InspectionReport, []TraceEntry, error) {
	var trace []TraceEntry

	ecuAddr, err := ParseEcuHex(opts.EcuHex)
	if err != nil {
		return InspectionReport{}, trace, err
	}

	db, err := LoadFirmwareDb(opts.DbOverride)
	if err != nil {
		return InspectionReport{}, trace, err
	}

	framing := FramingStnHw
	if opts.RawIsoTp {
		framing = FramingRawIso
	}

	var tr ByteTransport
	if strings.EqualFold(strings.TrimSpace(opts.Mode), "sim") {
		profile := opts.SimProfile
		if profile == "" {
			profile = SimF10CicLate
		}
		sim, simErr := NewSimTransport(profile)
		if simErr != nil {
			return InspectionReport{}, trace, simErr
		}
		tr = sim
		addTrace(&trace, "INFO", "Using offline simulator: "+profile)
	} else {
		var discovered DiscoveredAdapter
		tr, discovered, err = AutoConnect(opts.Port, opts.Baud, &trace)
		if err != nil {
			return InspectionReport{}, trace, err
		}
		if discovered.FriendlyName != "" {
			addTrace(&trace, "INFO", "Adapter device: "+discovered.FriendlyName)
		}
	}
	defer tr.Close()

	report, err := RunInspectionWithOptions(tr, ecuAddr, framing, opts.Protocol, db, &trace)
	report.Trace = trace
	return report, trace, err
}

func RunInspectionWithTransport(
	tr ByteTransport,
	ecuAddr uint8,
	framing FramingMode,
	db *FirmwareDb,
	trace *[]TraceEntry,
) (InspectionReport, error) {
	return RunInspectionWithOptions(tr, ecuAddr, framing, "auto", db, trace)
}

func RunInspectionWithOptions(
	tr ByteTransport,
	ecuAddr uint8,
	framing FramingMode,
	protocol string,
	db *FirmwareDb,
	trace *[]TraceEntry,
) (InspectionReport, error) {
	mode := strings.ToLower(strings.TrimSpace(protocol))
	if mode == "" {
		mode = "auto"
	}

	stn := NewStnClient(tr, ecuAddr, framing, trace)
	adapter, err := stn.Initialize()
	if err != nil {
		return InspectionReport{}, err
	}

	if mode == "kwp" {
		return runKwpInspection(stn, adapter, ecuAddr, db)
	}

	uds := NewUdsClient(stn)
	snap, err := uds.QueryCicSnapshot()
	if err != nil {
		if mode == "auto" {
			if cicErr, ok := err.(*CicError); ok && cicErr.Code == "UDS_NRC" &&
				(cicErr.NRC == 0x11 || cicErr.NRC == 0x31 || cicErr.NRC == 0x12 || cicErr.NRC == 0x13) {
				addTrace(trace, "INFO", fmt.Sprintf("ECU rejected UDS 22 F1 01 (NRC 0x%02X); falling back to E-series KWP2000 (1A 80 / AIF)", cicErr.NRC))
				return runKwpInspection(stn, adapter, ecuAddr, db)
			}
		}
		return InspectionReport{}, err
	}

	svk, err := ParseSVK(snap.SvkRaw)
	if err != nil {
		return InspectionReport{}, err
	}

	fw := db.Annotate(svk)

	return InspectionReport{
		Protocol:   "uds",
		Connection: tr.Description(),
		EcuAddress: fmt.Sprintf("0x%02X", ecuAddr),
		Adapter:    adapter,
		Dids:       snap,
		Svk:        svk,
		Firmware:   fw,
		SvkRawHex:  strings.ToUpper(hex.EncodeToString(snap.SvkRaw)),
	}, nil
}

func runKwpInspection(stn *StnClient, adapter AdapterInfo, ecuAddr uint8, db *FirmwareDb) (InspectionReport, error) {
	kwp := NewKwpClient(stn)
	es, err := kwp.QueryESeriesCic(ecuAddr, db)
	if err != nil {
		return InspectionReport{}, err
	}

	primary := es.Modules[0]
	var ciByte uint8
	ciHex := es.PrimaryCodingIndex
	var mfgDate, partNo, supplier string
	if primary.Ident != nil {
		ciByte = primary.Ident.CodingIndex
		mfgDate = primary.Ident.ManufacturingDate
		partNo = primary.Ident.BmwPartNumber
		supplier = primary.Ident.SupplierID
	}

	fwLevel := fmt.Sprintf("E-series CIC %s", ciHex)
	if es.PrimaryZbNumber != "" {
		fwLevel += fmt.Sprintf(" (ZB %s)", es.PrimaryZbNumber)
	}
	if primary.ZbMapped && primary.ZbLabel != "" {
		fwLevel = primary.ZbLabel + fmt.Sprintf(" (%s, ZB %s)", ciHex, es.PrimaryZbNumber)
	}

	return InspectionReport{
		Protocol:   "kwp2000",
		Connection: stn.transport.Description(),
		EcuAddress: fmt.Sprintf("0x%02X", ecuAddr),
		Adapter:    adapter,
		Dids: CicDidSnapshot{
			Vin:               es.Vin,
			SparePartNumber:   partNo,
			ManufacturingDate: mfgDate,
			SystemSupplier:    supplier,
		},
		ESeries: &es,
		Firmware: FirmwareReport{
			HeadUnitVariant: "HU_CIC (E-series BN2000 / CICR)",
			HeadUnitNotes:   fmt.Sprintf("Detected via KWP2000 across %d module(s)", len(es.Modules)),
			FirmwareLevel:   fwLevel,
			Entries:         []AnnotatedSgbm{},
			CarPlay:         AssessESeriesCarPlay(ciByte, ciHex, es.ProgrammingDate),
		},
	}, nil
}
