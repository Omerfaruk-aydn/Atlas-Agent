package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
)

type smallModelPermissionApprover struct{ worker *sessionAgent }

func (a smallModelPermissionApprover) ClassifyPermission(ctx context.Context, req permission.CreatePermissionRequest) (permission.ApprovalDecision, error) {
	if a.worker == nil {
		return permission.ApprovalDecision{}, errors.New("permission classifier is not initialized")
	}
	// The small role is a ladder: the configured/automatic small model,
	// its fallbacks, then the large model. A dead first rung (for
	// example an OCR model left in the small slot) must not turn every
	// permission into an error.
	attempts := []Model{a.worker.smallModel.Get()}
	attempts = append(attempts, a.worker.smallModelFallbacks.Copy()...)
	attempts = append(attempts, a.worker.largeModel.Get())
	input, err := json.Marshal(req)
	if err != nil {
		return permission.ApprovalDecision{}, err
	}
	system := `Classify the permission request as safe, risky or unknown. Safe means reversible, local, low-impact and consistent with the user's engineering task. Any destructive, privileged, remote-execution, secret-exposure or ambiguous operation is not safe. Return only JSON: {"class":"safe|risky|unknown","reason":"short concrete reason"}.`
	var lastErr error
	seen := make(map[string]bool)
	for _, model := range attempts {
		if model.Model == nil {
			continue
		}
		key := model.ModelCfg.Provider + "\x00" + model.ModelCfg.Model
		if seen[key] {
			continue
		}
		seen[key] = true
		reply, err := a.worker.runReviewer(ctx, req.SessionID, model, system, string(input), nil, nil, 1)
		if err != nil {
			lastErr = err
			continue
		}
		var decision permission.ApprovalDecision
		decoder := json.NewDecoder(strings.NewReader(strings.TrimSpace(reply)))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&decision); err != nil {
			lastErr = fmt.Errorf("invalid classifier response: %w", err)
			continue
		}
		if decoder.More() {
			lastErr = errors.New("classifier returned trailing content")
			continue
		}
		return decision, nil
	}
	if lastErr == nil {
		lastErr = errors.New("small model is unavailable")
	}
	return permission.ApprovalDecision{}, lastErr
}
