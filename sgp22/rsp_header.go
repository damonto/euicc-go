package sgp22

import (
	"errors"
	"fmt"
)

type Header struct {
	ExecutionStatus *ExecutionStatus `json:"functionExecutionStatus,omitempty"`
	RequesterID     string           `json:"functionRequesterIdentifier,omitempty"`
	CallID          string           `json:"functionCallIdentifier,omitempty"`
}

// FunctionExecutionStatus returns nil when a response omits its header.
func (header *Header) FunctionExecutionStatus() *ExecutionStatus {
	if header == nil {
		return nil
	}
	return header.ExecutionStatus
}

type ExecutionStatus struct {
	Status         string          `json:"status,omitempty"`
	StatusCodeData *StatusCodeData `json:"statusCodeData,omitempty"`
}

func (s *ExecutionStatus) ExecutedSuccess() bool {
	return s != nil && s.Status == "Executed-Success"
}

func (s *ExecutionStatus) ExecutedWithWarning() bool {
	return s != nil && s.Status == "Executed-WithWarning"
}

func (s *ExecutionStatus) Failed() bool {
	return s != nil && s.Status == "Failed"
}

func (s *ExecutionStatus) Expired() bool {
	return s != nil && s.Status == "Expired"
}

// ServerError carries the RSP execution status and optional status details.
type ServerError struct {
	Status  string
	Details *StatusCodeData
}

func (e *ServerError) Error() string {
	if e.Details != nil {
		return fmt.Sprintf("%s: %s", e.Status, e.Details.Error())
	}
	return fmt.Sprintf("RSP execution status: %s", e.Status)
}

func (e *ServerError) Unwrap() error {
	if e.Details == nil {
		return nil
	}
	return e.Details
}

func (s *ExecutionStatus) Err() error {
	if s == nil || s.Status == "" {
		return errors.New("missing function execution status")
	}
	if s.ExecutedSuccess() {
		return nil
	}
	return &ServerError{Status: s.Status, Details: s.StatusCodeData}
}

type StatusCodeData struct {
	SubjectIdentifier string `json:"subjectIdentifier,omitempty"`
	SubjectCode       string `json:"subjectCode,omitempty"`
	ReasonCode        string `json:"reasonCode,omitempty"`
	Message           string `json:"message,omitempty"`
}

func (s StatusCodeData) Error() string {
	if len(s.Message) > 0 {
		return s.Message
	}
	for _, err := range rspErrors {
		if err.ReasonCode == s.ReasonCode && err.SubjectCode == s.SubjectCode {
			return err.Message
		}
	}
	return fmt.Sprintf("SubjectCode: %s, ReasonCode: %s", s.SubjectCode, s.ReasonCode)
}
