package models

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// Switch all models and the active profile's Agent presets. A switch is meant to lose nothing:
//
//   - The thinking-level ladder: a target the request names no level for keeps its own level while the new model takes
//     it, else gets its rung of the ladder (core deep, dev medium-high, economy light), so core / dev / economy never
//     collapse into one level. Every level passes the tier check before it is written.
//   - Presets with several paced candidates (a balanced pool) are kept as they are unless tiers_mode is all; the undo
//     receipt brings a replaced pool back.

// The ladders, strongest preference first. A rung the model does not take is passed over.
var (
	deepEffortLadder  = []string{"xhigh", "high", "max", "ultra", "medium", "low", "minimal"}
	midEffortLadder   = []string{"high", "medium", "xhigh", "low", "max", "minimal"}
	lightEffortLadder = []string{"low", "medium", "minimal", "high"}
	// otherEffortLadder is for a target whose name says nothing about depth: the middle of the scale.
	otherEffortLadder = []string{"medium", "high", "low", "xhigh", "minimal", "max"}
)

// effortLadder is the rungs for a preset or purpose by what its name (or a usual older name) says about depth.
func effortLadder(name string) []string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "core", "strong", "deep", "heavy", "max":
		return deepEffortLadder
	case "dev", "standard", "default", "normal":
		return midEffortLadder
	case "economy", "eco", "fast", "cheap", "light", "lite", "quick", "mini":
		return lightEffortLadder
	}
	return otherEffortLadder
}

// losslessEffort is the level a switch gives name when the request names none: was while the model takes it, else
// the first rung of name's ladder the model takes, else "" (the provider's default).
func losslessEffort(name, was string, levels []string) string {
	return cmp.Or(losslessEfforts(name, was, levels)...)
}

// losslessEfforts is every level losslessEffort would try, in order, among those the model takes.
func losslessEfforts(name, was string, levels []string) []string {
	var out []string
	add := func(e string) {
		if e != "" && slices.Contains(levels, e) && !slices.Contains(out, e) {
			out = append(out, e)
		}
	}
	add(strings.TrimSpace(was))
	for _, e := range effortLadder(name) {
		add(e)
	}
	return out
}

// switchEffortLevels is the thinking levels provider's model (its default model for "") takes, weakest first, and
// whether the model takes none at all: the levels its agent or API takes, narrowed to what the model catalog says.
func (c *Component) switchEffortLevels(ctx context.Context, provider ModelProvider, model string) ([]string, bool) {
	vocab := ProviderEffortVocab(provider.Kind, provider.Agent)
	if provider.Kind == "api" {
		vocab = proto.EffortLevels
	}
	model = strings.TrimSpace(cmp.Or(model, provider.Model))
	if proto.IsOrchestratorModelID(model) {
		return nil, true
	}
	trimmed := strings.TrimSpace(proto.TrimModelWindow(model))
	for _, m := range provider.Models {
		if !strings.EqualFold(m.ID, model) && !strings.EqualFold(strings.TrimSpace(proto.TrimModelWindow(m.ID)), trimmed) {
			continue
		}
		if m.NoEffort {
			return nil, true
		}
		known := m.AllEfforts
		if len(known) == 0 {
			known = m.Efforts
		}
		if len(known) > 0 {
			return proto.ProjectEfforts(known, vocab), false
		}
		break
	}
	if known := provider.ModelEfforts[model]; len(known) > 0 {
		return proto.ProjectEfforts(known, vocab), false
	}
	return vocab, false
}

// balancedPool reports whether t spreads Agents over several candidates by quota headroom.
func balancedPool(t ModelTier) bool {
	return len(t.Candidates) > 1 && t.CandidatePolicy != assistantwire.CandidatePolicyOrdered || t.Balanced
}

func (s *switchAllPlan) planTiers() error {
	p, c, ctx := s.plan, s.plan.next.c, s.plan.next.ctx
	const kind = assistantwire.ModelSwitchTargetKindPreset
	state, err := c.ReadModelProfileState(ctx)
	if err != nil {
		return err
	}
	revision, _, err := p.store.SettingWithRevision(ctx, ModelProfilesKey, new(ModelProfiles))
	if err != nil {
		return err
	}
	profiles, _, err := c.ReadModelProfiles(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(profiles.Profiles, func(v ModelProfile) bool { return v.ID == state.Active })
	if state.Active == "" || i < 0 {
		s.skip(kind, "", "", assistantwire.ModelSwitchSkipCodeNoActiveProfile, "")
		return nil
	}
	profile := profiles.Profiles[i]
	s.out.ActiveProfileID, s.out.ActiveProfileName = profile.ID, profile.Name
	launcher, ok := strings.CutPrefix(s.provider.ID, "launcher.")
	if !ok || s.provider.Kind != "launcher" {
		for _, name := range slices.Sorted(maps.Keys(profile.Tiers)) {
			s.skip(kind, name, cmp.Or(profile.Tiers[name].DisplayName, name), assistantwire.ModelSwitchSkipCodeLauncherRequired, "")
		}
		return nil
	}
	stored, err := c.ReadStoredLaunchers(ctx)
	if err != nil {
		return err
	}
	agentFor := func(machine, name string) string {
		return c.LauncherAgent(ctx, cmp.Or(machine, c.host.Settings(ctx).machineID), name)
	}
	levels, none := c.switchEffortLevels(ctx, s.provider, s.in.Model)
	tiers := maps.Clone(profile.Tiers)
	before := map[string]ModelTier{}
	for _, name := range slices.Sorted(maps.Keys(profile.Tiers)) {
		t := profile.Tiers[name]
		label := cmp.Or(t.DisplayName, name)
		if balancedPool(t) && s.in.TiersMode != assistantwire.ModelSwitchTiersModeAll {
			s.skip(kind, name, label, assistantwire.ModelSwitchSkipCodeBalancedKept, "")
			continue
		}
		efforts := []string{s.in.Effort}
		if s.in.Effort == "" {
			efforts = []string{""}
			if !none {
				efforts = append(losslessEfforts(name, t.Effort, levels), "")
			}
		}
		var next ModelTier
		var reason error
		for _, effort := range efforts {
			cand := TierCandidate{Launcher: launcher, Model: s.in.Model, Effort: effort, Speed: t.Speed, PermissionMode: t.PermissionMode}
			if checkTierCandidate(name, cand, stored, agentFor) != nil {
				cand.PermissionMode = "" // a mode the new launcher does not take falls back to its default
			}
			if reason = checkTierCandidate(name, cand, stored, agentFor); reason != nil {
				continue
			}
			next = t
			next.Candidates, next.CandidatePolicy, next.Balanced = nil, "", false
			next.SetFirst(cand)
			next.Normalize()
			break
		}
		if reason != nil {
			s.skip(kind, name, label, assistantwire.ModelSwitchSkipCodeIncompatible, i18n.Localize(reason, s.lang))
			continue
		}
		if err := CheckTierModel(name, next, &t); err != nil {
			s.skip(kind, name, label, assistantwire.ModelSwitchSkipCodeInvalidModel, i18n.Localize(err, s.lang))
			continue
		}
		if !balancedPool(t) && t.Launcher == next.Launcher && t.Model == next.Model && t.Effort == next.Effort {
			s.skip(kind, name, label, assistantwire.ModelSwitchSkipCodeAlreadyMatches, "")
			continue
		}
		before[name], tiers[name] = t, next
		s.out.Changes = append(s.out.Changes, assistantwire.ModelSwitchChange{
			Kind: kind, ID: name, Name: label,
			Before: s.summary(assistantwire.ModelBinding{Provider: LauncherProvider(t.Launcher), Model: t.Model, Effort: t.Effort}),
			After:  s.summary(assistantwire.ModelBinding{Provider: LauncherProvider(next.Launcher), Model: next.Model, Effort: next.Effort}),
		})
	}
	if len(before) == 0 {
		return nil
	}
	profile.Tiers, profile.UpdatedAt = tiers, time.Now().UTC()
	profiles.Profiles = slices.Clone(profiles.Profiles)
	profiles.Profiles[i] = profile
	profiles.Revision++ // a profile edit made from the catalog read before this switch now conflicts
	p.profiles = &overrideProfilesWrite{revision: revision, value: profiles}
	s.tiers = &overrideUndoTiers{Profile: profile.ID, AfterRevision: revision + 1, Before: before}
	return nil
}

// planRestoreTiers puts back the presets a Switch all models changed, if the model profile catalog has not been written
// since.
func (p *overridePlan) planRestoreTiers(undo overrideUndoTiers, out *assistantwire.ModelOverrideRestoreResult) error {
	c, ctx := p.live.c, p.live.ctx
	revision, _, err := p.store.SettingWithRevision(ctx, ModelProfilesKey, new(ModelProfiles))
	if err != nil {
		return err
	}
	if revision != undo.AfterRevision {
		return ErrModelConflict
	}
	profiles, _, err := c.ReadModelProfiles(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(profiles.Profiles, func(v ModelProfile) bool { return v.ID == undo.Profile })
	if i < 0 {
		return ErrModelConflict
	}
	profile := profiles.Profiles[i]
	profile.Tiers = maps.Clone(profile.Tiers)
	if profile.Tiers == nil {
		profile.Tiers = map[string]ModelTier{}
	}
	for _, name := range slices.Sorted(maps.Keys(undo.Before)) {
		profile.Tiers[name] = undo.Before[name]
		out.RestoredPresets = append(out.RestoredPresets, name)
	}
	profile.UpdatedAt = time.Now().UTC()
	profiles.Profiles = slices.Clone(profiles.Profiles)
	profiles.Profiles[i] = profile
	profiles.Revision++
	p.profiles = &overrideProfilesWrite{revision: revision, value: profiles}
	return nil
}
