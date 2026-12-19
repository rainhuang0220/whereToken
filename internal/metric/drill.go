package metric

import (
	"sort"
	"strings"
	"time"

	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/price"
)

const (
	unlabeledModel     = "(未标模型)"
	unlabeledWorkspace = "(未知工作区)"
	unlabeledSession   = "(无会话)"
	remainderSession   = "(其余)"
	maxDrillSessions   = 40
)

// UnlabeledDrillID reports a fallback bucket (no model / workspace / session
// on the event), not a named row. Insights must not call it the "largest".
func UnlabeledDrillID(id string) bool {
	return id == unlabeledModel || id == unlabeledWorkspace || id == unlabeledSession || id == remainderSession
}

type SessionSlice struct {
	Slice
	Source, Vendor, Model, Workspace string
	LastDate                         string
}

type DrillPack struct {
	Models     []Slice
	Workspaces []Slice
	Sessions   []SessionSlice
}

type SessionView struct {
	SliceView
	Source    string `json:"source"`
	Vendor    string `json:"vendor"`
	Model     string `json:"model"`
	Workspace string `json:"workspace"`
	LastDate  string `json:"last_date"`
}

type DrillTablesView struct {
	Models     []SliceView   `json:"models"`
	Workspaces []SliceView   `json:"workspaces"`
	Sessions   []SessionView `json:"sessions"`
}

func ViewSession(s SessionSlice) SessionView {
	return SessionView{
		SliceView: View(s.Slice),
		Source:    s.Source,
		Vendor:    s.Vendor,
		Model:     s.Model,
		Workspace: s.Workspace,
		LastDate:  s.LastDate,
	}
}

func ViewDrill(p DrillPack) DrillTablesView {
	out := DrillTablesView{
		Models:     []SliceView{},
		Workspaces: []SliceView{},
		Sessions:   []SessionView{},
	}
	for _, s := range p.Models {
		out.Models = append(out.Models, View(s))
	}
	for _, s := range p.Workspaces {
		out.Workspaces = append(out.Workspaces, View(s))
	}
	for _, s := range p.Sessions {
		out.Sessions = append(out.Sessions, ViewSession(s))
	}
	return out
}

type sessionKey struct{ source, id string }
type drillAxis struct {
	models, workspaces map[string]*Slice
	sessions           map[sessionKey]*SessionSlice
}

func newAxis() *drillAxis {
	return &drillAxis{map[string]*Slice{}, map[string]*Slice{}, map[sessionKey]*SessionSlice{}}
}

type axes map[string]*drillAxis

func (m axes) axis(id string) *drillAxis {
	if m[id] == nil {
		m[id] = newAxis()
	}
	return m[id]
}

type drillBuilder struct {
	all              *drillAxis
	sources, vendors axes
}

func newDrill() drillBuilder { return drillBuilder{newAxis(), axes{}, axes{}} }
func (d drillBuilder) add(e event.UsageEvent, ch price.Charge, loc *time.Location, detail bool) {
	model := nz(e.Model, unlabeledModel)
	// The portrait uses raw model labels even when session drill is omitted.
	if !detail {
		addSlice(getSlice(d.all.models, model, model), e, ch)
		return
	}
	ws := nz(e.Workspace, unlabeledWorkspace)
	key := sessionKey{e.Source, sessionID(e)}
	date := ""
	if !e.Timestamp.IsZero() {
		date = e.Timestamp.In(loc).Format(time.DateOnly)
	}
	for _, axis := range []*drillAxis{d.all, d.sources.axis(e.Source), d.vendors.axis(e.Vendor)} {
		addSlice(getSlice(axis.models, model, model), e, ch)
		addSlice(getSlice(axis.workspaces, ws, ws), e, ch)
		addSession(axis.sessions, key, e, ch, date)
	}
}
func (a *drillAxis) pack() DrillPack { return flattenPack(a.models, a.workspaces, a.sessions) }
func (m axes) packs() map[string]DrillPack {
	out := make(map[string]DrillPack, len(m))
	for id, a := range m {
		out[id] = a.pack()
	}
	return out
}
func (d drillBuilder) finish(turns []event.TurnEvent, detail bool) (DrillPack, map[string]DrillPack, map[string]DrillPack) {
	if !detail {
		return d.all.pack(), nil, nil
	}
	for _, t := range turns {
		key := sessionKey{t.Source, t.SessionID}
		var vendor *drillAxis
		if session := d.all.sessions[key]; session != nil && session.Vendor != "" {
			vendor = d.vendors[session.Vendor]
		}
		for _, axis := range []*drillAxis{d.all, d.sources[t.Source], vendor} {
			if axis == nil {
				continue
			}
			if t.SessionID != "" {
				if session := axis.sessions[key]; session != nil {
					session.UserTurns++
				}
			}
			if t.Workspace != "" {
				if ws := axis.workspaces[t.Workspace]; ws != nil {
					ws.UserTurns++
				}
			}
		}
	}
	return d.all.pack(), d.sources.packs(), d.vendors.packs()
}

func nz(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

// Request keys may encode filenames or other local lookup details. They
// identify neither a session nor a safe display label.
func sessionID(e event.UsageEvent) string {
	if e.SessionID == "" || strings.ContainsAny(e.SessionID, "/\\") {
		return unlabeledSession
	}
	return e.SessionID
}

func addSession(m map[sessionKey]*SessionSlice, key sessionKey, e event.UsageEvent, ch price.Charge, date string) {
	s := m[key]
	id := key.id
	if s == nil {
		s = &SessionSlice{
			Slice:     Slice{ID: id, Label: id},
			Source:    e.Source,
			Vendor:    e.Vendor,
			Model:     nz(e.Model, unlabeledModel),
			Workspace: nz(e.Workspace, unlabeledWorkspace),
		}
		m[key] = s
	}
	addSlice(&s.Slice, e, ch)
	if e.Model != "" {
		s.Model = e.Model
	}
	if e.Workspace != "" {
		s.Workspace = e.Workspace
	}
	if e.Vendor != "" {
		s.Vendor = e.Vendor
	}
	if date > s.LastDate {
		s.LastDate = date
	}
}

func flattenPack(models, workspaces map[string]*Slice, sessions map[sessionKey]*SessionSlice) DrillPack {
	p := DrillPack{}
	for _, s := range models {
		finishCost(s)
		p.Models = append(p.Models, *s)
	}
	for _, s := range workspaces {
		finishCost(s)
		p.Workspaces = append(p.Workspaces, *s)
	}
	for _, s := range sessions {
		finishCost(&s.Slice)
		p.Sessions = append(p.Sessions, *s)
	}
	sort.Slice(p.Models, func(i, j int) bool {
		a, b := p.Models[i], p.Models[j]
		if a.Total() == b.Total() {
			return a.ID < b.ID
		}
		return a.Total() > b.Total()
	})
	sort.Slice(p.Workspaces, func(i, j int) bool {
		a, b := p.Workspaces[i], p.Workspaces[j]
		if a.Total() == b.Total() {
			return a.ID < b.ID
		}
		return a.Total() > b.Total()
	})
	sort.Slice(p.Sessions, func(i, j int) bool {
		a, b := p.Sessions[i], p.Sessions[j]
		if a.Total() == b.Total() {
			return a.Source < b.Source || a.Source == b.Source && a.ID < b.ID
		}
		return a.Total() > b.Total()
	})
	p.Sessions = foldSessions(p.Sessions)
	if p.Models == nil {
		p.Models = []Slice{}
	}
	if p.Workspaces == nil {
		p.Workspaces = []Slice{}
	}
	if p.Sessions == nil {
		p.Sessions = []SessionSlice{}
	}
	return p
}

func foldSessions(in []SessionSlice) []SessionSlice {
	if len(in) <= maxDrillSessions {
		return in
	}
	keep := append([]SessionSlice(nil), in[:maxDrillSessions-1]...)
	rest := SessionSlice{Slice: Slice{ID: remainderSession, Label: remainderSession}}
	for _, s := range in[maxDrillSessions-1:] {
		rest.Miss = satAdd(rest.Miss, s.Miss)
		rest.CacheRead = satAdd(rest.CacheRead, s.CacheRead)
		rest.CacheCreate = satAdd(rest.CacheCreate, s.CacheCreate)
		rest.Output = satAdd(rest.Output, s.Output)
		rest.Requests = satAdd(rest.Requests, s.Requests)
		rest.UserTurns = satAdd(rest.UserTurns, s.UserTurns)
		rest.Records = satAdd(rest.Records, s.Records)
		rest.CostMicro = satAdd(rest.CostMicro, s.CostMicro)
		rest.MissCostMicro = satAdd(rest.MissCostMicro, s.MissCostMicro)
		rest.CacheReadCostMicro = satAdd(rest.CacheReadCostMicro, s.CacheReadCostMicro)
		rest.CacheCreateCostMicro = satAdd(rest.CacheCreateCostMicro, s.CacheCreateCostMicro)
		rest.OutputCostMicro = satAdd(rest.OutputCostMicro, s.OutputCostMicro)
		rest.StandardTierTokens = satAdd(rest.StandardTierTokens, s.StandardTierTokens)
		rest.LongTierTokens = satAdd(rest.LongTierTokens, s.LongTierTokens)
		rest.PricedTokens = satAdd(rest.PricedTokens, s.PricedTokens)
		rest.UnpricedTokens = satAdd(rest.UnpricedTokens, s.UnpricedTokens)
	}
	finishCost(&rest.Slice)
	return append(keep, rest)
}
