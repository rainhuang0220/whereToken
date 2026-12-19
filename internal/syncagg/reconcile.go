package syncagg

// ReconcileRequest uses the same sanitized batch as normal sync. Apply
// replays the exact dry-run input, not another scan. Undo needs only PlanID.
type ReconcileRequest struct {
	Action string `json:"action"`
	Batch  Batch  `json:"batch"`
	PlanID string `json:"plan_id,omitempty"`
}

type ReconcileResult struct {
	PlanID  string            `json:"plan_id"`
	Status  string            `json:"status"`
	Changes []ReconcileChange `json:"changes"`
}

// Before and After name just the aggregate keys involved. Never send an
// account subject, device credential, transcript or filesystem path here.
type ReconcileChange struct {
	Tool   string       `json:"tool"`
	Date   string       `json:"date"`
	Reason string       `json:"reason"`
	Before []DailyModel `json:"before"`
	After  []DailyModel `json:"after"`
}
