package server

import (
	"fmt"
	"net/http"
	"time"

	"github.com/justinkadima/collector/internal/vault"
)

const linkPlanTTL = 10 * time.Minute
const maxLinkPlans = 16

type pendingLinkPlan struct {
	v       *vault.Vault
	plan    *vault.LinkPlan
	latest  string
	created time.Time
}

type relocationSnapshot struct {
	before  []vault.LinkPage
	current []vault.LinkPage
	prior   []vault.Relocation
	priorID string
	err     error
	enabled bool
}

// Capture pre-move title/path topology only if the requesting UI opted into
// a preview. Unreviewed consecutive title renames are combined so an A→B→C
// rename still offers to update references to A. No planned files are written.
func (s *Server) beforeRelocation(v *vault.Vault, old string, enabled bool) relocationSnapshot {
	if !enabled {
		return relocationSnapshot{}
	}
	s.mu.RLock()
	active := s.v == v
	s.mu.RUnlock()
	if !active {
		return relocationSnapshot{enabled: true, err: vault.ErrConflict}
	}
	pages, err := v.LinkPages()
	if err != nil {
		return relocationSnapshot{enabled: true, err: err}
	}
	s.planMu.Lock()
	s.expireLinkPlansLocked()
	for id, pending := range s.linkPlans {
		if pending.v == v && pending.latest == old {
			s.planMu.Unlock()
			return relocationSnapshot{before: pending.plan.Before, current: pages, prior: pending.plan.Moves, priorID: id, enabled: true}
		}
	}
	s.planMu.Unlock()
	return relocationSnapshot{before: pages, current: pages, enabled: true}
}

func (s *Server) expireLinkPlansLocked() {
	now := time.Now()
	for id, pending := range s.linkPlans {
		if now.Sub(pending.created) > linkPlanTTL {
			delete(s.linkPlans, id)
		}
	}
}

func (s *Server) limitLinkPlansLocked() {
	for len(s.linkPlans) >= maxLinkPlans {
		var oldest string
		var t time.Time
		for id, p := range s.linkPlans {
			if oldest == "" || p.created.Before(t) {
				oldest = id
				t = p.created
			}
		}
		if oldest == "" {
			break
		}
		delete(s.linkPlans, oldest)
	}
}

func (s *Server) addRelocationPreview(out map[string]any, v *vault.Vault, snapshot relocationSnapshot, moves []vault.Relocation, latest string) {
	if !snapshot.enabled || len(moves) == 0 {
		return
	}
	if snapshot.err != nil {
		out["linkWarning"] = "Path changed, but link preview could not be prepared: " + snapshot.err.Error()
		return
	}
	// A previous preview might have been applied or discarded while the
	// relocation was in flight. Never compose a consumed plan.
	if snapshot.priorID != "" {
		s.planMu.Lock()
		_, pending := s.linkPlans[snapshot.priorID]
		s.planMu.Unlock()
		if !pending {
			snapshot.before = snapshot.current
			snapshot.prior = nil
			snapshot.priorID = ""
		}
	}
	all := append(append([]vault.Relocation(nil), snapshot.prior...), moves...)
	var recent []vault.LinkPage
	if snapshot.priorID != "" {
		recent = snapshot.current
	}
	plan, err := v.PlanRelocationsWithRecent(snapshot.before, all, recent, moves)
	if err != nil {
		out["linkWarning"] = "Path changed, but link preview could not be prepared: " + err.Error()
		return
	}
	s.planMu.Lock()
	s.expireLinkPlansLocked()
	if snapshot.priorID != "" {
		if _, exists := s.linkPlans[snapshot.priorID]; !exists {
			// A different window consumed the earlier plan while we were
			// scanning. Rebuild only the latest relocation, not its history.
			s.planMu.Unlock()
			plan, err = v.PlanRelocations(snapshot.current, moves)
			if err != nil {
				out["linkWarning"] = "Path changed, but link preview could not be prepared: " + err.Error()
				return
			}
			snapshot.priorID = ""
			s.planMu.Lock()
			s.expireLinkPlansLocked()
		}
	}
	defer s.planMu.Unlock()
	if snapshot.priorID != "" {
		delete(s.linkPlans, snapshot.priorID)
		out["supersededLinkPlan"] = snapshot.priorID
	}
	if len(plan.Files) == 0 && len(plan.Skipped) == 0 {
		return
	}
	if s.linkPlans == nil {
		s.linkPlans = map[string]pendingLinkPlan{}
	}
	s.limitLinkPlansLocked()
	id := randomToken()
	s.linkPlans[id] = pendingLinkPlan{v: v, plan: plan, latest: latest, created: time.Now()}
	out["linkPlan"] = map[string]any{"id": id, "workspace": v.Root(), "moves": plan.Moves, "files": plan.Files, "skipped": plan.Skipped}
}

func (s *Server) removeLinkPlan(id string, v *vault.Vault) (pendingLinkPlan, bool) {
	s.planMu.Lock()
	defer s.planMu.Unlock()
	s.expireLinkPlansLocked()
	plan, ok := s.linkPlans[id]
	if !ok || plan.v != v {
		return pendingLinkPlan{}, false
	}
	delete(s.linkPlans, id)
	return plan, true
}

func (s *Server) handleDiscardLinkUpdates(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID        string `json:"id"`
		Workspace string `json:"workspace"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	s.mu.RLock()
	v := s.v
	s.mu.RUnlock()
	if v == nil || v.Root() != in.Workspace {
		writeErr(w, vault.ErrConflict)
		return
	}
	_, ok := s.removeLinkPlan(in.ID, v)
	writeJSON(w, http.StatusOK, map[string]bool{"discarded": ok})
}

func (s *Server) handleApplyLinkUpdates(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID        string `json:"id"`
		Workspace string `json:"workspace"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	// Keep the affected paths bound to this exact active workspace. The
	// one-shot opaque plan ID is the only accepted patch input.
	s.mu.RLock()
	v, ix := s.v, s.idx
	if v == nil || v.Root() != in.Workspace {
		s.mu.RUnlock()
		writeErr(w, vault.ErrConflict)
		return
	}
	pending, ok := s.removeLinkPlan(in.ID, v)
	if !ok {
		s.mu.RUnlock()
		writeErr(w, fmt.Errorf("%w: preview expired or superseded", vault.ErrConflict))
		return
	}
	results, err := v.ApplyLinkPlan(pending.plan)
	if err != nil {
		s.mu.RUnlock()
		writeErr(w, err)
		return
	}
	var changed []string
	var warning string
	for _, result := range results {
		if result.Status != "updated" {
			continue
		}
		changed = append(changed, result.Path)
		if ix != nil {
			p, err := v.Read(result.Path)
			if err == nil {
				err = ix.Upsert(p)
			}
			if err != nil {
				warning = "Links updated on disk; derived search refresh incomplete. Reopen the workspace or run offline reindex."
			}
		}
	}
	s.mu.RUnlock()
	if len(changed) > 0 {
		s.broadcast(map[string]any{"type": "fs", "paths": changed})
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results, "updated": len(changed), "workspace": v.Root(), "indexWarning": warning})
}
