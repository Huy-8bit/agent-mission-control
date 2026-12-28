package claudecode

import (
	"encoding/json"
	"fmt"
	"slices"
	"sync"

	"github.com/google/uuid"

	"missioncontrol/providers/contracts"
)

// modes holds the changes of the permission mode that the provider has not answered.
// EncodeMode and ParseLine run in different goroutines.
type modes struct {
	mu      sync.Mutex
	asked   map[string]string // mode by request ID
	results []contracts.ModeResult
}

type controlRequest struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Request   struct {
		Subtype string `json:"subtype"`
		Mode    string `json:"mode"`
	} `json:"request"`
}

func offered(mode string) bool {
	return slices.ContainsFunc((&Adapter{}).Descriptor().ExecutionModes, func(m contracts.ExecutionMode) bool { return m.ID == mode })
}

// EncodeMode makes one control request of the stream-json input.
func (p *parser) EncodeMode(c contracts.ModeChange) ([]byte, error) {
	if !offered(c.Mode) {
		return nil, fmt.Errorf("permission mode %q is not offered", c.Mode)
	}
	r := controlRequest{Type: "control_request", RequestID: c.ID.String()}
	r.Request.Subtype, r.Request.Mode = "set_permission_mode", c.Mode
	b, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	p.modes.mu.Lock()
	defer p.modes.mu.Unlock()
	if p.modes.asked == nil {
		p.modes.asked = map[string]string{}
	}
	p.modes.asked[r.RequestID] = c.Mode
	return append(b, '\n'), nil
}

func (p *parser) controlResponse(raw []byte) error {
	var l struct {
		Response struct {
			Subtype   string `json:"subtype"`
			RequestID string `json:"request_id"`
			Error     string `json:"error"`
			Response  struct {
				Mode string `json:"mode"`
			} `json:"response"`
		} `json:"response"`
	}
	if err := json.Unmarshal(raw, &l); err != nil {
		return fmt.Errorf("stream line: %w", err)
	}
	r := l.Response
	p.modes.mu.Lock()
	defer p.modes.mu.Unlock()
	want, ok := p.modes.asked[r.RequestID]
	if !ok {
		return nil // the answer to something else
	}
	delete(p.modes.asked, r.RequestID)
	res := contracts.ModeResult{ID: uuid.MustParse(r.RequestID)}
	got := r.Response.Mode
	if got == "default" { // the provider's other name of the same mode
		got = "manual"
	}
	switch {
	case r.Subtype != "success":
		if res.Error = clip(r.Error, 500); res.Error == "" {
			res.Error = "The provider refused the permission mode without a reason"
		}
	case got != "" && got != want:
		res.Error = fmt.Sprintf("The provider answered with the mode %q instead", clip(got, 64))
	}
	p.modes.results = append(p.modes.results, res)
	return nil
}

func (p *parser) ModeResults() []contracts.ModeResult {
	p.modes.mu.Lock()
	defer p.modes.mu.Unlock()
	out := p.modes.results
	p.modes.results = nil
	return out
}
