package tui

import (
	"errors"

	"github.com/damonto/euicc-go/cmd/euicc/app"
	"github.com/damonto/euicc-go/lpa"
	"github.com/damonto/euicc-go/sgp22"
)

type installOperation uint8

const (
	downloadOperation installOperation = iota
	discoveryOperation
	eventOperation
	rpmOperation
	pollOperation
	transferOperation
	recoveryOperation
	resendOperation
)

type installRequest struct {
	operation                      installOperation
	device                         lpa.DeviceInfo
	event                          sgp22.EventEntry
	activation                     *lpa.ActivationCode
	server, iccid                  string
	destinationEID, destinationTAC string
	confirmation                   string
}

func (request installRequest) execute(job *installJob, card app.Session) installFinished {
	var result installFinished
	var profile *lpa.ProfileResult
	switch request.operation {
	case downloadOperation:
		profile, result.err = card.Download(job.ctx, request.activation, job.options(request.device, request.confirmation))
		if request.activation != nil && request.activation.MatchingID == "" && !job.consentReached && profile == nil {
			const (
				subjectEID        = "8.1.1"
				subjectMatchingID = "8.2.6"
				reasonMissing     = "2.2"
			)
			var details *sgp22.StatusCodeData
			result.requestMatching = errors.As(result.err, &details) && (details.SubjectCode == subjectMatchingID ||
				details.SubjectCode == subjectEID && details.ReasonCode == reasonMissing)
		}
	case discoveryOperation:
		result.outcome.Events, result.err = card.DiscoverEvents(job.ctx, request.server, request.device)
	case eventOperation:
		profile, result.err = card.ProcessEvent(job.ctx, request.event, job.options(request.device, request.confirmation))
	case rpmOperation, pollOperation:
		opts := lpa.RPMOptions{Confirm: job.confirmRPM}
		if request.operation == pollOperation {
			result.outcome.RPM, result.err = card.PollProfile(job.ctx, request.iccid, request.device, opts)
		} else {
			result.outcome.RPM, result.err = card.RunRPM(job.ctx, request.activation, request.device, opts)
		}
	case transferOperation:
		result.transferCode, result.err = card.Transfer(job.ctx, request.iccid, lpa.TransferOptions{
			Device: request.device, TargetEID: request.destinationEID, TargetTAC: request.destinationTAC,
			Confirm: job.confirmTransfer, GetConfirmationCode: job.confirmationCode(request.confirmation),
		})
	case recoveryOperation:
		profile, result.err = card.Recover(job.ctx, request.iccid, job.options(request.device, request.confirmation))
	case resendOperation:
		result.err = card.SendNotifications(job.ctx)
	default:
		result.err = errors.New("unknown install operation")
	}
	if profile != nil {
		result.outcome = *profile
	}
	return result
}
