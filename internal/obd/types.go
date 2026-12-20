package obd

import "fmt"

const NoDataHint = "Make sure ignition is ON (Terminal R / Terminal 15 active) and iDrive/CIC is awake, then retry."

type TraceEntry struct {
	Timestamp string `json:"timestamp"`
	Direction string `json:"direction"` // "TX", "RX", "INFO"
	Message   string `json:"message"`
}

type CicError struct {
	Code    string
	Message string
	Hint    string
	NRC     uint8
	Cause   error
}

func (e *CicError) Error() string {
	if e.Hint != "" {
		return fmt.Sprintf("%s (%s)", e.Message, e.Hint)
	}
	return e.Message
}

func (e *CicError) Unwrap() error {
	return e.Cause
}

func ErrNoAdapterFound(scanned string) *CicError {
	return &CicError{
		Code:    "NO_ADAPTER_FOUND",
		Message: "No OBDLink EX / ELM327 adapter found",
		Hint:    scanned,
	}
}

func ErrNoData(ecu uint8) *CicError {
	return &CicError{
		Code:    "NO_DATA",
		Message: fmt.Sprintf("No response from ECU 0x%02X", ecu),
		Hint:    NoDataHint,
	}
}

func ErrReadOnlyViolation(sid uint8) *CicError {
	return &CicError{
		Code:    "READ_ONLY_VIOLATION",
		Message: fmt.Sprintf("Safety block: diagnostic service 0x%02X is not permitted (strictly read-only tool allows only 0x22, 0x1A, and 0x3E)", sid),
	}
}

func ErrAdapter(cmd, resp string) *CicError {
	return &CicError{
		Code:    "ADAPTER_ERROR",
		Message: fmt.Sprintf("Adapter error for '%s': %s", cmd, resp),
	}
}

func ErrTimeout(op, partial string) *CicError {
	return &CicError{
		Code:    "TIMEOUT",
		Message: fmt.Sprintf("Timed out waiting for %s (partial: %q)", op, partial),
	}
}

func ErrIsoTp(msg string) *CicError {
	return &CicError{
		Code:    "ISOTP_ERROR",
		Message: "ISO-TP framing error: " + msg,
	}
}

func ErrUdsNegative(sid, nrc uint8, desc string) *CicError {
	return &CicError{
		Code:    "UDS_NRC",
		Message: fmt.Sprintf("UDS negative response for SID 0x%02X: NRC 0x%02X (%s)", sid, nrc, desc),
		NRC:     nrc,
	}
}

func ErrSvkParse(msg string) *CicError {
	return &CicError{
		Code:    "SVK_PARSE_ERROR",
		Message: "Failed to parse SVK payload: " + msg,
	}
}
