package cursor

import (
	"context"
	"encoding/json"
	"time"
)

// Percentages are optional point-in-time observations and never token events.
const PlanQuotaMeta = "cursor_plan_percent"
const BotQuotaMeta = "cursor_bot_percent"

func (a Adapter) collectQuota(token string) {
	if a.ObserveQuota == nil || !a.AccountOnly || a.Offline {
		return
	}
	ctx, cancel := context.WithTimeout(a.requestContext(), 3*time.Second)
	defer cancel()
	a.collectionContext = ctx
	for _, spec := range []struct{ rpc, key string }{
		{"GetCurrentPeriodUsage", PlanQuotaMeta}, {"GetSandUsageStatus", BotQuotaMeta},
	} {
		raw, err := a.postJSONOnce("/aiserver.v1.DashboardService/"+spec.rpc, token, map[string]any{}, false)
		if err != nil {
			continue
		}
		var response struct {
			Plan struct {
				Total *float64 `json:"totalPercentUsed"`
			} `json:"planUsage"`
			Used *float64        `json:"usagePercent"`
			Code json.RawMessage `json:"code"`
		}
		if json.Unmarshal(raw, &response) != nil || len(response.Code) > 0 {
			continue
		}
		v := response.Used
		if spec.key == PlanQuotaMeta {
			v = response.Plan.Total
		}
		if v != nil && *v >= 0 && *v <= 100 {
			a.ObserveQuota(spec.key, *v, a.now().UTC())
		}
	}
}
