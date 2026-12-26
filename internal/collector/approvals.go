package collector

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"missioncontrol/internal/event"
	"missioncontrol/providers/contracts"
)

// decide holds a permission hook of a managed run until the user answers, the time
// is over or the hook goes away. It returns what the hook must print; nothing means
// that the provider's own behaviour applies.
func (d *Daemon) decide(ctx context.Context, x *run, ap contracts.Approver, req event.Event) []byte {
	var p event.ApprovalRequest
	if err := req.DecodePayload(&p); err != nil {
		d.log.Error("unusable approval request", "error", err)
		return nil
	}
	timeout := x.approvalTimeout()
	expires := time.Now().Add(timeout).UTC()
	p.Decidable, p.ExpiresAt = true, &expires
	req.ExecutionID, req.TaskID = event.Ptr(x.spec.ExecutionID), event.Ptr(x.spec.TaskID)
	req.SetPayload(p)
	if err := d.pipe.emit(ctx, req); err != nil {
		d.log.Error("cannot store an approval request", "error", err)
		return nil
	}
	expire := func(reason string) []byte {
		e := d.runner.newEvent(x, event.ApprovalResolved, "approval:"+p.ApprovalID.String()+":resolved")
		e.AgentID, e.External = req.AgentID, req.External
		e.Summary = "Approval expired: " + p.ToolName
		e.Severity = event.Warn
		e.SetPayload(event.ApprovalResolution{ApprovalID: p.ApprovalID, Status: event.ApprovalExpired, Reason: reason})
		if err := d.pipe.emit(context.WithoutCancel(ctx), e); err != nil {
			d.log.Error("cannot store an event", "error", err)
		}
		return nil
	}
	ctx, cancel := context.WithDeadline(ctx, expires)
	defer cancel()
	stop := context.AfterFunc(x.ctx, cancel)
	defer stop()
	retry := backoff{min: 100 * time.Millisecond, max: 2 * time.Second}
	poll := func(ctx context.Context, wait time.Duration) (string, string, error) {
		var res struct {
			Status string `json:"status"`
			Reason string `json:"reason"`
		}
		err := d.api.call(ctx, wait+10*time.Second, http.MethodGet,
			"/approvals/"+p.ApprovalID.String()+"?wait="+strconv.Itoa(int(wait.Seconds())), nil, &res)
		return res.Status, res.Reason, err
	}
	for ctx.Err() == nil {
		status, reason, err := poll(ctx, min(25*time.Second, max(0, time.Until(expires))))
		switch {
		case err != nil: // 404 while the request is still on its way
			sleep(ctx, retry.next())
		case status == event.ApprovalApproved || status == event.ApprovalRejected:
			return ap.EncodeDecision(status, reason)
		case status == event.ApprovalExpired:
			return expire("No decision in time")
		case status != event.ApprovalPending:
			return nil
		default:
			retry.reset()
			sleep(ctx, 50*time.Millisecond) // a server that does not hold the request
		}
	}
	if time.Now().Before(expires) {
		return expire("The run ended before a decision")
	}
	// The answer may have arrived in the last moment.
	last, done := context.WithTimeout(context.Background(), 2*time.Second)
	defer done()
	if status, reason, err := poll(last, 0); err == nil && (status == event.ApprovalApproved || status == event.ApprovalRejected) {
		return ap.EncodeDecision(status, reason)
	}
	return expire("No decision in time")
}
