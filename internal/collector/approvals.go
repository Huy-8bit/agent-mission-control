package collector

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"missioncontrol/internal/event"
	"missioncontrol/providers/contracts"
)

// decide holds a permission hook of a managed run until the user answers, the time
// is over or the hook goes away. It returns what the hook must print; nothing means
// that the provider's own behaviour applies. A confirmed change of the permission mode
// takes the request back: the agent tries again and the new mode decides.
func (d *Daemon) decide(ctx context.Context, x *run, ap contracts.Approver, req event.Event, began time.Time) []byte {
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
	resolved := func(ctx context.Context, status, reason, summary string, severity event.Severity) {
		e := d.runner.newEvent(x, event.ApprovalResolved, "approval:"+p.ApprovalID.String()+":resolved")
		e.AgentID, e.External = req.AgentID, req.External
		e.Summary, e.Severity = summary+": "+p.ToolName, severity
		e.SetPayload(event.ApprovalResolution{ApprovalID: p.ApprovalID, Status: status, Reason: reason})
		if err := d.pipe.emit(context.WithoutCancel(ctx), e); err != nil {
			d.log.Error("cannot store an event", "error", err)
		}
	}
	expire := func(reason string) []byte {
		resolved(ctx, event.ApprovalExpired, reason, "Approval expired", event.Warn)
		return nil
	}
	ctx, takeBack := context.WithCancelCause(ctx)
	defer takeBack(nil)
	h := x.holds.add(began, takeBack)
	defer x.holds.settle(h)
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
	var by withdrawn
	back := errors.As(context.Cause(ctx), &by)
	if !back && time.Now().Before(expires) {
		return expire("The run ended before a decision")
	}
	// The answer may have arrived in the last moment.
	last, done := context.WithTimeout(context.Background(), 2*time.Second)
	defer done()
	status, reason, err := poll(last, 0)
	for back && err != nil && statusCode(err) != http.StatusNotFound && sleep(last, retry.next()) {
		status, reason, err = poll(last, 0)
	}
	if err == nil && (status == event.ApprovalApproved || status == event.ApprovalRejected) {
		return ap.EncodeDecision(status, reason)
	}
	if back {
		reason = "The permission mode changed to " + by.mode + " while this waited"
		resolved(ctx, event.ApprovalWithdrawn, reason, "Approval taken back", event.Info)
		h.back = true
		if err != nil && statusCode(err) != http.StatusNotFound {
			return nil // perhaps a person rejected it, so the agent is not asked to repeat it
		}
		return ap.EncodeDecision(event.ApprovalWithdrawn, reason)
	}
	return expire("No decision in time")
}
